// Reading a person (ported from the read side of `assistant/services_memoire.py` and the
// version-marker read of `historique_personnes`): the fuzzy search, the full card, and the
// history markers of trust and facts. Strictly read-only: several queries on one read
// connection, nothing written, nothing journaled.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

// PersonBrief is a person named in passing.
type PersonBrief struct {
	ID   int64  `json:"id"`
	Slug string `json:"slug"`
	Name string `json:"name"`
}

// PersonHit is one search result (`personne chercher`).
type PersonHit struct {
	ID              int64   `json:"id"`
	Slug            string  `json:"slug"`
	Name            string  `json:"name"`
	Score           float64 `json:"score"`
	Via             string  `json:"via"`
	Function        *string `json:"function"`
	Organization    *string `json:"organization"`
	Trust           *string `json:"trust"`
	LastInteraction *string `json:"last_interaction"`
}

// PersonSearchResult is the answer of `person search`.
type PersonSearchResult struct {
	Query   string      `json:"query"`
	Results []PersonHit `json:"results"`
}

// IdentityCardLine is one identity of the card.
type IdentityCardLine struct {
	ID      int64   `json:"id"`
	System  string  `json:"system"`
	Account *string `json:"account"`
	Type    string  `json:"type"`
	Value   string  `json:"value"`
}

// FactLine is one person fact, current or history.
type FactLine struct {
	ID        int64   `json:"id"`
	Attribute string  `json:"attribute"`
	Value     string  `json:"value"`
	Source    string  `json:"source"`
	Proof     *string `json:"proof"`
	Approval  *string `json:"approval"`
	From      *string `json:"from"`
	To        *string `json:"to"`
}

// TrustLine is one trust level, current or history.
type TrustLine struct {
	Level    string  `json:"level"`
	Reason   *string `json:"reason"`
	Source   string  `json:"source"`
	Approval *string `json:"approval"`
	From     *string `json:"from"`
	To       *string `json:"to"`
}

// RelationLine is one relation of the card, by names.
type RelationLine struct {
	FromName string `json:"from"`
	ToName   string `json:"towards"`
	Type     string `json:"type"`
	Source   string `json:"source"`
}

// PersonTopicLine is one topic the person is linked to.
type PersonTopicLine struct {
	Slug    string  `json:"slug"`
	Caption string  `json:"caption"`
	Role    *string `json:"role"`
}

// PersonNoteLine is one note of the card.
type PersonNoteLine struct {
	ID     int64   `json:"id"`
	Text   string  `json:"text"`
	Author string  `json:"author"`
	From   *string `json:"from"`
}

// PersonProfile is the full card of a person (`personne voir`, fiche_personne). The merge
// suggestions of the Python card (« maybe the same person as… ») belong to the fusion read
// unit and are not part of this read.
type PersonProfile struct {
	ID       int64   `json:"id"`
	Slug     string  `json:"slug"`
	Name     string  `json:"name"`
	Nature   string  `json:"nature"`
	Category *string `json:"category"`
	// Partial says some elements of the card are not shown to this key (#930).
	Partial         bool               `json:"-"`
	IsOwner         bool               `json:"is_owner"`
	Archived        bool               `json:"archived"`
	MergedInto      *PersonBrief       `json:"merged_into"`
	Aliases         []string           `json:"aliases"`
	Identities      []IdentityCardLine `json:"identities"`
	CurrentFacts    []FactLine         `json:"current_facts"`
	Trust           *TrustLine         `json:"trust"`
	Relations       []RelationLine     `json:"relations"`
	Topics          []PersonTopicLine  `json:"topics"`
	Notes           []PersonNoteLine   `json:"notes"`
	LastInteraction *string            `json:"last_interaction"`
	FactHistory     []FactLine         `json:"fact_history"`
	TrustHistory    []TrustLine        `json:"trust_history"`
	Seal            string             `json:"seal,omitempty"` // "full" or "reading", "" when not sealed
}

