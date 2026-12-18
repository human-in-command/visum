// The topic writes (ported from `sujet_poser` of `assistant/services_memoire.py` and `sujet_depot`
// of `assistant/services_routage.py`): `topic set`, the create-or-update of a topic, and `topic
// repo`, the ranked topic-to-repository link, versioned and protected once the owner stated it.
// The vocabulary lives in internal/core; this file holds the SQL.
//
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

// The refusals of the topic writes: named errors, the caller words them.
var (
	// ErrTopicCaptionRequired: a new topic needs a caption (`sujet_poser`).
	ErrTopicCaptionRequired = errors.New("a caption is required to create a topic")
	// ErrRankStartsAtOne: a rank below 1 (`sujet_depot`).
	ErrRankStartsAtOne = errors.New("the rank starts at 1")
	// ErrRepoUnknown: `topic set --repo` naming a repository whose exact name is not there.
	ErrRepoUnknown = errors.New("unknown repository")
)

// TopicSetInput is one `topic set`: the slug (normalized by the caller), the optional columns, and
// the repository name to resolve exactly. A nil option never stood; an empty caption stands as empty.
type TopicSetInput struct {
	Slug     string
	Caption  *string // libelle
	Scope    *string // perimetre
	Repo     *string // resolved to its id when it stands
	Project  *string // projet_tracker
	Keywords *string // mots_cles
	By       string
	Now      string
}

// TopicSetResult is what `topic set` answers: the topic, whether it was created, the columns the
// update changed (in the order the reference writes them).
type TopicSetResult struct {
	ID       int64
	Slug     string
	Created  bool
	Modified []string
}

// TopicSet creates or updates a topic (`sujet_poser`): an existing slug is updated with the given
// columns only, journaled; a new slug needs a caption and is inserted traced. The repository of
// `--repo` is resolved by its exact name, before any write.
func (d *DB) TopicSet(ctx context.Context, in TopicSetInput) (TopicSetResult, error) {
	var out TopicSetResult
	err := d.tx(ctx, func(c *sql.Conn) error {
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
			out, err = d.topicUpdateOnConn(ctx, c, in, existant, changes)
			return err
		}
		out, err = d.topicCreateOnConn(ctx, c, in, changes)
		return err
	})
	return out, err
}

// topicRepoValueOnConn resolves the repository of `--repo` by its exact name: its id, or nil when
// the option never stood. An unknown name refuses (`ErrRepoUnknown`).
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

// topicSetChanges lists the columns the reference considers, in its order; the absent ones are left
// out, the resolved repository last.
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

// topicUpdateOnConn updates an existing topic with the given columns only, journaled; no column
// given changes nothing.
func (d *DB) topicUpdateOnConn(ctx context.Context, c *sql.Conn, in TopicSetInput,
	existant map[string]any, changes []Field) (TopicSetResult, error) {
	id := mustInt(existant, "id")
	out := TopicSetResult{ID: id, Slug: in.Slug, Modified: []string{}}
	if len(changes) == 0 {
		return out, nil
	}
	changed, err := d.updateTracedOnConn(ctx, c, "sujet", id, in.By, 0, changes...)
	if err != nil {
		return out, err
	}
	for _, field := range changed {
		out.Modified = append(out.Modified, field.Name)
	}
	return out, nil
}

// topicCreateOnConn inserts a new topic, traced; it needs a caption.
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

// TopicRepoSetInput is one `topic repo` link: the references as written, the rank as given (0 when
// the option never stood), the reason, the stored source ("" when the option never stood) and the
// owner's approval when the source demands it.
type TopicRepoSetInput struct {
	TopicRef string
	RepoRef  string
	Rank     int
	Reason   *string
	Source   string
	ParoleID int64
	By       string
	Now      string
}

// TopicRepoSetResult is what `topic repo` answers: the topic and repository names, the rank (0 when
// the link was conserved), and the outcome: conserved (the owner stated it, a weaker source keeps
// it), wrote (a new version), or neither (nothing changed).
type TopicRepoSetResult struct {
	TopicSlug string
	RepoName  string
	Rank      int
	Conserved bool
	Wrote     bool
}

// TopicRepoSet links a topic to a repository (`sujet_depot`): the link is versioned; rank 1 also
// makes the repository the primary one of the topic. A link the owner stated (`dit_titulaire`) is
// kept against any weaker source.
func (d *DB) TopicRepoSet(ctx context.Context, in TopicRepoSetInput) (TopicRepoSetResult, error) {
	var out TopicRepoSetResult
	err := d.tx(ctx, func(c *sql.Conn) error {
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
			[]Field{{Name: "rang", Value: int64(rang)}, {Name: "raison", Value: optionalText(raison)},
				{Name: "source", Value: source}, {Name: "parole_id", Value: nullInt64(in.ParoleID)}},
			in.Now, in.By, in.ParoleID)
		if err != nil {
			return err
		}
		if rang == 1 { // rank 1 makes the repository the primary one of the topic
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

// topicResolveOnConn resolves a topic reference exactly (`trouver_sujet`).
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

// depotResolveOnConn resolves a repository reference (`_depot_par_nom`): a current depot by id, by
// its name, else by its comparison key (`cle_depot`); none answers, DepotNotFoundError.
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
		if core.NormalizeName(rowString(candidate, "nom")) == key {
			return candidate, nil
		}
	}
	return nil, fmt.Errorf("%w: %s", ErrRepoNotFound, trimmed)
}
