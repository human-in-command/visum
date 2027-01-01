// Strictly read-only.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

type CaseSummaryLine struct {
	ID         int64   `json:"id"`
	Title      string  `json:"title"`
	State      string  `json:"state"`
	Deadline   *string `json:"deadline"`
	NeverRetry bool    `json:"never_retry"`
	OpenedAt   *string `json:"opened_at"`
	ClosedAt   *string `json:"closed_at"`
}

type CaseListOptions struct {
	State    string // one stored state, "" for the open ones
	All      bool   // include the closed cases when State is ""
	Limit    *int   // nil reads 50; 0 lists all
	Location *time.Location
	Warn     func(string)
}

type CaseListResult struct {
	Cases     []CaseSummaryLine `json:"cases"`
	Total     int               `json:"total"`
	Truncated bool              `json:"truncated"`
}

func caseSummaryLine(row map[string]any, loc *time.Location) CaseSummaryLine {
	return CaseSummaryLine{
		ID: mustInt(row, "id"), Title: rowString(row, "titre"), State: rowString(row, "etat"),
		Deadline:   localPtr(rowString(row, "echeance"), loc),
		NeverRetry: mustInt(row, "ne_jamais_relancer") != 0,
		OpenedAt:   localPtr(rowString(row, "ouvert_le"), loc),
		ClosedAt:   localPtr(rowString(row, "clos_le"), loc),
	}
}

// Sealed-only cases stay hidden; shared multi-party cases remain visible.
func caseListWhere(state string, all bool) (string, []any) {
	conds := []string{unsealedCaseCondition("dossier")}
	args := []any{}
	if state != "" {
		conds = append(conds, "etat=?")
		args = append(args, state)
	} else if !all {
		conds = append(conds, "etat NOT IN ('clos','abandonne')")
	}
	return "WHERE " + strings.Join(conds, " AND ") + " ", args
}

func (d *DB) CaseList(ctx context.Context, opts CaseListOptions) (CaseListResult, error) {
	where, args := caseListWhere(opts.State, opts.All)
	limit := listLimitValue(opts.Limit, 50)
	result := CaseListResult{Cases: []CaseSummaryLine{}}
	err := d.readConn(ctx, func(c *sql.Conn) error {
		rows, err := rowMap(ctx, c,
			"SELECT * FROM dossier "+where+"ORDER BY COALESCE(echeance,'9999'), id LIMIT ?", append(args, limit)...)
		if err != nil {
			return err
		}
		for _, row := range rows {
			result.Cases = append(result.Cases, caseSummaryLine(row, opts.Location))
		}
		return nil
	})
	if err != nil {
		return CaseListResult{}, err
	}
	info, err := d.ListCutoff(ctx, len(result.Cases), "dossier "+where, args, opts.Warn)
	if err != nil {
		return CaseListResult{}, err
	}
	result.Total = info.Total
	result.Truncated = info.Truncated
	return result, nil
}

type CaseStateLine struct {
	State    string  `json:"state"`
	At       *string `json:"at"`
	By       string  `json:"by"`
	Reason   *string `json:"reason"`
	Approval *string `json:"approval"`
}

type CasePersonLine struct {
	ID   int64   `json:"id"`
	Slug string  `json:"slug"`
	Name string  `json:"name"`
	Role *string `json:"role"`
}

type CaseLinkLine struct {
	ID      int64   `json:"id"`
	System  string  `json:"system"`
	Type    string  `json:"type"`
	Value   string  `json:"value"`
	Caption *string `json:"caption"`
}

type CaseMessageLine struct {
	ID         int64   `json:"id"`
	ReceivedAt *string `json:"received_at_local"`
	Author     *string `json:"author"`
	Subject    *string `json:"subject"`
	Status     string  `json:"status"`
}

type CaseNoteLine struct {
	Object   string  `json:"-"`
	Text     string  `json:"text"`
	Author   string  `json:"author"`
	Source   *string `json:"source"`
	Approval *string `json:"approval"`
	From     *string `json:"from"`
}

