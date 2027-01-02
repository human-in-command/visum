//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

var (
	ErrPersonNotFound         = errors.New("person not found")
	ErrAmbiguousPerson        = errors.New("ambiguous person")
	ErrCaseNotFound           = errors.New("case not found")
	ErrGroupNotFound          = errors.New("group not found")
	ErrEmptySearch            = errors.New("empty search text")
	ErrInvalidScope           = errors.New("unreadable scope")
	ErrUnknownLinkSystem      = errors.New("unknown link system")
	ErrEmptyLinkValue         = errors.New("empty value")
	ErrInvalidInventorySort   = errors.New("unknown inventory sort")
	ErrInvalidInventoryStatus = errors.New("unknown inventory status")
	ErrInvalidInventoryNature = errors.New("unknown inventory nature")
)

const ResolutionScoreThreshold = 0.8

const SearchScoreThreshold = 0.6

func listLimitValue(requested *int, def int) int {
	return core.ListLimit(requested, &def)
}

// An unparseable stored value answers as written: a read never crashes on a bad row.
func localPtr(iso string, loc *time.Location) *string {
	if iso == "" {
		return nil
	}
	parsed, err := core.ParseUTC(iso)
	if err != nil {
		out := iso
		return &out
	}
	out := core.LocalISO(parsed, loc)
	return &out
}

func mapText(row map[string]any, key string) (string, bool) {
	switch value := row[key].(type) {
	case string:
		return value, true
	case []byte:
		return string(value), true
	default:
		return "", false
	}
}

func mapInt(row map[string]any, key string) (int64, bool) {
	switch value := row[key].(type) {
	case int64:
		return value, true
	case float64:
		return int64(value), true
	case int:
		return int64(value), true
	default:
		return 0, false
	}
}

func textPtr(row map[string]any, key string) *string {
	if value, ok := mapText(row, key); ok {
		return &value
	}
	return nil
}

func intPtr(row map[string]any, key string) *int64 {
	if value, ok := mapInt(row, key); ok {
		return &value
	}
	return nil
}

func personNameOf(row map[string]any) string {
	name, _ := mapText(row, "nom")
	return name
}

func bestPersonScore(text string, row map[string]any, aliases []string) (float64, string) {
	name := personNameOf(row)
	best := core.NameProximity(text, name)
	via := name
	for _, candidate := range append(append([]string{}, aliases...), strings.ReplaceAll(rowString(row, "slug"), "-", " ")) {
		if score := core.NameProximity(text, candidate); score > best {
			best, via = score, candidate
		}
	}
	return best, via
}

func rowString(row map[string]any, key string) string {
	value, _ := mapText(row, key)
	return value
}

func scoredPersons(ctx context.Context, c *sql.Conn, text string) ([]core.ScoredEntity, map[int64]map[string]any, map[int64]float64, map[int64]string, error) {
	return scoredPersonsBy(ctx, c, text, "1=1")
}

// scoredPersonsBy is scoredPersons matching the surnames that hold aliases: a search shows what matched, so under a
// reach it matches the ones the card shows.
func scoredPersonsBy(ctx context.Context, c *sql.Conn, text, aliasCondition string) ([]core.ScoredEntity,
	map[int64]map[string]any, map[int64]float64, map[int64]string, error) {
	aliasRows, err := rowMap(ctx, c, "SELECT personne_id, alias FROM personne_alias WHERE "+aliasCondition)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	aliases := map[int64][]string{}
	for _, row := range aliasRows {
		if pid, ok := mapInt(row, "personne_id"); ok {
			if alias, ok := mapText(row, "alias"); ok {
				aliases[pid] = append(aliases[pid], alias)
			}
		}
	}
	indexRows, err := rowMap(ctx, c, "SELECT id AS personne_id, slug, nom FROM personne WHERE archive_le IS NULL")
	if err != nil {
		return nil, nil, nil, nil, err
	}
	scores := []core.ScoredEntity{}
	byID := map[int64]map[string]any{}
	bestScore := map[int64]float64{}
	bestVia := map[int64]string{}
	for _, row := range indexRows {
		pid, ok := mapInt(row, "personne_id")
		if !ok {
			continue
		}
		score, via := bestPersonScore(text, row, aliases[pid])
		scores = append(scores, core.ScoredEntity{ID: pid, Score: score})
		byID[pid] = row
		bestScore[pid] = score
		bestVia[pid] = via
	}
	return scores, byID, bestScore, bestVia, nil
}

