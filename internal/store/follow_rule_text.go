// The store side of a follow rule written by hand (visum#808): resolving the names a JSON rule uses,
// reading what is stored about the rows it names, naming them back, and setting a priority.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"

	"github.com/human-in-command/visum/internal/core"
)

// ResolveFollowRuleText reads a rule written as JSON, resolves its references and checks it can match.
// An unknown or ambiguous reference is a *GovernanceEntityError, any other refusal comes from core.
func (d *DB) ResolveFollowRuleText(ctx context.Context, text string,
	tr *core.Translator) (core.FollowConditionRule, error) {
	var rule core.FollowConditionRule
	err := d.readConn(ctx, func(c *sql.Conn) error {
		about := core.FollowRuleContext{
			Conversations: map[int64]core.FollowConversationInfo{}, PersonNatures: map[int64]string{},
		}
		var err error
		rule, err = core.ParseFollowRule(text, func(fact core.FollowFact, ref core.FollowRuleRef) (int64, error) {
			id, err := resolveFollowRef(ctx, c, fact, ref)
			if err != nil {
				return 0, err
			}
			return id, readFollowRefContext(ctx, c, fact, id, about)
		}, tr)
		if err != nil {
			return err
		}
		return core.ValidateFollowConditionRule(rule, about, tr)
	})
	return rule, err
}

func resolveFollowRef(ctx context.Context, c *sql.Conn, fact core.FollowFact, ref core.FollowRuleRef) (int64, error) {
	name := ref.Name
	if ref.ID != 0 {
		name = strconv.FormatInt(ref.ID, 10)
	}
	var row map[string]any
	var err error
	switch fact { //nolint:exhaustive // only these facts name a row
	case core.FactPerson:
		row, err = findGovernancePerson(ctx, c, &name)
	case core.FactGroup:
		row, err = findGovernanceGroup(ctx, c, &name)
	case core.FactConversation:
		row, err = findGovernanceChannel(ctx, c, &name)
	case core.FactTopic:
		row, err = findGovernanceTopic(ctx, c, &name)
	case core.FactAccount:
		row, err = findFollowAccount(ctx, c, name)
	case core.FactSpace:
		row, err = findFollowSpace(ctx, c, name)
	default:
		return 0, fmt.Errorf("fact %s names no row", fact)
	}
	if err != nil {
		return 0, err
	}
	return mustInt(row, "id"), nil
}

// findFollowSpace resolves a space by id, else by slug or name.
func findFollowSpace(ctx context.Context, c *sql.Conn, ref string) (map[string]any, error) {
	rows, err := rowMap(ctx, c, "SELECT * FROM espace WHERE CAST(id AS TEXT)=? OR slug=? OR nom=?", ref, ref, ref)
	if err != nil {
		return nil, err
	}
	candidates := make([]governanceEntity, 0, len(rows))
	for _, row := range rows {
		candidates = append(candidates, governanceEntity{ID: mustInt(row, "id"), Name: rowString(row, "nom")})
	}
	picked, err := uniqueGovernanceEntity("space", candidates, ref)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		if mustInt(row, "id") == picked.ID {
			return row, nil
		}
	}
	return nil, fmt.Errorf("%w: space %q not found", ErrGovernanceEntityNotFound, ref)
}

// readFollowRefContext adds what the validation reads about a named conversation or person.
func readFollowRefContext(ctx context.Context, c *sql.Conn, fact core.FollowFact, id int64,
	about core.FollowRuleContext) error {
	switch fact { //nolint:exhaustive // the other rows constrain nothing
	case core.FactConversation:
		row, err := oneRow(ctx, c, "SELECT type, systeme, compte_id, espace_id FROM canal WHERE id=?", id)
		if err != nil || row == nil {
			return err
		}
		about.Conversations[id] = core.FollowConversationInfo{
			ChannelType: rowString(row, "type"), SocialNetwork: socialNetworkOf(rowString(row, "systeme")),
			AccountID: intPtr(row, "compte_id"), SpaceID: intPtr(row, "espace_id"),
		}
	case core.FactPerson:
		nature, err := personNatureOnConn(ctx, c, id)
		if err != nil {
			return err
		}
		about.PersonNatures[id] = nature
	}
	return nil
}

// followRefNamesQuery names every row the condition rows point to.
const followRefNamesQuery = `SELECT fc.fact, p.id, p.nom AS name FROM follow_condition fc JOIN personne p ON p.id=fc.personne_id
	UNION SELECT fc.fact, g.id, g.nom FROM follow_condition fc JOIN groupe g ON g.id=fc.groupe_id
	UNION SELECT fc.fact, k.id, k.titre FROM follow_condition fc JOIN canal k ON k.id=fc.canal_id
	UNION SELECT fc.fact, s.id, s.libelle FROM follow_condition fc JOIN sujet s ON s.id=fc.sujet_id
	UNION SELECT fc.fact, a.id, a.slug FROM follow_condition fc JOIN compte a ON a.id=fc.compte_id
	UNION SELECT fc.fact, e.id, e.nom FROM follow_condition fc JOIN espace e ON e.id=fc.espace_id`

// FollowRefNames reads the names of the rows the rules point to: "name (#id)".
func (d *DB) FollowRefNames(ctx context.Context) (core.FollowRefName, error) {
	type ref struct {
		fact core.FollowFact
		id   int64
	}
	names := map[ref]string{}
	err := d.readConn(ctx, func(c *sql.Conn) error {
		rows, err := rowMap(ctx, c, followRefNamesQuery)
		if err != nil {
			return err
		}
		for _, row := range rows {
			if name := rowString(row, "name"); name != "" {
				id := mustInt(row, "id")
				names[ref{core.FollowFact(rowString(row, "fact")), id}] = fmt.Sprintf("%s (#%d)", name, id)
			}
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("name the rows of the follow rules: %w", err)
	}
	return func(fact core.FollowFact, id int64) string { return names[ref{fact, id}] }, nil
}

// FollowSetPriority sets or clears (nil) the priority of an active rule, and journals it.
func (d *DB) FollowSetPriority(ctx context.Context, id int64, priority *int64,
	paroleID int64, by, now string) (FollowLine, error) {
	var out FollowLine
	err := d.tx(ctx, func(c *sql.Conn) error {
		row, err := oneRow(ctx, c, "SELECT priorite FROM follow_rule WHERE id=?", id)
		if err != nil {
			return err
		}
		var before, after any
		if row != nil {
			if old := intPtr(row, "priorite"); old != nil {
				before = *old
			}
		}
		if priority != nil {
			after = *priority
		}
		if _, err := c.ExecContext(ctx, "UPDATE follow_rule SET priorite=? WHERE id=?", after, id); err != nil {
			return fmt.Errorf("set the priority of follow_rule #%d: %w", id, err)
		}
		if err := d.historizeOnConn(ctx, c, "follow_rule", id, "priorite", before, after, by, paroleID); err != nil {
			return err
		}
		out, err = followLineByID(ctx, c, id)
		return err
	})
	return out, err
}
