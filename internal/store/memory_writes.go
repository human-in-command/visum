// Every write runs in one BEGIN IMMEDIATE transaction and feeds the history journal.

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
	ErrSlugTaken = errors.New("slug already taken")
)

// Fuzzy and Score let the caller refuse an approximate match.
type PersonWriteRef struct {
	ID         int64
	Slug       string
	Name       string
	Nature     string
	Fuzzy      bool
	Score      float64
	IsOwner    bool
	Archived   bool
	MergedInto *int64
	Seal       core.TargetSeal
}

func (d *DB) ResolvePersonWrite(ctx context.Context, ref string) (PersonWriteRef, error) {
	var out PersonWriteRef
	err := d.readConn(ctx, func(c *sql.Conn) error {
		var err error
		out, err = ResolvePersonWriteOnConn(ctx, c, ref)
		return err
	})
	return out, err
}

// The exact reference first, then a unique fuzzy one at a perfect score; an approximate match is the
// caller's to refuse.
func ResolvePersonWriteOnConn(ctx context.Context, c *sql.Conn, ref string) (PersonWriteRef, error) {
	row, note, err := resolvePersonOnConn(ctx, c, ref)
	if err != nil {
		return PersonWriteRef{}, err
	}
	out := PersonWriteRef{ID: mustInt(row, "id"), Slug: rowString(row, "slug"), Name: personNameOf(row),
		Nature: rowString(row, "nature"), IsOwner: mustInt(row, "est_titulaire") != 0,
		Archived: row["archive_le"] != nil, MergedInto: intPtr(row, "fusionnee_dans_id"), //nolint:misspell // SQL column, shared with Python
		Seal: core.SealOf(rowString(row, "scelle_le"), mustInt(row, "scelle_ecriture") != 0)}
	if note == "" {
		return out, nil
	}
	out.Fuzzy = true
	_, _, bestScore, _, err := scoredPersons(ctx, c, strings.TrimSpace(ref))
	if err != nil {
		return PersonWriteRef{}, err
	}
	out.Score = bestScore[out.ID]
	return out, nil
}

func AmbiguousPersonCandidates(ctx context.Context, c *sql.Conn, ref string) (string, error) {
	scores, byID, bestScore, _, err := scoredPersons(ctx, c, strings.TrimSpace(ref))
	if err != nil {
		return "", err
	}
	_, ids := core.DecideResolution(scores, ResolutionScoreThreshold)
	parts := make([]string, 0, len(ids))
	for _, id := range ids {
		row := byID[id]
		parts = append(parts, fmt.Sprintf("#%d %s [%s] (%.2f)", id, personNameOf(row), rowString(row, "slug"), bestScore[id]))
	}
	return strings.Join(parts, "; "), nil
}

type PersonNear struct {
	ID   int64
	Name string
}

func (d *DB) PersonNearByName(ctx context.Context, text string) ([]PersonNear, error) {
	near := []PersonNear{}
	err := d.readConn(ctx, func(c *sql.Conn) error {
		rows, err := rowMap(ctx, c, "SELECT id AS personne_id, nom FROM personne WHERE archive_le IS NULL")
		if err != nil {
			return err
		}
		for _, row := range rows {
			name := personNameOf(row)
			if core.NameProximity(text, name) >= core.DuplicateNameThreshold {
				near = append(near, PersonNear{ID: mustInt(row, "personne_id"), Name: name})
			}
		}
		return nil
	})
	return near, err
}

type PersonAddInput struct {
	Name     string
	Slug     string // "" derives it from the name
	Nature   string // "" keeps the stored default (humain)
	Category *string
	By       string
	Now      string
}

type PersonAddResult struct {
	ID   int64
	Slug string
	Name string
}