// PersonShowResult is the answer of `person show`: the card, and the resolution note when a
// fuzzy reference resolved (« resolved from … »), for the router to surface as a warning.
type PersonShowResult struct {
	Profile        PersonProfile
	ResolutionNote string
}

// PersonSearch is `person search` (personne_chercher): every indexed person scoring at the
// search threshold, best first then by name, cut at the limit (10 by default, as in Python
// where a limit of 0 also reads 10).
func (d *DB) PersonSearch(ctx context.Context, text string, limit *int, loc *time.Location) (PersonSearchResult, error) {
	if core.NormalizeName(text) == "" {
		return PersonSearchResult{}, ErrEmptySearch
	}
	result := PersonSearchResult{Query: text, Results: []PersonHit{}}
	err := d.readConn(ctx, func(c *sql.Conn) error {
		_, byID, bestScore, bestVia, err := scoredPersonsBy(ctx, c, text, d.shownElement(elementAlias, "id"))
		if err != nil {
			return err
		}
		ids := []int64{}
		for id, score := range bestScore {
			if score >= SearchScoreThreshold {
				ids = append(ids, id)
			}
		}
		sort.Slice(ids, func(i, j int) bool {
			if bestScore[ids[i]] != bestScore[ids[j]] {
				return bestScore[ids[i]] > bestScore[ids[j]]
			}
			return personNameOf(byID[ids[i]]) < personNameOf(byID[ids[j]])
		})
		count := 10
		if limit != nil && *limit > 0 {
			count = *limit
		}
		if len(ids) > count {
			ids = ids[:count]
		}
		sealed, err := sealedAmong(ctx, c)
		if err != nil {
			return err
		}
		for _, id := range ids {
			row := byID[id]
			last := "" // a sealed person's last message is never dated
			if value, ok := mapText(row, "derniere_interaction"); ok && !sealed[id] {
				last = value
			}
			result.Results = append(result.Results, PersonHit{
				ID: id, Slug: rowString(row, "slug"), Name: personNameOf(row),
				Score: bestScore[id], Via: bestVia[id],
				Function: textPtr(row, "fonction"), Organization: textPtr(row, "organisation"),
				Trust: textPtr(row, "confiance"), LastInteraction: localPtr(last, loc),
			})
		}
		return nil
	})
	if err != nil {
		return PersonSearchResult{}, err
	}
	return result, nil
}

func factLine(ctx context.Context, c *sql.Conn, row map[string]any, loc *time.Location) (FactLine, error) {
	approvalID, _ := mapInt(row, "parole_id")
	approval, err := approvalLabel(ctx, c, approvalID)
	if err != nil {
		return FactLine{}, err
	}
	return FactLine{
		ID: mustInt(row, "id"), Attribute: rowString(row, "attribut"), Value: rowString(row, "valeur"),
		Source: rowString(row, "source"), Proof: textPtr(row, "preuve"), Approval: approval,
		From: localPtr(rowString(row, "valide_du"), loc), To: localPtr(rowString(row, "valide_au"), loc),
	}, nil
}

func trustLine(ctx context.Context, c *sql.Conn, row map[string]any, loc *time.Location) (TrustLine, error) {
	approvalID, _ := mapInt(row, "parole_id")
	approval, err := approvalLabel(ctx, c, approvalID)
	if err != nil {
		return TrustLine{}, err
	}
	return TrustLine{
		Level: rowString(row, "niveau"), Reason: textPtr(row, "raison"), Source: rowString(row, "source"),
		Approval: approval,
		From:     localPtr(rowString(row, "valide_du"), loc), To: localPtr(rowString(row, "valide_au"), loc),
	}, nil
}

func mustInt(row map[string]any, key string) int64 {
	value, _ := mapInt(row, key)
	return value
}

