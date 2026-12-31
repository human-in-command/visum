// Strictly read-only: an expired mandate drops out of the picture without a line being written.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

var (
	ErrGovernanceEntityNotFound  = errors.New("entity not found")
	ErrGovernanceEntityAmbiguous = errors.New("ambiguous entity")
	ErrInvalidChannelType        = errors.New("unknown channel type")
)

var validChannelTypes = []string{"conversation_mail", "chat_1a1", "chat_groupe", "canal_equipe", "notes", "agenda"}

func (d *DB) governanceNow(now string) string {
	if now != "" {
		return now
	}
	return d.nowISO()
}

// An empty mark stands for the coded one.
func checkedDefaultMark(value string) (string, error) {
	mark, err := core.CheckedDefaultMark(value)
	if err != nil {
		return "", fmt.Errorf("read the default mark: %w", err)
	}
	return mark, nil
}

func sendRuleFromRow(row map[string]any) core.SendRule {
	return core.SendRule{
		ID:                mustInt(row, "id"),
		ChannelID:         intPtr(row, "canal_id"),
		ChannelType:       textPtr(row, "canal_type"),
		PersonID:          intPtr(row, "personne_id"),
		GroupID:           intPtr(row, "groupe_id"),
		TopicID:           intPtr(row, "sujet_id"),
		Send:              rowString(row, "envoi"),
		Mark:              rowString(row, "marque"),
		MarkedText:        textPtr(row, "texte_marque"),
		SystemDefault:     mustInt(row, "defaut_systeme") != 0,
		MandateID:         intPtr(row, "mandat_id"),
		MandateTitle:      textPtr(row, "mandat_titre"),
		MandateState:      textPtr(row, "mandat_etat"),
		MandateCommitment: mustInt(row, "mandat_engagement") != 0,
		MandateKeyID:      intPtr(row, mandateKeyColumn),
		KeyStopped:        mustInt(row, "mandat_key_stopped") != 0,
		AccountID:         intPtr(row, "compte_id"),
		SpaceID:           intPtr(row, "espace_id"),
		Tool:              textPtr(row, "outil"),
	}
}

// Only the lines that count for the caller.
func (d *DB) sendRules(ctx context.Context, now string) ([]core.SendRule, error) {
	var rules []core.SendRule
	err := d.readConn(ctx, func(c *sql.Conn) error {
		var err error
		rules, err = d.modeRulesOnConn(ctx, c, now)
		return err
	})
	if err != nil {
		return nil, err
	}
	return rules, nil
}

type MatrixLine struct {
	ID            int64    `json:"id"`
	Send          string   `json:"send"`
	Mark          string   `json:"mark"`
	MarkedText    *string  `json:"marked_text"`
	MandateID     *int64   `json:"mandate_id"`
	MandateTitle  *string  `json:"mandate_title"`
	SystemDefault bool     `json:"system_default"`
	Channel       *string  `json:"channel"`
	ChannelType   *string  `json:"channel_type"`
	Person        *string  `json:"person"`
	Group         *string  `json:"group"`
	GroupMembers  []string `json:"members,omitempty"`
	Topic         *string  `json:"topic"`
}

type DefaultMode struct {
	Send string `json:"send"`
	Mark string `json:"mark"`
}

type ModeMatrixResult struct {
	Lines           []MatrixLine `json:"lines"`
	Total           int          `json:"total"`
	DefaultIfNoRule DefaultMode  `json:"default_if_no_rule"`
}

type ModeMatrixOptions struct {
	Now         string
	DefaultMark string
	Location    *time.Location
}