func (d *DB) PersonAdd(ctx context.Context, in PersonAddInput) (PersonAddResult, error) {
	var out PersonAddResult
	err := d.tx(ctx, func(c *sql.Conn) error {
		taken, err := oneRow(ctx, c, "SELECT id FROM personne WHERE slug=?", in.Slug)
		if err != nil {
			return err
		}
		if taken != nil {
			return fmt.Errorf("%w: %s", ErrSlugTaken, in.Slug)
		}
		nature := in.Nature
		if nature == "" {
			nature = "humain" //nolint:misspell // stored default nature, shared with Python
		}
		pid, err := d.insertTracedOnConn(ctx, c, "personne", in.By, 0, true,
			Field{Name: "slug", Value: in.Slug}, Field{Name: "nom", Value: in.Name},
			Field{Name: "nature", Value: nature}, Field{Name: "categorie", Value: optionalText(in.Category)})
		if err != nil {
			return err
		}
		if _, err := d.insertTracedOnConn(ctx, c, "personne_alias", in.By, 0, false,
			Field{Name: "personne_id", Value: pid}, Field{Name: "alias", Value: in.Name},
			Field{Name: "alias_normalise", Value: core.NormalizeName(in.Name)},
			Field{Name: "origine", Value: "signature"}); err != nil { //nolint:misspell // stored alias origin, shared with Python
			return err
		}
		if _, _, err := d.versionOnConn(ctx, c, "confiance",
			[]Field{{Name: "personne_id", Value: pid}},
			[]Field{{Name: "niveau", Value: "a_qualifier"}, {Name: "raison", Value: "nouvelle personne"}, //nolint:misspell // stored values shared with Python
				{Name: "source", Value: "suppose"}, {Name: "parole_id", Value: nil}},
			in.Now, in.By, 0); err != nil {
			return err
		}
		out = PersonAddResult{ID: pid, Slug: in.Slug, Name: in.Name}
		return nil
	})
	return out, err
}

type PersonAliasAddInput struct {
	PersonID int64
	Alias    string
	Origin   string
	By       string
	ParoleID int64
}

// An alias the person already carries is not created: Created is false and ID is 0.
type PersonAliasAddResult struct {
	ID      int64
	Created bool
}

func (d *DB) PersonAliasAdd(ctx context.Context, in PersonAliasAddInput) (PersonAliasAddResult, error) {
	var out PersonAliasAddResult
	normalized := core.NormalizeName(in.Alias)
	err := d.txKeeping(ctx, in.ParoleID, func(c *sql.Conn) error {
		existing, err := oneRow(ctx, c,
			"SELECT id FROM personne_alias WHERE personne_id=? AND alias_normalise=?", in.PersonID, normalized)
		if err != nil {
			return err
		}
		if existing != nil {
			return d.markFoundOnConn(ctx, c, elementAlias, mustInt(existing, "id"))
		}
		id, err := d.insertTracedOnConn(ctx, c, "personne_alias", in.By, in.ParoleID, true,
			Field{Name: "personne_id", Value: in.PersonID}, Field{Name: "alias", Value: in.Alias},
			Field{Name: "alias_normalise", Value: normalized}, Field{Name: "origine", Value: in.Origin},
			Field{Name: "parole_id", Value: nullInt64(in.ParoleID)})
		if err != nil {
			return err
		}
		out = PersonAliasAddResult{ID: id, Created: true}
		return nil
	})
	return out, err
}

func (d *DB) PersonAliasesShared(ctx context.Context, normalized string, personID int64) ([]string, error) {
	slugs := []string{}
	err := d.readConn(ctx, func(c *sql.Conn) error {
		rows, err := rowMap(ctx, c,
			"SELECT p.slug FROM personne_alias a JOIN personne p ON p.id=a.personne_id "+
				"WHERE a.alias_normalise=? AND a.personne_id<>?", normalized, personID)
		if err != nil {
			return err
		}
		for _, row := range rows {
			slugs = append(slugs, rowString(row, "slug"))
		}
		return nil
	})
	return slugs, err
}

// The owner decides the nature of a sender themselves (#355): the tool never sorts senders automatically.
// paroleID is 0 when no approval backs the change.
func (d *DB) PersonNatureSet(ctx context.Context, personID int64, nature string, paroleID int64, by string) ([]string, error) {
	// The category and the nature are one element: a key that is not shown it replaces neither.
	err := d.tx(ctx, func(c *sql.Conn) error {
		held, err := oneRow(ctx, c, "SELECT id FROM main.personne WHERE id=? AND (categorie IS NOT NULL OR "+
			"nature<>'humain')", personID)
		if err != nil || held == nil {
			return err
		}
		return d.refuseHiddenOnConn(ctx, c, elementCardTypes, personID)
	})
	if err != nil {
		return nil, err
	}
	changed, err := d.Update(ctx, "personne", personID, by, paroleID, Field{Name: "nature", Value: nature})
	if err != nil {
		return nil, err
	}
	return changed, d.tx(ctx, func(c *sql.Conn) error {
		if len(changed) > 0 { // what the owner placed stays; a key or an account gave the value replaced
			if _, err := c.ExecContext(ctx, "DELETE FROM main.element_origine WHERE table_nom=? AND ligne_id=? AND "+
				"(client_key_id IS NOT NULL OR compte_id IS NOT NULL)", elementCardTypes, personID); err != nil {
				return err
			}
			if err := d.noteCommonOnConn(ctx, c, elementCardTypes, personID); err != nil {
				return err
			}
		}
		return d.markOriginOnConn(ctx, c, elementCardTypes, personID)
	})
}

