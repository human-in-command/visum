//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

var (
	ErrTopicCaptionRequired = errors.New("a caption is required to create a topic")
	ErrRankStartsAtOne      = errors.New("the rank starts at 1")
	ErrRepoUnknown          = errors.New("unknown repository")
	ErrScopeNeedsApproval   = errors.New("this scope change needs the owner's approval")
)

// The caller normalizes the slug. A nil option was not given; an empty caption is stored as empty.
type TopicSetInput struct {
	Slug     string
	Caption  *string
	Scope    *string
	Repo     *string
	Project  *string
	Keywords *string
	By       string
	Now      string
	ParoleID int64
}

type TopicSetResult struct {
	ID       int64
	Slug     string
	Created  bool
	Modified []string
}

func (d *DB) TopicSet(ctx context.Context, in TopicSetInput) (TopicSetResult, error) {
	var out TopicSetResult
	err := d.txKeeping(ctx, in.ParoleID, func(c *sql.Conn) error {
		depotValue, err := topicRepoValueOnConn(ctx, c, in.Repo)
		if err != nil {
			return err
		}
		changes := topicSetChanges(in, depotValue)
		existant, err := oneRow(ctx, c, "SELECT * FROM sujet WHERE slug=?", in.Slug)
		if err != nil {
			return err
		}
		if existant != nil {
			if in.ParoleID == 0 && in.Scope != nil &&
				core.TopicScopeChangeRequiresApproval(rowString(existant, "perimetre"), *in.Scope) {
				return ErrScopeNeedsApproval
			}
			out, err = d.topicUpdateOnConn(ctx, c, in, existant, changes)
			return err
		}
		out, err = d.topicCreateOnConn(ctx, c, in, changes)
		return err
	})
	return out, err
}

func topicRepoValueOnConn(ctx context.Context, c *sql.Conn, repo *string) (any, error) {
	if repo == nil || *repo == "" {
		return nil, nil
	}
	row, err := oneRow(ctx, c, "SELECT id FROM depot WHERE nom=?", *repo)
	if err != nil {
		return nil, err
	}
	if row == nil {
		return nil, fmt.Errorf("%w: %s", ErrRepoUnknown, *repo)
	}
	return mustInt(row, "id"), nil
}

func topicSetChanges(in TopicSetInput, depotValue any) []Field {
	changes := []Field{}
	if in.Caption != nil {
		changes = append(changes, Field{Name: "libelle", Value: *in.Caption})
	}
	if in.Scope != nil {
		changes = append(changes, Field{Name: "perimetre", Value: *in.Scope})
	}
	if in.Project != nil {
		changes = append(changes, Field{Name: "projet_tracker", Value: *in.Project})
	}
	if in.Keywords != nil {
		changes = append(changes, Field{Name: "mots_cles", Value: *in.Keywords})
	}
	if depotValue != nil {
		changes = append(changes, Field{Name: "depot_id", Value: depotValue})
	}
	return changes
}

func (d *DB) topicUpdateOnConn(ctx context.Context, c *sql.Conn, in TopicSetInput,
	existant map[string]any, changes []Field) (TopicSetResult, error) {
	id := mustInt(existant, "id")
	out := TopicSetResult{ID: id, Slug: in.Slug, Modified: []string{}}
	if len(changes) == 0 {
		return out, nil
	}
	changed, err := d.updateTracedOnConn(ctx, c, "sujet", id, in.By, in.ParoleID, changes...)
	if err != nil {
		return out, err
	}
	for _, field := range changed {
		out.Modified = append(out.Modified, field.Name)
	}
	return out, nil
}

func (d *DB) topicCreateOnConn(ctx context.Context, c *sql.Conn, in TopicSetInput,
	changes []Field) (TopicSetResult, error) {
	if in.Caption == nil || *in.Caption == "" {
		return TopicSetResult{}, ErrTopicCaptionRequired
	}
	fields := append(append([]Field{}, changes...), Field{Name: "slug", Value: in.Slug})
	id, err := d.insertTracedOnConn(ctx, c, "sujet", in.By, 0, true, fields...)
	if err != nil {
		return TopicSetResult{}, err
	}
	return TopicSetResult{ID: id, Slug: in.Slug, Created: true}, nil
}

// Rank 0 and source "" mean the option was not given; some sources demand the owner's approval.
type TopicRepoSetInput struct {
	TopicRef string
	RepoRef  string
	Rank     int64
	Reason   *string
	Source   string
	ParoleID int64
	By       string
	Now      string
}