// Only the active lines that count for the caller; expired mandates are out.
func (d *DB) ModeMatrix(ctx context.Context, opts ModeMatrixOptions) (ModeMatrixResult, error) {
	now := d.governanceNow(opts.Now)
	defMark, err := checkedDefaultMark(opts.DefaultMark)
	if err != nil {
		return ModeMatrixResult{}, err
	}
	result := ModeMatrixResult{Lines: []MatrixLine{}, DefaultIfNoRule: DefaultMode{Send: core.SendProposal, Mark: defMark}}
	err = d.readConn(ctx, func(c *sql.Conn) error {
		rows, err := rowMap(ctx, c, `
			SELECT m.id, m.envoi, m.marque, m.texte_marque, m.mandat_id, m.mandat_titre, m.defaut_systeme,
				   c.titre AS canal, m.canal_type, p.nom AS personne, g.slug AS groupe, m.groupe_id,
				   s.slug AS sujet, md.client_key_id AS mandat_client_key_id
			FROM v_matrice m LEFT JOIN mandat md ON md.id=m.mandat_id LEFT JOIN canal c ON c.id=m.canal_id LEFT JOIN personne p ON p.id=m.personne_id
			LEFT JOIN groupe g ON g.id=m.groupe_id LEFT JOIN sujet s ON s.id=m.sujet_id
			WHERE m.mandat_id IS NULL OR m.mandat_id NOT IN
			  (SELECT id FROM mandat WHERE expire_le IS NOT NULL AND expire_le<=?) ORDER BY m.id`, now)
		if err != nil {
			return err
		}
		for _, row := range d.heldModeLines(rows) {
			line := MatrixLine{
				ID: mustInt(row, "id"), Send: rowString(row, "envoi"), Mark: rowString(row, "marque"),
				MarkedText: textPtr(row, "texte_marque"), MandateID: intPtr(row, "mandat_id"),
				MandateTitle: textPtr(row, "mandat_titre"), SystemDefault: mustInt(row, "defaut_systeme") != 0,
				Channel: textPtr(row, "canal"), ChannelType: textPtr(row, "canal_type"),
				Person: textPtr(row, "personne"), Group: textPtr(row, "groupe"), Topic: textPtr(row, "sujet"),
			}
			if groupID, ok := mapInt(row, "groupe_id"); ok {
				members, err := groupMemberNames(ctx, c, groupID)
				if err != nil {
					return err
				}
				line.GroupMembers = members
			}
			result.Lines = append(result.Lines, line)
		}
		return nil
	})
	if err != nil {
		return ModeMatrixResult{}, err
	}
	result.Total = len(result.Lines)
	return result, nil
}

func groupMemberNames(ctx context.Context, c *sql.Conn, groupID int64) ([]string, error) {
	rows, err := rowMap(ctx, c,
		"SELECT pe.nom FROM groupe_membre gm JOIN personne pe ON pe.id=gm.personne_id "+
			"WHERE gm.groupe_id=? AND gm.valide_au IS NULL ORDER BY pe.nom, pe.id", groupID)
	if err != nil {
		return nil, err
	}
	names := []string{}
	for _, row := range rows {
		names = append(names, rowString(row, "nom"))
	}
	return names, nil
}

type governanceEntity struct {
	ID   int64
	Name string
}

// It matches ErrGovernanceEntityNotFound or ErrGovernanceEntityAmbiguous under errors.Is,
// so callers read the kind and candidates while existing checks keep working.
type GovernanceEntityError struct {
	Kind       string
	Ref        string
	Ambiguous  bool
	Candidates []string
}

func (e *GovernanceEntityError) Error() string {
	if e.Ambiguous {
		return fmt.Sprintf("%s: %s %q matches several: %s", ErrGovernanceEntityAmbiguous, e.Kind, e.Ref, strings.Join(e.Candidates, "; "))
	}
	return fmt.Sprintf("%s: %s %q not found", ErrGovernanceEntityNotFound, e.Kind, e.Ref)
}

func (e *GovernanceEntityError) Is(target error) bool {
	if e.Ambiguous {
		return target == ErrGovernanceEntityAmbiguous
	}
	return target == ErrGovernanceEntityNotFound
}