// PersonShow is `person show` (personne_voir): the full card of the resolved person.
func (d *DB) PersonShow(ctx context.Context, ref string, loc *time.Location) (PersonShowResult, error) {
	var result PersonShowResult
	err := d.readConn(ctx, func(c *sql.Conn) error {
		person, note, err := resolvePersonOnConn(ctx, c, ref)
		if err != nil {
			return err
		}
		result.ResolutionNote = note
		pid := mustInt(person, "id")
		profile := PersonProfile{
			ID: pid, Slug: rowString(person, "slug"), Name: personNameOf(person),
			Nature: rowString(person, "nature"), Category: textPtr(person, "categorie"),
			IsOwner:  mustInt(person, "est_titulaire") != 0,
			Archived: textPtr(person, "archive_le") != nil,
			Aliases:  []string{}, Identities: []IdentityCardLine{}, CurrentFacts: []FactLine{},
			Relations: []RelationLine{}, Topics: []PersonTopicLine{}, Notes: []PersonNoteLine{},
			FactHistory: []FactLine{}, TrustHistory: []TrustLine{},
		}
		if target, ok := mapInt(person, "fusionnee_dans_id"); ok && target != 0 {
			brief, err := oneRow(ctx, c, "SELECT id, slug, nom FROM personne WHERE id=?", target)
			if err != nil {
				return err
			}
			if brief != nil {
				profile.MergedInto = &PersonBrief{ID: mustInt(brief, "id"), Slug: rowString(brief, "slug"), Name: personNameOf(brief)}
			}
		}
		aliasRows, err := rowMap(ctx, c, "SELECT alias FROM personne_alias WHERE personne_id=? AND "+
			d.shownElement(elementAlias, "id")+" ORDER BY id", pid)
		if err != nil {
			return err
		}
		for _, row := range aliasRows {
			profile.Aliases = append(profile.Aliases, rowString(row, "alias"))
		}
		identityRows, err := rowMap(ctx, c,
			"SELECT i.id, i.systeme, i.type, i.valeur, c.slug AS compte FROM identite i "+
				"LEFT JOIN compte c ON c.id=i.compte_id WHERE i.personne_id=? AND i.valide_au IS NULL AND "+
				d.shownElement(elementIdentity, "i.id")+" ORDER BY i.id", pid)
		if err != nil {
			return err
		}
		for _, row := range identityRows {
			profile.Identities = append(profile.Identities, IdentityCardLine{
				ID: mustInt(row, "id"), System: rowString(row, "systeme"), Account: textPtr(row, "compte"),
				Type: rowString(row, "type"), Value: rowString(row, "valeur"),
			})
		}
		factRows, err := rowMap(ctx, c, "SELECT * FROM fait_personne WHERE personne_id=? ORDER BY attribut, id", pid)
		if err != nil {
			return err
		}
		for _, row := range factRows {
			line, err := factLine(ctx, c, row, loc)
			if err != nil {
				return err
			}
			if textPtr(row, "valide_au") == nil {
				profile.CurrentFacts = append(profile.CurrentFacts, line)
			} else {
				profile.FactHistory = append(profile.FactHistory, line)
			}
		}
		confRows, err := rowMap(ctx, c, "SELECT * FROM confiance WHERE personne_id=? ORDER BY id", pid)
		if err != nil {
			return err
		}
		for _, row := range confRows {
			line, err := trustLine(ctx, c, row, loc)
			if err != nil {
				return err
			}
			if textPtr(row, "valide_au") == nil {
				current := line
				profile.Trust = &current
			} else {
				profile.TrustHistory = append(profile.TrustHistory, line)
			}
		}
		// the card of a person in reach is whole (#771, Q1): a relation names the other person even out of reach
		relationRows, err := rowMap(ctx, c,
			"SELECT r.type, r.source, a.nom AS de_nom, b.nom AS vers_nom FROM relation r "+
				"JOIN main.personne a ON a.id=r.de_personne_id JOIN main.personne b ON b.id=r.vers_personne_id "+
				"WHERE (r.de_personne_id=? OR r.vers_personne_id=?) AND r.valide_au IS NULL AND "+
				d.reachPersonCondition("a")+" AND "+d.reachPersonCondition("b"), pid, pid)
		if err != nil {
			return err
		}
		for _, row := range relationRows {
			profile.Relations = append(profile.Relations, RelationLine{
				FromName: rowString(row, "de_nom"), ToName: rowString(row, "vers_nom"),
				Type: rowString(row, "type"), Source: rowString(row, "source"),
			})
		}
		topicRows, err := rowMap(ctx, c,
			"SELECT s.slug, s.libelle, ps.role FROM personne_sujet ps JOIN sujet s ON s.id=ps.sujet_id "+
				"WHERE ps.personne_id=? AND ps.valide_au IS NULL AND "+d.reachTopicListed("s")+" ORDER BY s.slug", pid)
		if err != nil {
			return err
		}
		for _, row := range topicRows {
			profile.Topics = append(profile.Topics, PersonTopicLine{
				Slug: rowString(row, "slug"), Caption: rowString(row, "libelle"), Role: textPtr(row, "role"),
			})
		}
		noteRows, err := rowMap(ctx, c,
			"SELECT * FROM note WHERE objet_table='personne' AND objet_id=? AND valide_au IS NULL AND "+
				unsealedNoteCondition("note")+" ORDER BY id", pid)
		if err != nil {
			return err
		}
		for _, row := range noteRows {
			profile.Notes = append(profile.Notes, PersonNoteLine{
				ID: mustInt(row, "id"), Text: rowString(row, "texte"), Author: rowString(row, "auteur"),
				From: localPtr(rowString(row, "valide_du"), loc),
			})
		}
		last, err := oneRow(ctx, c, "SELECT le FROM v_derniere_interaction WHERE personne_id=?", pid)
		if err != nil {
			return err
		}
		if core.IsPersonSealed(rowString(person, "scelle_le")) {
			profile.Seal = core.SealStateName(mustInt(person, "scelle_ecriture") != 0)
		} else if last != nil {
			profile.LastInteraction = localPtr(rowString(last, "le"), loc)
		}
		if err := d.cutCardOnConn(ctx, c, &profile); err != nil {
			return err
		}
		result.Profile = profile
		return nil
	})
	if err != nil {
		return PersonShowResult{}, err
	}
	return result, nil
}

