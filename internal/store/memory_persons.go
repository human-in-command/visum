// Strictly read-only: nothing written, nothing journaled.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"sort"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

type PersonBrief struct {
	ID   int64  `json:"id"`
	Slug string `json:"slug"`
	Name string `json:"name"`
}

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

type PersonSearchResult struct {
	Query   string      `json:"query"`
	Results []PersonHit `json:"results"`
}

type IdentityCardLine struct {
	ID      int64   `json:"id"`
	System  string  `json:"system"`
	Account *string `json:"account"`
	Type    string  `json:"type"`
	Value   string  `json:"value"`
}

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

type TrustLine struct {
	Level    string  `json:"level"`
	Reason   *string `json:"reason"`
	Source   string  `json:"source"`
	Approval *string `json:"approval"`
	From     *string `json:"from"`
	To       *string `json:"to"`
}

type RelationLine struct {
	FromName string `json:"from"`
	ToName   string `json:"towards"`
	Type     string `json:"type"`
	Source   string `json:"source"`
}

type PersonTopicLine struct {
	Slug    string  `json:"slug"`
	Caption string  `json:"caption"`
	Role    *string `json:"role"`
}

type PersonNoteLine struct {
	ID       int64   `json:"id"`
	Text     string  `json:"text"`
	Author   string  `json:"author"`
	Source   *string `json:"source"`
	Approval *string `json:"approval"`
	From     *string `json:"from"`
}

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

type PersonShowResult struct {
	Profile        PersonProfile
	ResolutionNote string
}

// A nil or 0 limit reads 10.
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
		if len(ids) == 0 {
			return nil
		}
		sealed, err := sealedAmong(ctx, c)
		if err != nil {
			return err
		}
		cards, err := loadPersonSearchCards(ctx, c, ids)
		if err != nil {
			return err
		}
		lastByID, err := loadPersonLastInteractions(ctx, c, unsealedPersonIDs(ids, sealed))
		if err != nil {
			return err
		}
		for _, id := range ids {
			row := byID[id]
			card := cards[id]
			last := "" // a sealed person's last message is never dated
			if !sealed[id] {
				last = lastByID[id]
			}
			result.Results = append(result.Results, PersonHit{
				ID: id, Slug: rowString(row, "slug"), Name: personNameOf(row),
				Score: bestScore[id], Via: bestVia[id],
				Function: textPtr(card, "fonction"), Organization: textPtr(card, "organisation"),
				Trust: textPtr(card, "confiance"), LastInteraction: localPtr(last, loc),
			})
		}
		return nil
	})
	if err != nil {
		return PersonSearchResult{}, err
	}
	return result, nil
}

func unsealedPersonIDs(ids []int64, sealed map[int64]bool) []int64 {
	out := make([]int64, 0, len(ids))
	for _, id := range ids {
		if !sealed[id] {
			out = append(out, id)
		}
	}
	return out
}

func loadPersonSearchCards(ctx context.Context, c *sql.Conn, ids []int64) (map[int64]map[string]any, error) {
	cards := map[int64]map[string]any{}
	for _, chunk := range core.ChunkSlice(ids, 500) {
		query := "SELECT p.id AS personne_id," +
			" (SELECT valeur FROM fait_personne f WHERE f.personne_id=p.id AND f.attribut='fonction' AND f.valide_au IS NULL) AS fonction," +
			" (SELECT valeur FROM fait_personne f WHERE f.personne_id=p.id AND f.attribut='organisation' AND f.valide_au IS NULL) AS organisation," +
			" (SELECT niveau FROM confiance c WHERE c.personne_id=p.id AND c.valide_au IS NULL) AS confiance" +
			" FROM personne p WHERE p.id IN (" + placeHolders(len(chunk)) + ")"
		rows, err := rowMap(ctx, c, query, int64Args(chunk)...)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			if pid, ok := mapInt(row, "personne_id"); ok {
				cards[pid] = row
			}
		}
	}
	return cards, nil
}

