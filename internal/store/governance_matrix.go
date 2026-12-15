// Reading the send matrix (ported from `assistant/services_regles.py`): the active matrix
// as it stands at an instant, and the explained resolution of `mode show`. Entity
// references resolve exactly as the Python finders do. Strictly read-only: an expired
// mandate drops out of the picture without a line being written.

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
	// ErrGovernanceEntityNotFound refuses a channel, person or topic reference that resolves
	// to nobody (`introuvable`).
	ErrGovernanceEntityNotFound = errors.New("entity not found")
	// ErrGovernanceEntityAmbiguous refuses a reference several entities answer to
	// (`reference_ambigue`).
	ErrGovernanceEntityAmbiguous = errors.New("ambiguous entity")
	// ErrInvalidChannelType refuses a channel type outside the known ones.
	ErrInvalidChannelType = errors.New("unknown channel type")
)

// validChannelTypes are the channel types `mode show` accepts.
var validChannelTypes = []string{"conversation_mail", "chat_1a1", "chat_groupe", "canal_equipe", "notes", "agenda"}

// governanceNow is the reading instant: the caller's, or the depot clock's.
func (d *DB) governanceNow(now string) string {
	if now != "" {
		return now
	}
	return d.nowISO()
}

// checkedDefaultMark validates a configured default mark, empty for the coded one.
func checkedDefaultMark(value string) (string, error) {
	mark, err := core.CheckedDefaultMark(value)
	if err != nil {
		return "", fmt.Errorf("read the default mark: %w", err)
	}
	return mark, nil
}

// sendRuleFromRow maps one v_matrice row (with its mandate commitment) to a pure rule.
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
		AccountID:         intPtr(row, "compte_id"),
		SpaceID:           intPtr(row, "espace_id"),
		Tool:              textPtr(row, "outil"),
	}
}

// sendRules reads the matrix at now on a read connection and maps it to pure rules, reusing
// the row readers and the nullable-integer reader of the memory reads.
func (d *DB) sendRules(ctx context.Context, now string) ([]core.SendRule, error) {
	rows, err := d.MatrixAt(ctx, now)
	if err != nil {
		return nil, err
	}
	rules := make([]core.SendRule, 0, len(rows))
	for _, row := range rows {
		rules = append(rules, sendRuleFromRow(row))
	}
	return rules, nil
}

// MatrixLine is one row of `mode matrix`, with its group members when it names a group.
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

// DefaultMode is the coded mode when no rule matches.
type DefaultMode struct {
	Send string `json:"send"`
	Mark string `json:"mark"`
}

// ModeMatrixResult is the answer of `mode matrix`.
type ModeMatrixResult struct {
	Lines           []MatrixLine `json:"lines"`
	Total           int          `json:"total"`
	DefaultIfNoRule DefaultMode  `json:"default_if_no_rule"`
}

// ModeMatrixOptions is the read of `mode matrix`.
type ModeMatrixOptions struct {
	Now         string
	DefaultMark string
	Location    *time.Location
}