// PersonHistoryMarkers answers {person id: {field: marker}} for the trust and facts that
// reached three versions (`services_memoire.historique_personnes`): attributes nil reads
// every fact, an empty non-nil list reads none. Degrees the Python module names « trust »
// and, for facts, the English attribute name.
func (d *DB) PersonHistoryMarkers(ctx context.Context, personIDs []int64, attributes []string) (map[int64]map[string]string, error) {
	set := map[int64]bool{}
	for _, id := range personIDs {
		if id != 0 {
			set[id] = true
		}
	}
	ids := sortedInt64Keys(set)
	out := map[int64]map[string]string{}
	if len(ids) == 0 {
		return out, nil
	}
	marks := placeHolders(len(ids))
	err := d.readConn(ctx, func(c *sql.Conn) error {
		confRows, err := rowMap(ctx, c,
			fmt.Sprintf("SELECT id, personne_id, niveau, valide_au, remplace_id FROM confiance WHERE personne_id IN (%s) ORDER BY id DESC", marks), int64Args(ids)...)
		if err != nil {
			return err
		}
		byPerson := map[int64][]map[string]any{}
		for _, row := range confRows {
			if pid, ok := mapInt(row, "personne_id"); ok {
				byPerson[pid] = append(byPerson[pid], row)
			}
		}
		for pid, rows := range byPerson {
			current := currentVersionRow(rows)
			if current == nil {
				continue
			}
			if marker, ok := versionMarkerFor(current, rows, func(row map[string]any) string {
				return core.TrustLevelEnglish(rowString(row, "niveau"))
			}); ok {
				out[pid] = map[string]string{"trust": marker}
			}
		}
		var factRows []map[string]any
		args := int64Args(ids)
		if attributes == nil {
			factRows, err = rowMap(ctx, c,
				fmt.Sprintf("SELECT id, personne_id, attribut, valeur, valide_au, remplace_id FROM fait_personne WHERE personne_id IN (%s) ORDER BY id DESC", marks), args...)
		} else if len(attributes) > 0 {
			inArgs := append(append([]any{}, args...), stringArgs(attributes)...)
			factRows, err = rowMap(ctx, c,
				fmt.Sprintf("SELECT id, personne_id, attribut, valeur, valide_au, remplace_id FROM fait_personne WHERE personne_id IN (%s) AND attribut IN (%s) ORDER BY id DESC",
					marks, placeHolders(len(attributes))), inArgs...)
		}
		if err != nil {
			return err
		}
		factsByPerson := map[int64][]map[string]any{}
		for _, row := range factRows {
			if pid, ok := mapInt(row, "personne_id"); ok {
				factsByPerson[pid] = append(factsByPerson[pid], row)
			}
		}
		for pid, rows := range factsByPerson {
			byID := versionRowsByID(rows, func(row map[string]any) string { return rowString(row, "valeur") })
			currentByAttr := map[string]map[string]any{}
			for _, row := range rows {
				attr := rowString(row, "attribut")
				if textPtr(row, "valide_au") == nil {
					if _, seen := currentByAttr[attr]; !seen {
						currentByAttr[attr] = row
					}
				}
			}
			for attr, current := range currentByAttr {
				chain := core.ReplaceChain(mustInt(current, "id"), byID)
				if marker, ok := core.VersionMarker(chain, core.MaxVersionValue); ok && mustInt(current, "remplace_id") != 0 {
					if out[pid] == nil {
						out[pid] = map[string]string{}
					}
					out[pid][core.FactAttributeEnglish(attr)] = marker
				}
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func int64Args(ids []int64) []any {
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	return args
}

func stringArgs(values []string) []any {
	args := make([]any, len(values))
	for i, v := range values {
		args[i] = v
	}
	return args
}

// currentVersionRow answers the open row of a version chain read newest first, nil when
// every version is closed.
func currentVersionRow(rows []map[string]any) map[string]any {
	for _, row := range rows {
		if textPtr(row, "valide_au") == nil {
			return row
		}
	}
	return nil
}

// versionRowsByID indexes version rows by id with their marker value.
func versionRowsByID(rows []map[string]any, valueOf func(map[string]any) string) map[int64]core.VersionRow {
	byID := map[int64]core.VersionRow{}
	for _, row := range rows {
		id := mustInt(row, "id")
		byID[id] = core.VersionRow{ID: id, Value: valueOf(row), ReplacesID: mustInt(row, "remplace_id")}
	}
	return byID
}

// versionMarkerFor answers the marker of one current row, false below three versions or when
// the row replaces nothing.
func versionMarkerFor(current map[string]any, rows []map[string]any, valueOf func(map[string]any) string) (string, bool) {
	if mustInt(current, "remplace_id") == 0 {
		return "", false
	}
	chain := core.ReplaceChain(mustInt(current, "id"), versionRowsByID(rows, valueOf))
	return core.VersionMarker(chain, core.MaxVersionValue)
}

// sealedAmong are the sealed persons, whose messages give no date.
func sealedAmong(ctx context.Context, c *sql.Conn) (map[int64]bool, error) {
	rows, err := rowMap(ctx, c, sealedPersonIDsSQL)
	out := map[int64]bool{}
	for _, row := range rows {
		out[mustInt(row, "id")] = true
	}
	return out, err
}