func uniqueGovernanceEntity(kind string, candidates []governanceEntity, ref string) (governanceEntity, error) {
	if len(candidates) == 0 {
		return governanceEntity{}, &GovernanceEntityError{Kind: kind, Ref: ref}
	}
	if len(candidates) > 1 {
		parts := []string{}
		for _, cand := range candidates {
			if len(parts) == 6 {
				break
			}
			parts = append(parts, fmt.Sprintf("#%d %s", cand.ID, cand.Name))
		}
		return governanceEntity{}, &GovernanceEntityError{Kind: kind, Ref: ref, Ambiguous: true, Candidates: parts}
	}
	return candidates[0], nil
}

func entityName(row map[string]any, keys ...string) string {
	for _, key := range keys {
		if value := rowString(row, key); value != "" {
			return value
		}
	}
	return ""
}

func findGovernanceChannel(ctx context.Context, c *sql.Conn, ref *string) (map[string]any, error) {
	if ref == nil {
		return nil, nil
	}
	text := *ref
	if id, err := strconv.ParseInt(text, 10, 64); err == nil && isDigits(text) {
		row, err := oneRow(ctx, c, "SELECT * FROM canal WHERE id=?", id)
		if err != nil {
			return nil, err
		}
		if row != nil {
			return row, nil
		}
	}
	rows, err := rowMap(ctx, c, "SELECT * FROM canal WHERE ref_externe=?", text)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		n := core.NormalizeName(text)
		all, err := rowMap(ctx, c, "SELECT * FROM canal")
		if err != nil {
			return nil, err
		}
		rows = []map[string]any{}
		if n != "" {
			for _, row := range all {
				if strings.Contains(core.NormalizeName(rowString(row, "titre")), n) {
					rows = append(rows, row)
				}
			}
		}
	}
	candidates := make([]governanceEntity, 0, len(rows))
	for _, row := range rows {
		candidates = append(candidates, governanceEntity{ID: mustInt(row, "id"), Name: entityName(row, "titre", "slug")})
	}
	picked, err := uniqueGovernanceEntity("channel", candidates, text)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		if mustInt(row, "id") == picked.ID {
			return row, nil
		}
	}
	return nil, fmt.Errorf("%w: channel %q not found", ErrGovernanceEntityNotFound, text)
}

func findGovernancePerson(ctx context.Context, c *sql.Conn, ref *string) (map[string]any, error) {
	if ref == nil {
		return nil, nil
	}
	text := *ref
	if id, err := strconv.ParseInt(text, 10, 64); err == nil && isDigits(text) {
		row, err := oneRow(ctx, c, "SELECT * FROM personne WHERE id=?", id)
		if err != nil {
			return nil, err
		}
		if row != nil {
			return row, nil
		}
	}
	rows, err := rowMap(ctx, c, "SELECT * FROM personne WHERE slug=? AND archive_le IS NULL", text)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		n := core.NormalizeName(text)
		all, err := rowMap(ctx, c, "SELECT * FROM personne WHERE archive_le IS NULL")
		if err != nil {
			return nil, err
		}
		for _, row := range all {
			if n != "" && core.NormalizeName(rowString(row, "nom")) == n {
				rows = append(rows, row)
			}
		}
	}
	if n := core.NormalizeName(text); len(rows) == 0 && n != "" {
		rows, err = rowMap(ctx, c,
			"SELECT p.* FROM personne p JOIN personne_alias a ON a.personne_id=p.id "+
				"WHERE a.alias_normalise=? AND p.archive_le IS NULL GROUP BY p.id", n)
		if err != nil {
			return nil, err
		}
	}
	candidates := make([]governanceEntity, 0, len(rows))
	for _, row := range rows {
		candidates = append(candidates, governanceEntity{ID: mustInt(row, "id"), Name: entityName(row, "nom", "slug")})
	}
	picked, err := uniqueGovernanceEntity("person", candidates, text)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		if mustInt(row, "id") == picked.ID {
			return row, nil
		}
	}
	return nil, fmt.Errorf("%w: person %q not found", ErrGovernanceEntityNotFound, text)
}

