// Read-only listing and resolution helpers for configured spaces and accounts stored in SQLite
// (`visum space list`, `ResolveSpaceSlugByID`, and shared `--space` id/slug/name matching).
//
//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

// SpaceAccountLine is one active account belonging to a listed space.
type SpaceAccountLine struct {
	Slug      string
	Connector string
}

// SpaceLine is one active space with its database id, slug, name, category, and active accounts.
type SpaceLine struct {
	ID       int64
	Slug     string
	Name     string
	Category string
	Accounts []SpaceAccountLine
}

// SpaceListResult is the answer of `space list`.
type SpaceListResult struct {
	Spaces []SpaceLine
	Total  int
}

// SpaceList returns every active space ordered by id, together with its active accounts ordered by id.
func (d *DB) SpaceList(ctx context.Context) (SpaceListResult, error) {
	result := SpaceListResult{Spaces: []SpaceLine{}}
	err := d.readConn(ctx, func(c *sql.Conn) error {
		spaceRows, err := rowMap(ctx, c, "SELECT id, slug, nom, categorie FROM espace WHERE actif=1 ORDER BY id")
		if err != nil {
			return err
		}
		accountRows, err := rowMap(ctx, c, "SELECT slug, espace_id, provider FROM compte WHERE actif=1 ORDER BY id")
		if err != nil {
			return err
		}
		bySpace := map[int64][]SpaceAccountLine{}
		for _, row := range accountRows {
			sid := mustInt(row, "espace_id")
			bySpace[sid] = append(bySpace[sid], SpaceAccountLine{
				Slug:      rowString(row, "slug"),
				Connector: rowString(row, "provider"),
			})
		}
		for _, row := range spaceRows {
			id := mustInt(row, "id")
			accounts := bySpace[id]
			if accounts == nil {
				accounts = []SpaceAccountLine{}
			}
			result.Spaces = append(result.Spaces, SpaceLine{
				ID:       id,
				Slug:     rowString(row, "slug"),
				Name:     rowString(row, "nom"),
				Category: rowString(row, "categorie"),
				Accounts: accounts,
			})
		}
		result.Total = len(result.Spaces)
		return nil
	})
	if err != nil {
		return SpaceListResult{}, fmt.Errorf("read active spaces: %w", err)
	}
	return result, nil
}

// SpaceSlugByID resolves a numeric space id in SQLite to its slug, returning false when absent.
func (d *DB) SpaceSlugByID(ctx context.Context, rawID string) (string, bool, error) {
	trimmed := strings.TrimSpace(rawID)
	if !core.IsAllDigits(trimmed) {
		return "", false, nil
	}
	id, err := strconv.ParseInt(trimmed, 10, 64)
	if err != nil {
		return "", false, nil //nolint:nilerr // an integer beyond int64 matches no space row
	}
	var slug string
	var found bool
	err = d.readConn(ctx, func(c *sql.Conn) error {
		row, rerr := oneRow(ctx, c, "SELECT slug FROM espace WHERE id=?", id)
		if rerr != nil {
			return rerr
		}
		if row != nil {
			slug = rowString(row, "slug")
			found = slug != ""
		}
		return nil
	})
	return slug, found, err
}

// spaceSQLCondition builds the SQL predicate and parameters matching an `espace` row aliased as `e`
// by numeric id (when ref is digits), slug, or name (case-insensitive).
func spaceSQLCondition(ref string) (string, []any) {
	trimmed := strings.TrimSpace(ref)
	folded := strings.ToLower(trimmed)
	if core.IsAllDigits(trimmed) {
		if id, err := strconv.ParseInt(trimmed, 10, 64); err == nil {
			return "(e.id=? OR lower(e.slug)=? OR lower(e.nom)=?)", []any{id, folded, folded}
		}
	}
	return "(lower(e.slug)=? OR lower(e.nom)=?)", []any{folded, folded}
}

// spaceRowMatches reports whether an `espace` row matches a folded `--space` filter by slug, name,
// or numeric id.
func spaceRowMatches(row map[string]any, folded string) bool {
	if row == nil {
		return false
	}
	if agendaMatchesAny(row, folded, "slug", "nom") {
		return true
	}
	if core.IsAllDigits(folded) {
		if id, err := strconv.ParseInt(folded, 10, 64); err == nil {
			return mustInt(row, "id") == id
		}
	}
	return false
}
