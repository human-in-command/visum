// Reading cases (ported from the read side of `assistant/services_memoire.py`): the listing
// of open cases and the full case card. Strictly read-only, cut by the shared list cutoff.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"
)

// CaseSummaryLine is one case of the listing (`resume_dossier`).
type CaseSummaryLine struct {
	ID         int64   `json:"id"`
	Title      string  `json:"title"`
	State      string  `json:"state"`
	Deadline   *string `json:"deadline"`
	NeverRetry bool    `json:"never_retry"`
	OpenedAt   *string `json:"opened_at"`
	ClosedAt   *string `json:"closed_at"`
}

// CaseListOptions is the read of `case list`.
type CaseListOptions struct {
	State    string // one stored state, "" for the open ones
	All      bool   // include the closed cases when State is ""
	Limit    *int   // nil reads 50; 0 lists all
	Location *time.Location
	Warn     func(string)
}

// CaseListResult is the answer of `case list`, with its cutoff summary.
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

// caseListWhere builds the WHERE part of `case list` (state filter and sealed-only
// exclusion); sealed-only cases stay hidden, shared multi-party cases remain visible.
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

// CaseList is `case list` (dossier_lister).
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

// CaseStateLine is one line of the state journal of a case.
type CaseStateLine struct {
	State  string  `json:"state"`
	At     *string `json:"at"`
	By     string  `json:"by"`
	Reason *string `json:"reason"`
}

// CasePersonLine is one person of a case.
type CasePersonLine struct {
	ID   int64   `json:"id"`
	Slug string  `json:"slug"`
	Name string  `json:"name"`
	Role *string `json:"role"`
}

// CaseLinkLine is one external link of a case.
type CaseLinkLine struct {
	ID      int64   `json:"id"`
	System  string  `json:"system"`
	Type    string  `json:"type"`
	Value   string  `json:"value"`
	Caption *string `json:"caption"`
}

// CaseMessageLine is one recent message of a case.
type CaseMessageLine struct {
	ID         int64   `json:"id"`
	ReceivedAt *string `json:"received_at_local"`
	Author     *string `json:"author"`
	Subject    *string `json:"subject"`
	Status     string  `json:"status"`
}

// CaseNoteLine is one note of a case.
type CaseNoteLine struct {
	Text   string  `json:"text"`
	Author string  `json:"author"`
	From   *string `json:"from"`
}

// CaseTopicBrief is the topic of a case.
type CaseTopicBrief struct {
	Slug    string `json:"slug"`
	Caption string `json:"caption"`
	Scope   string `json:"scope"`
}

// CaseProfile is the full card of a case (`case show`, fiche_dossier).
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

// CaseShow is `case show` (dossier_voir).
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
			topic, err := oneRow(ctx, c, "SELECT slug, libelle, perimetre FROM sujet WHERE id=?", topicID)
			if err != nil {
				return err
			}
			if topic != nil {
				profile.Topic = &CaseTopicBrief{
					Slug: rowString(topic, "slug"), Caption: rowString(topic, "libelle"), Scope: rowString(topic, "perimetre"),
				}
			}
		}
		stateRows, err := rowMap(ctx, c, "SELECT * FROM dossier_etat WHERE dossier_id=? ORDER BY id", caseID)
		if err != nil {
			return err
		}
		for _, state := range stateRows {
			profile.States = append(profile.States, CaseStateLine{
				State: rowString(state, "etat"), At: localPtr(rowString(state, "le"), loc),
				By: rowString(state, "par"), Reason: textPtr(state, "raison"),
			})
		}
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
		noteRows, err := rowMap(ctx, c, "SELECT * FROM note WHERE objet_table='dossier' AND objet_id=? AND valide_au IS NULL AND "+
			unsealedNoteCondition("note")+" ORDER BY id", caseID)
		if err != nil {
			return err
		}
		for _, note := range noteRows {
			profile.Notes = append(profile.Notes, CaseNoteLine{
				Text: rowString(note, "texte"), Author: rowString(note, "auteur"),
				From: localPtr(rowString(note, "valide_du"), loc),
			})
		}
		return nil
	})
	if err != nil {
		return CaseProfile{}, err
	}
	return profile, nil
}