// ModeMatrix is `mode matrix` (cmd_mode_matrice): the active lines, expired mandates out.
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
				   s.slug AS sujet
			FROM v_matrice m LEFT JOIN canal c ON c.id=m.canal_id LEFT JOIN personne p ON p.id=m.personne_id
			LEFT JOIN groupe g ON g.id=m.groupe_id LEFT JOIN sujet s ON s.id=m.sujet_id
			WHERE m.mandat_id IS NULL OR m.mandat_id NOT IN
			  (SELECT id FROM mandat WHERE expire_le IS NOT NULL AND expire_le<=?) ORDER BY m.id`, now)
		if err != nil {
			return err
		}
		for _, row := range rows {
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

// groupMemberNames answers the names of a group, in the membership listing order.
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

// governanceEntity is one candidate a finder answers with.
type governanceEntity struct {
	ID   int64
	Name string
}

// uniqueGovernanceEntity refuses zero or several candidates the way the Python `_unique` does.
func uniqueGovernanceEntity(kind string, candidates []governanceEntity, ref string) (governanceEntity, error) {
	if len(candidates) == 0 {
		return governanceEntity{}, fmt.Errorf("%w: %s %q not found", ErrGovernanceEntityNotFound, kind, ref)
	}
	if len(candidates) > 1 {
		parts := []string{}
		for _, cand := range candidates {
			if len(parts) == 6 {
				break
			}
			parts = append(parts, fmt.Sprintf("#%d %s", cand.ID, cand.Name))
		}
		return governanceEntity{}, fmt.Errorf("%w: %s %q matches several: %s", ErrGovernanceEntityAmbiguous, kind, ref, strings.Join(parts, "; "))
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

// findGovernanceChannel resolves a channel reference: id, external reference, title part.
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

// findGovernancePerson resolves a person reference: id, slug, exact name, exact alias.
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
			if core.NormalizeName(rowString(row, "nom")) == n {
				rows = append(rows, row)
			}
		}
	}
	if len(rows) == 0 {
		n := core.NormalizeName(text)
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

// findGovernanceTopic resolves a topic reference: id, slug, exact caption.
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
			if core.NormalizeName(rowString(row, "libelle")) == n {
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

// governanceGroupIDs answers the groups a person currently belongs to.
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

// governanceInterlocutors answers the contacts of a channel for the matrix: its known
// members, the owner aside; one unidentified contact when nobody is known.
func governanceInterlocutors(ctx context.Context, c *sql.Conn, channel map[string]any) ([]core.SendInterlocutor, error) {
	ids := []int64{}
	if channel != nil {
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
			seen := false
			for _, id := range ids {
				if id == pid {
					seen = true
					break
				}
			}
			if seen {
				continue
			}
			person, err := oneRow(ctx, c, "SELECT est_titulaire FROM personne WHERE id=?", pid)
			if err != nil {
				return nil, err
			}
			if person != nil && mustInt(person, "est_titulaire") == 0 {
				ids = append(ids, pid)
			}
		}
	}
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

// ModeShowInterlocutor is one contact of a `mode show` context, as answered.
type ModeShowInterlocutor struct {
	PersonID *int64  `json:"person_id"`
	Groups   []int64 `json:"groups"`
}

// ModeShowContext is the context a `mode show` resolution ran on.
type ModeShowContext struct {
	ChannelID     *int64                 `json:"channel_id"`
	ChannelType   *string                `json:"channel_type"`
	TopicID       *int64                 `json:"topic_id"`
	Interlocutors []ModeShowInterlocutor `json:"interlocutors"`
}

// ModeShowResult is the answer of `mode show`.
type ModeShowResult struct {
	Mode    core.SendMode   `json:"mode"`
	Context ModeShowContext `json:"context"`
	Channel *string         `json:"channel"`
	Person  *string         `json:"person"`
	Topic   *string         `json:"topic"`
}

// ModeShowOptions is the read of `mode show`: channel, type, person and topic references.
type ModeShowOptions struct {
	Channel     *string
	ChannelType *string
	Person      *string
	Topic       *string
	DefaultMark string
	Now         string
	Warn        func(string)
}

// ModeShow is `mode show` (cmd_mode_voir): the explained resolution for a context. An
// automatic mode without a topic becomes a proposal with its reason, as in Python.
func (d *DB) ModeShow(ctx context.Context, opts ModeShowOptions) (ModeShowResult, error) {
	if opts.ChannelType != nil && !containsString(validChannelTypes, *opts.ChannelType) {
		return ModeShowResult{}, fmt.Errorf("%w: %q", ErrInvalidChannelType, *opts.ChannelType)
	}
	defMark, err := checkedDefaultMark(opts.DefaultMark)
	if err != nil {
		return ModeShowResult{}, err
	}
	now := d.governanceNow(opts.Now)
	var channelRow, personRow, topicRow map[string]any
	var interlocutors []core.SendInterlocutor
	err = d.readConn(ctx, func(c *sql.Conn) error {
		var err error
		channelRow, err = findGovernanceChannel(ctx, c, opts.Channel)
		if err != nil {
			return err
		}
		personRow, err = findGovernancePerson(ctx, c, opts.Person)
		if err != nil {
			return err
		}
		topicRow, err = findGovernanceTopic(ctx, c, opts.Topic)
		if err != nil {
			return err
		}
		if personRow != nil {
			pid := mustInt(personRow, "id")
			groups, err := governanceGroupIDs(ctx, c, &pid)
			if err != nil {
				return err
			}
			interlocutors = []core.SendInterlocutor{{PersonID: &pid, Groups: groups}}
		} else {
			interlocutors, err = governanceInterlocutors(ctx, c, channelRow)
			if err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return ModeShowResult{}, err
	}
	if channelRow == nil && opts.ChannelType == nil && opts.Warn != nil {
		opts.Warn("no conversation given: the coded default and broad rules only")
	}
	var channelID, topicID *int64
	var channelType *string
	if channelRow != nil {
		id := mustInt(channelRow, "id")
		channelID = &id
		ctype := rowString(channelRow, "type")
		channelType = &ctype
	} else {
		channelType = opts.ChannelType
	}
	if topicRow != nil {
		id := mustInt(topicRow, "id")
		topicID = &id
	}
	rules, err := d.sendRules(ctx, now)
	if err != nil {
		return ModeShowResult{}, err
	}
	sendCtx := core.SendContext{ChannelID: channelID, ChannelType: channelType, TopicID: topicID, Interlocutors: interlocutors}
	mode := core.ResolveSendMode(rules, sendCtx, defMark)
	ctypeText := ""
	if channelType != nil {
		ctypeText = *channelType
	}
	if mode.Send == core.SendAuto && ctypeText != core.ChannelNotes && ctypeText != core.ChannelAgenda {
		if mode.WithoutTopic {
			mode = core.OnOwnerAgreement(mode, core.AutoObstacleNoTopic, nil)
		} else {
			mode.Explanation = append(mode.Explanation, core.AutoConditionsNote)
		}
	}
	shown := make([]ModeShowInterlocutor, 0, len(interlocutors))
	for _, who := range interlocutors {
		groups := who.Groups
		if groups == nil {
			groups = []int64{}
		}
		shown = append(shown, ModeShowInterlocutor{PersonID: who.PersonID, Groups: groups})
	}
	result := ModeShowResult{
		Mode:    mode,
		Context: ModeShowContext{ChannelID: channelID, ChannelType: channelType, TopicID: topicID, Interlocutors: shown},
	}
	if channelRow != nil {
		result.Channel = textPtr(channelRow, "titre")
	}
	if personRow != nil {
		result.Person = textPtr(personRow, "nom")
	}
	if topicRow != nil {
		result.Topic = textPtr(topicRow, "slug")
	}
	return result, nil
}