func (d *DB) PersonTrustSet(ctx context.Context, personID int64, level string, reason *string,
	paroleID int64, by, now string) (int64, bool, error) {
	source := "suppose" //nolint:misspell // stored source value, shared with Python
	if paroleID != 0 {
		source = "dit_titulaire" //nolint:misspell // stored source value, shared with Python
	}
	return d.Version(ctx, "confiance",
		[]Field{{Name: "personne_id", Value: personID}},
		[]Field{{Name: "niveau", Value: level}, {Name: "raison", Value: optionalText(reason)},
			{Name: "source", Value: source}, {Name: "parole_id", Value: nullInt64(paroleID)}},
		now, by, paroleID)
}

func (d *DB) PersonFactSet(ctx context.Context, personID int64, attribute, value, source string,
	proof *string, paroleID int64, by, now string) (int64, bool, error) {
	return d.Version(ctx, "fait_personne",
		[]Field{{Name: "personne_id", Value: personID}, {Name: "attribut", Value: attribute}},
		[]Field{{Name: "valeur", Value: value}, {Name: "source", Value: source},
			{Name: "preuve", Value: optionalText(proof)}, {Name: "parole_id", Value: nullInt64(paroleID)}},
		now, by, paroleID)
}

func (d *DB) TopicFindExact(ctx context.Context, ref string) (TopicRef, error) {
	var out TopicRef
	trimmed := strings.TrimSpace(ref)
	err := d.readConn(ctx, func(c *sql.Conn) error {
		var row map[string]any
		var err error
		if isDigits(trimmed) {
			number, _ := strconv.ParseInt(trimmed, 10, 64)
			row, err = oneRow(ctx, c, "SELECT * FROM sujet WHERE id=?"+d.namedTopic(), number)
		} else {
			row, err = oneRow(ctx, c, "SELECT * FROM sujet WHERE slug=?"+d.namedTopic(), trimmed)
		}
		if err != nil {
			return err
		}
		if row == nil {
			return fmt.Errorf("%w: %s", ErrTopicNotFound, trimmed)
		}
		out = TopicRef{ID: mustInt(row, "id"), Slug: rowString(row, "slug")}
		return nil
	})
	return out, err
}

type TopicRef struct {
	ID   int64
	Slug string
}

type PersonTopicLinkInput struct {
	PersonID int64
	TopicID  int64
	Role     *string
	Source   string
	Remove   bool
	By       string
	ParoleID int64
	Now      string
}

type PersonTopicLinkResult struct {
	HadLink bool
	Removed bool
	ID      int64
	Created bool
}

func (d *DB) PersonTopicLink(ctx context.Context, in PersonTopicLinkInput) (PersonTopicLinkResult, error) {
	var out PersonTopicLinkResult
	err := d.txKeeping(ctx, in.ParoleID, func(c *sql.Conn) error {
		current, err := oneRow(ctx, c,
			"SELECT * FROM personne_sujet WHERE personne_id=? AND sujet_id=? AND valide_au IS NULL "+
				"ORDER BY id DESC LIMIT 1", in.PersonID, in.TopicID)
		if err != nil {
			return err
		}
		if in.Remove {
			if current == nil {
				return nil
			}
			out.HadLink, out.Removed = true, true
			id := mustInt(current, "id")
			if err := d.CloseVersionOnConn(ctx, c, "personne_sujet", id, in.Now); err != nil {
				return err
			}
			return d.historizeOnConn(ctx, c, "personne_sujet", id, "retire",
				"en cours", "retiré", in.By, in.ParoleID) //nolint:misspell // stored journal values, shared with Python
		}
		out.HadLink = current != nil
		id, created, err := d.versionOnConn(ctx, c, "personne_sujet",
			[]Field{{Name: "personne_id", Value: in.PersonID}, {Name: "sujet_id", Value: in.TopicID}},
			[]Field{{Name: "role", Value: optionalText(in.Role)}, {Name: "source", Value: in.Source}},
			in.Now, in.By, in.ParoleID)
		if err != nil {
			return err
		}
		out.ID, out.Created = id, created
		return nil
	})
	return out, err
}