func findGovernanceTopic(ctx context.Context, c *sql.Conn, ref *string) (map[string]any, error) {
	if ref == nil {
		return nil, nil
	}
	text := *ref
	if id, err := strconv.ParseInt(text, 10, 64); err == nil && isDigits(text) {
		row, err := oneRow(ctx, c, "SELECT * FROM sujet WHERE id=?", id)
		if err != nil {
			return nil, err
		}
		if row != nil {
			return row, nil
		}
	}
	rows, err := rowMap(ctx, c, "SELECT * FROM sujet WHERE slug=?", text)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		n := core.NormalizeName(text)
		all, err := rowMap(ctx, c, "SELECT * FROM sujet")
		if err != nil {
			return nil, err
		}
		for _, row := range all {
			if n != "" && core.NormalizeName(rowString(row, "libelle")) == n {
				rows = append(rows, row)
			}
		}
	}
	candidates := make([]governanceEntity, 0, len(rows))
	for _, row := range rows {
		candidates = append(candidates, governanceEntity{ID: mustInt(row, "id"), Name: entityName(row, "libelle", "slug")})
	}
	picked, err := uniqueGovernanceEntity("topic", candidates, text)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		if mustInt(row, "id") == picked.ID {
			return row, nil
		}
	}
	return nil, fmt.Errorf("%w: topic %q not found", ErrGovernanceEntityNotFound, text)
}

func governanceGroupIDs(ctx context.Context, c *sql.Conn, personID *int64) ([]int64, error) {
	if personID == nil {
		return []int64{}, nil
	}
	rows, err := rowMap(ctx, c,
		"SELECT groupe_id FROM groupe_membre WHERE personne_id=? AND valide_au IS NULL", *personID)
	if err != nil {
		return nil, err
	}
	ids := []int64{}
	for _, row := range rows {
		if id, ok := mapInt(row, "groupe_id"); ok {
			ids = append(ids, id)
		}
	}
	return ids, nil
}

// The owner is never a contact; one unidentified contact stands when nobody is known.
func governanceInterlocutors(ctx context.Context, c *sql.Conn, channel map[string]any,
	authorID *int64) ([]core.SendInterlocutor, error) {
	ids := []int64{}
	if authorID != nil {
		var err error
		if ids, err = addContact(ctx, c, ids, *authorID); err != nil {
			return nil, err
		}
	}
	if channel != nil {
		channelType := rowString(channel, "type")
		if channelType == "chat_groupe" || channelType == "canal_equipe" || len(ids) == 0 {
			members, err := rowMap(ctx, c,
				"SELECT personne_id FROM canal_membre WHERE canal_id=? AND parti_le IS NULL", mustInt(channel, "id"))
			if err != nil {
				return nil, err
			}
			for _, member := range members {
				pid, ok := mapInt(member, "personne_id")
				if !ok {
					continue
				}
				if ids, err = addContact(ctx, c, ids, pid); err != nil {
					return nil, err
				}
			}
		}
	}
	return interlocutorsOf(ctx, c, ids)
}

func addContact(ctx context.Context, c *sql.Conn, ids []int64, pid int64) ([]int64, error) {
	for _, id := range ids {
		if id == pid {
			return ids, nil
		}
	}
	person, err := oneRow(ctx, c, "SELECT est_titulaire FROM personne WHERE id=?", pid)
	if err != nil {
		return nil, err
	}
	if person != nil && mustInt(person, "est_titulaire") == 0 {
		ids = append(ids, pid)
	}
	return ids, nil
}

// No person means one unidentified contact.
func interlocutorsOf(ctx context.Context, c *sql.Conn, ids []int64) ([]core.SendInterlocutor, error) {
	if len(ids) == 0 {
		return []core.SendInterlocutor{{PersonID: nil, Groups: []int64{}}}, nil
	}
	out := make([]core.SendInterlocutor, 0, len(ids))
	for _, id := range ids {
		pid := id
		groups, err := governanceGroupIDs(ctx, c, &pid)
		if err != nil {
			return nil, err
		}
		out = append(out, core.SendInterlocutor{PersonID: &pid, Groups: groups})
	}
	return out, nil
}