type CaseTopicBrief struct {
	Slug    string `json:"slug"`
	Caption string `json:"caption"`
	Scope   string `json:"scope"`
}

type CaseProfile struct {
	ID         int64             `json:"id"`
	Title      string            `json:"title"`
	State      string            `json:"state"`
	Deadline   *string           `json:"deadline"`
	NeverRetry bool              `json:"never_retry"`
	OpenedAt   *string           `json:"opened_at"`
	ClosedAt   *string           `json:"closed_at"`
	Topic      *CaseTopicBrief   `json:"topic"`
	States     []CaseStateLine   `json:"states"`
	People     []CasePersonLine  `json:"people"`
	Links      []CaseLinkLine    `json:"links"`
	Messages   []CaseMessageLine `json:"messages"`
	Notes      []CaseNoteLine    `json:"notes"`
}

func (d *DB) CaseShow(ctx context.Context, caseID int64, loc *time.Location) (CaseProfile, error) {
	var profile CaseProfile
	err := d.readConn(ctx, func(c *sql.Conn) error {
		row, err := oneRow(ctx, c, "SELECT * FROM dossier WHERE id=? AND "+unsealedCaseCondition("dossier"), caseID)
		if err != nil {
			return err
		}
		if row == nil {
			return fmt.Errorf("%w: #%d", ErrCaseNotFound, caseID)
		}
		summary := caseSummaryLine(row, loc)
		profile = CaseProfile{
			ID: summary.ID, Title: summary.Title, State: summary.State, Deadline: summary.Deadline,
			NeverRetry: summary.NeverRetry, OpenedAt: summary.OpenedAt, ClosedAt: summary.ClosedAt,
			States: []CaseStateLine{}, People: []CasePersonLine{}, Links: []CaseLinkLine{},
			Messages: []CaseMessageLine{}, Notes: []CaseNoteLine{},
		}
		if topicID, ok := mapInt(row, "sujet_id"); ok && topicID != 0 {
			if err := readCaseTopic(ctx, c, topicID, &profile); err != nil {
				return err
			}
		}
		if err := readCaseStates(ctx, c, caseID, loc, &profile); err != nil {
			return err
		}
		if err := readCasePeople(ctx, c, caseID, &profile); err != nil {
			return err
		}
		if err := readCaseLinks(ctx, c, caseID, &profile); err != nil {
			return err
		}
		if err := readCaseMessages(ctx, c, caseID, loc, &profile); err != nil {
			return err
		}
		return readCaseNotes(ctx, c, caseID, loc, &profile)
	})
	if err != nil {
		return CaseProfile{}, err
	}
	return profile, nil
}

func readCaseTopic(ctx context.Context, c *sql.Conn, topicID int64, profile *CaseProfile) error {
	topic, err := oneRow(ctx, c, "SELECT slug, libelle, perimetre FROM sujet WHERE id=?", topicID)
	if err != nil {
		return err
	}
	if topic != nil {
		profile.Topic = &CaseTopicBrief{
			Slug: rowString(topic, "slug"), Caption: rowString(topic, "libelle"), Scope: rowString(topic, "perimetre"),
		}
	}
	return nil
}

func readCaseStates(ctx context.Context, c *sql.Conn, caseID int64, loc *time.Location, profile *CaseProfile) error {
	stateRows, err := rowMap(ctx, c, "SELECT * FROM dossier_etat WHERE dossier_id=? ORDER BY id", caseID)
	if err != nil {
		return err
	}
	for _, state := range stateRows {
		approval, err := approvalLabel(ctx, c, mustInt(state, "parole_id"))
		if err != nil {
			return err
		}
		profile.States = append(profile.States, CaseStateLine{
			State: rowString(state, "etat"), At: localPtr(rowString(state, "le"), loc),
			By: rowString(state, "par"), Reason: textPtr(state, "raison"), Approval: approval,
		})
	}
	return nil
}