func loadPersonLastInteractions(ctx context.Context, c *sql.Conn, ids []int64) (map[int64]string, error) {
	out := map[int64]string{}
	for _, chunk := range core.ChunkSlice(ids, 500) {
		query := "SELECT p.id AS personne_id, " + personLastInteractionExpr("p.id", "") +
			" AS derniere_interaction FROM personne p WHERE p.id IN (" + placeHolders(len(chunk)) + ")"
		rows, err := rowMap(ctx, c, query, int64Args(chunk)...)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			if pid, ok := mapInt(row, "personne_id"); ok {
				if value, ok := mapText(row, "derniere_interaction"); ok {
					out[pid] = value
				}
			}
		}
	}
	return out, nil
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

func (d *DB) PersonShow(ctx context.Context, ref string, loc *time.Location) (PersonShowResult, error) {
	var result PersonShowResult
	err := d.readConn(ctx, func(c *sql.Conn) error {
		person, note, err := resolvePersonOnConn(ctx, c, ref)
		if err != nil {
			return err
		}
		result.ResolutionNote = note
		profile, err := d.personProfileOnConn(ctx, c, person, loc)
		if err != nil {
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

func (d *DB) personProfileOnConn(ctx context.Context, c *sql.Conn, person map[string]any, loc *time.Location) (PersonProfile, error) {
	profile := newPersonProfile(person)
	if err := fillMergedInto(ctx, c, person, &profile); err != nil {
		return PersonProfile{}, err
	}
	if err := d.fillAliases(ctx, c, &profile); err != nil {
		return PersonProfile{}, err
	}
	if err := d.fillIdentities(ctx, c, &profile); err != nil {
		return PersonProfile{}, err
	}
	if err := fillFacts(ctx, c, &profile, loc); err != nil {
		return PersonProfile{}, err
	}
	if err := fillTrust(ctx, c, &profile, loc); err != nil {
		return PersonProfile{}, err
	}
	if err := d.fillRelations(ctx, c, &profile); err != nil {
		return PersonProfile{}, err
	}
	if err := d.fillTopics(ctx, c, &profile); err != nil {
		return PersonProfile{}, err
	}
	if err := fillNotes(ctx, c, &profile, loc); err != nil {
		return PersonProfile{}, err
	}
	if err := fillSealAndLastInteraction(ctx, c, person, &profile, loc); err != nil {
		return PersonProfile{}, err
	}
	if err := d.cutCardOnConn(ctx, c, &profile); err != nil {
		return PersonProfile{}, err
	}
	return profile, nil
}

func (d *DB) fillRelations(ctx context.Context, c *sql.Conn, profile *PersonProfile) error {
	// the card of a person in reach is whole (#771, Q1): a relation names the other person even out of reach
	relationRows, err := rowMap(ctx, c,
		"SELECT r.type, r.source, a.nom AS de_nom, b.nom AS vers_nom FROM relation r "+
			"JOIN main.personne a ON a.id=r.de_personne_id JOIN main.personne b ON b.id=r.vers_personne_id "+
			"WHERE (r.de_personne_id=? OR r.vers_personne_id=?) AND r.valide_au IS NULL AND "+
			d.reachPersonCondition("a")+" AND "+d.reachPersonCondition("b"), profile.ID, profile.ID)
	if err != nil {
		return err
	}
	for _, row := range relationRows {
		profile.Relations = append(profile.Relations, RelationLine{
			FromName: rowString(row, "de_nom"), ToName: rowString(row, "vers_nom"),
			Type: rowString(row, "type"), Source: rowString(row, "source"),
		})
	}
	return nil
}

// Nil attributes reads every fact, an empty non-nil list none.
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
		if err := addTrustMarkers(ctx, c, out, marks, ids); err != nil {
			return err
		}
		factRows, err := factVersionRows(ctx, c, marks, ids, attributes)
		if err != nil {
			return err
		}
		addFactMarkers(out, factRows)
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

// nil when every version is closed.
func currentVersionRow(rows []map[string]any) map[string]any {
	for _, row := range rows {
		if textPtr(row, "valide_au") == nil {
			return row
		}
	}
	return nil
}

func versionRowsByID(rows []map[string]any, valueOf func(map[string]any) string) map[int64]core.VersionRow {
	byID := map[int64]core.VersionRow{}
	for _, row := range rows {
		id := mustInt(row, "id")
		byID[id] = core.VersionRow{ID: id, Value: valueOf(row), ReplacesID: mustInt(row, "remplace_id")}
	}
	return byID
}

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