func personBySlugOfName(ctx context.Context, c *sql.Conn, ref string) (map[string]any, error) {
	row, err := oneRow(ctx, c, "SELECT * FROM personne WHERE slug=?", core.SlugName(ref))
	if err != nil || row == nil {
		return row, err
	}
	id, _ := mapInt(row, "id")
	carriers := []core.PersonNameRef{}
	people, err := rowMap(ctx, c, "SELECT id, nom FROM personne WHERE archive_le IS NULL")
	if err != nil {
		return nil, err
	}
	for _, p := range people {
		if pid, ok := mapInt(p, "id"); ok {
			carriers = append(carriers, core.PersonNameRef{ID: pid, Name: rowString(p, "nom")})
		}
	}
	aliasRows, err := rowMap(ctx, c,
		"SELECT a.personne_id AS id, a.alias AS nom FROM personne_alias a JOIN personne p ON p.id=a.personne_id WHERE p.archive_le IS NULL")
	if err != nil {
		return nil, err
	}
	for _, p := range aliasRows {
		if pid, ok := mapInt(p, "id"); ok {
			carriers = append(carriers, core.PersonNameRef{ID: pid, Name: rowString(p, "nom")})
		}
	}
	if len(core.HomonymIDs(ref, carriers, id)) > 0 {
		return nil, nil
	}
	return row, nil
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func resolvePersonOnConn(ctx context.Context, c *sql.Conn, ref string) (map[string]any, string, error) {
	ref = strings.TrimSpace(ref)
	var row map[string]any
	var err error
	if isDigits(ref) {
		id, _ := strconv.ParseInt(ref, 10, 64)
		row, err = oneRow(ctx, c, "SELECT * FROM personne WHERE id=?", id)
	} else {
		row, err = oneRow(ctx, c, "SELECT * FROM personne WHERE slug=?", ref)
		if err == nil && row == nil {
			row, err = personBySlugOfName(ctx, c, ref)
		}
	}
	if err != nil {
		return nil, "", err
	}
	if row != nil {
		return row, "", nil
	}
	if isDigits(ref) || core.NormalizeName(ref) == "" {
		return nil, "", fmt.Errorf("%w: %s", ErrPersonNotFound, ref)
	}
	scores, byID, bestScore, _, err := scoredPersons(ctx, c, ref)
	if err != nil {
		return nil, "", err
	}
	verdict, ids := core.DecideResolution(scores, ResolutionScoreThreshold)
	switch verdict {
	case core.ResolutionUnique:
		found, err := oneRow(ctx, c, "SELECT * FROM personne WHERE id=?", ids[0])
		if err != nil {
			return nil, "", err
		}
		if found == nil {
			return nil, "", fmt.Errorf("%w: %s", ErrPersonNotFound, ref)
		}
		note := fmt.Sprintf("resolved from %q: #%d %s (%s)", ref, ids[0], personNameOf(found), rowString(found, "slug"))
		return found, note, nil
	case core.ResolutionAmbiguous:
		parts := make([]string, 0, len(ids))
		for _, id := range ids {
			row := byID[id]
			parts = append(parts, fmt.Sprintf("#%d %s [%s] (%.2f)", id, personNameOf(row), rowString(row, "slug"), bestScore[id]))
		}
		return nil, "", fmt.Errorf("%w: %q matches several people: %s (specify the id or slug)", ErrAmbiguousPerson, ref, strings.Join(parts, "; "))
	case core.ResolutionNone:
		return nil, "", fmt.Errorf("%w: %s", ErrPersonNotFound, ref)
	default:
		return nil, "", fmt.Errorf("%w: %s", ErrPersonNotFound, ref)
	}
}

func (d *DB) resolvePerson(ctx context.Context, ref string) (map[string]any, string, error) {
	var row map[string]any
	var note string
	err := d.readConn(ctx, func(c *sql.Conn) error {
		var err error
		row, note, err = resolvePersonOnConn(ctx, c, ref)
		return err
	})
	return row, note, err
}

func approvalLabel(ctx context.Context, c *sql.Conn, approvalID int64) (*string, error) {
	if approvalID == 0 {
		return nil, nil
	}
	row, err := oneRow(ctx, c,
		"SELECT canal_fil, canal_msg, statut_verif, source, ref_externe, citation FROM parole WHERE id=?", approvalID)
	if err != nil || row == nil {
		return nil, err
	}
	source := rowString(row, "source")
	var label string
	switch {
	case source == "declaree":
		label = "declared: " + rowString(row, "citation")
	case source != "" && source != "bridge":
		ref := rowString(row, "ref_externe")
		if ref == "" {
			if msg, ok := mapInt(row, "canal_msg"); ok {
				ref = strconv.FormatInt(msg, 10)
			}
		}
		label = strings.TrimSpace(source + " " + ref)
	default:
		fil, _ := mapInt(row, "canal_fil")
		msg, _ := mapInt(row, "canal_msg")
		label = fmt.Sprintf("thread %d msg %d", fil, msg)
	}
	cut, err := reachOnConn(ctx, c)
	if err != nil {
		return nil, err
	}
	if cut {
		label = core.ApprovalKind(label)
	}
	return &label, nil
}

func sortedInt64Keys(set map[int64]bool) []int64 {
	ids := make([]int64, 0, len(set))
	for id := range set {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}