func readCasePeople(ctx context.Context, c *sql.Conn, caseID int64, profile *CaseProfile) error {
	peopleRows, err := rowMap(ctx, c,
		"SELECT pe.id, pe.slug, pe.nom, dp.role FROM dossier_personne dp JOIN personne pe ON pe.id=dp.personne_id WHERE dp.dossier_id=?", caseID)
	if err != nil {
		return err
	}
	for _, person := range peopleRows {
		profile.People = append(profile.People, CasePersonLine{
			ID: mustInt(person, "id"), Slug: rowString(person, "slug"), Name: rowString(person, "nom"), Role: textPtr(person, "role"),
		})
	}
	return nil
}

func readCaseLinks(ctx context.Context, c *sql.Conn, caseID int64, profile *CaseProfile) error {
	linkRows, err := rowMap(ctx, c, "SELECT * FROM lien WHERE objet_table='dossier' AND objet_id=? ORDER BY id", caseID)
	if err != nil {
		return err
	}
	for _, link := range linkRows {
		profile.Links = append(profile.Links, CaseLinkLine{
			ID: mustInt(link, "id"), System: rowString(link, "systeme"), Type: rowString(link, "type"),
			Value: rowString(link, "valeur"), Caption: textPtr(link, "libelle"),
		})
	}
	return nil
}

func readCaseMessages(ctx context.Context, c *sql.Conn, caseID int64, loc *time.Location, profile *CaseProfile) error {
	messageRows, err := rowMap(ctx, c,
		"SELECT * FROM message WHERE dossier_id=? AND "+unsealedMessageCondition("message")+" ORDER BY recu_le DESC LIMIT 10", caseID)
	if err != nil {
		return err
	}
	for _, message := range messageRows {
		profile.Messages = append(profile.Messages, CaseMessageLine{
			ID: mustInt(message, "id"), ReceivedAt: localPtr(rowString(message, "recu_le"), loc),
			Author: textPtr(message, "auteur_nom"), Subject: textPtr(message, "objet"), Status: rowString(message, "statut"),
		})
	}
	return nil
}

func readCaseNotes(ctx context.Context, c *sql.Conn, caseID int64, loc *time.Location, profile *CaseProfile) error {
	notes, err := readNoteLines(ctx, c, "objet_table='dossier' AND objet_id=?", "ORDER BY id", loc, caseID)
	profile.Notes = append(profile.Notes, notes...)
	return err
}

func readNoteLines(ctx context.Context, c *sql.Conn, objects, order string, loc *time.Location,
	args ...any) ([]CaseNoteLine, error) {
	noteRows, err := rowMap(ctx, c, "SELECT * FROM note WHERE ("+objects+") AND valide_au IS NULL AND "+
		unsealedNoteCondition("note")+" "+order, args...)
	if err != nil {
		return nil, err
	}
	notes := make([]CaseNoteLine, 0, len(noteRows))
	for _, note := range noteRows {
		approval, err := approvalLabel(ctx, c, mustInt(note, "parole_id"))
		if err != nil {
			return nil, err
		}
		object, _ := englishScopeTable(rowString(note, "objet_table"))
		notes = append(notes, CaseNoteLine{
			Object: object,
			Text:   rowString(note, "texte"), Author: rowString(note, "auteur"),
			Source: textPtr(note, "source"), Approval: approval,
			From: localPtr(rowString(note, "valide_du"), loc),
		})
	}
	return notes, nil
}

type MessageNotes struct {
	Lines []CaseNoteLine
	More  *string
}

func (d *DB) MessageNotes(ctx context.Context, messageID int64, loc *time.Location,
	tr *core.Translator) (MessageNotes, error) {
	var notes []CaseNoteLine
	err := d.readConn(ctx, func(c *sql.Conn) error {
		var err error
		notes, err = readNoteLines(ctx, c, "(objet_table='message' AND objet_id=?) OR "+
			"(objet_table='canal' AND objet_id=(SELECT canal_id FROM message WHERE id=?))", "ORDER BY objet_table='message' DESC, id DESC", loc,
			messageID, messageID)
		return err
	})
	if err != nil {
		return MessageNotes{}, err
	}
	lines, more := briefListCut(notes, core.ViewShortList, tr)
	return MessageNotes{Lines: lines, More: more}, nil
}