// Rank is 0 when the link was conserved: the owner stated it and a weaker source does not replace it.
type TopicRepoSetResult struct {
	TopicSlug string
	RepoName  string
	Rank      int64
	Conserved bool
	Wrote     bool
}

// A link the owner stated (`dit_titulaire`) is kept against any weaker source.
func (d *DB) TopicRepoSet(ctx context.Context, in TopicRepoSetInput) (TopicRepoSetResult, error) {
	var out TopicRepoSetResult
	err := d.txKeeping(ctx, in.ParoleID, func(c *sql.Conn) error {
		sujet, err := topicResolveOnConn(ctx, c, in.TopicRef)
		if err != nil {
			return err
		}
		repo, err := depotResolveOnConn(ctx, c, in.RepoRef)
		if err != nil {
			return err
		}
		sujetID, repoID := mustInt(sujet, "id"), mustInt(repo, "id")
		rang := in.Rank
		if rang == 0 {
			rang = 1
		}
		if rang < 1 {
			return ErrRankStartsAtOne
		}
		source := in.Source
		if source == "" {
			source = "suppose" //nolint:misspell // stored source, shared with Python
		}
		out.TopicSlug, out.RepoName = rowString(sujet, "slug"), rowString(repo, "nom")
		courant, err := oneRow(ctx, c,
			"SELECT * FROM sujet_depot WHERE sujet_id=? AND depot_id=? AND valide_au IS NULL", sujetID, repoID)
		if err != nil {
			return err
		}
		if courant != nil && rowString(courant, "source") == "dit_titulaire" && source != "dit_titulaire" {
			out.Conserved = true
			return nil
		}
		raison := in.Reason
		if raison == nil && courant != nil {
			raison = textPtr(courant, "raison")
		}
		_, cree, err := d.versionOnConn(ctx, c, "sujet_depot",
			[]Field{{Name: "sujet_id", Value: sujetID}, {Name: "depot_id", Value: repoID}},
			[]Field{{Name: "rang", Value: rang}, {Name: "raison", Value: optionalText(raison)},
				{Name: "source", Value: source}, {Name: "parole_id", Value: nullInt64(in.ParoleID)}},
			in.Now, in.By, in.ParoleID)
		if err != nil {
			return err
		}
		if rang == 1 {
			if _, err := d.updateTracedOnConn(ctx, c, "sujet", sujetID, in.By, in.ParoleID,
				Field{Name: "depot_id", Value: repoID}); err != nil {
				return err
			}
		}
		out.Rank, out.Wrote = rang, cree
		return nil
	})
	return out, err
}

func topicResolveOnConn(ctx context.Context, c *sql.Conn, ref string) (map[string]any, error) {
	trimmed := strings.TrimSpace(ref)
	var row map[string]any
	var err error
	if isDigits(trimmed) {
		id, _ := strconv.ParseInt(trimmed, 10, 64)
		row, err = oneRow(ctx, c, "SELECT * FROM sujet WHERE id=?", id)
	} else {
		row, err = oneRow(ctx, c, "SELECT * FROM sujet WHERE slug=?", trimmed)
	}
	if err != nil {
		return nil, err
	}
	if row == nil {
		return nil, fmt.Errorf("%w: %s", ErrTopicNotFound, trimmed)
	}
	return row, nil
}

func depotResolveOnConn(ctx context.Context, c *sql.Conn, ref string) (map[string]any, error) {
	trimmed := strings.TrimSpace(ref)
	var row map[string]any
	var err error
	if isDigits(trimmed) {
		id, _ := strconv.ParseInt(trimmed, 10, 64)
		row, err = oneRow(ctx, c, "SELECT * FROM depot WHERE valide_au IS NULL AND id=?", id)
	} else {
		row, err = oneRow(ctx, c, "SELECT * FROM depot WHERE valide_au IS NULL AND nom=?", trimmed)
	}
	if err != nil {
		return nil, err
	}
	if row != nil {
		return row, nil
	}
	current, err := rowMap(ctx, c, "SELECT * FROM depot WHERE valide_au IS NULL")
	if err != nil {
		return nil, err
	}
	key := core.NormalizeName(trimmed)
	for _, candidate := range current {
		if key != "" && core.NormalizeName(rowString(candidate, "nom")) == key {
			return candidate, nil
		}
	}
	return nil, fmt.Errorf("%w: %s", ErrRepoNotFound, trimmed)
}
