// The write operations over the identifiers of people (ported from `assistant/services_identites.py`):
// the phone attachment, the confirmation and the unlinking of the attachments collection made by
// name alone. Every write runs in one BEGIN IMMEDIATE transaction and feeds the history journal the
// way the depot does; the by-name set is the one the read already computes.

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

// PhoneTakenError refuses a phone number already linked to another person (`deja_existant`): the
// identity holding it, and the person who holds it.
type PhoneTakenError struct {
	IdentityID int64
	PersonID   int64
	System     string
}

func (e *PhoneTakenError) Error() string {
	return fmt.Sprintf("phone number is already linked to person #%d", e.PersonID)
}

// IdentityNotByNameError refuses a reference that is not a current identifier linked by name alone
// (`introuvable`): the reference as given, for the message.
type IdentityNotByNameError struct {
	Ref string
}

func (e *IdentityNotByNameError) Error() string {
	return fmt.Sprintf("%q is not a current identifier linked by name alone", e.Ref)
}

// IdentityAddInput is one phone attachment to write (`identite_ajouter`).
type IdentityAddInput struct {
	PersonID int64
	Number   string // the normalized E.164 number
	By       string
	Now      string
}

// IdentityAddResult is the identity a phone attachment answers: its id, its person, its system, and
// whether it was just created (Existed when the same person already held it).
type IdentityAddResult struct {
	ID       int64
	PersonID int64
	System   string
	Created  bool
	Existed  bool
}

// IdentityAdd attaches a phone number to a person (`identite_ajouter`): idempotent on the same
// person, refused (`PhoneTakenError`) when another person already carries the number.
func (d *DB) IdentityAdd(ctx context.Context, in IdentityAddInput) (IdentityAddResult, error) {
	var out IdentityAddResult
	err := d.tx(ctx, func(c *sql.Conn) error {
		existing, err := oneRow(ctx, c,
			"SELECT id, personne_id, systeme FROM identite WHERE type='telephone' AND valeur=? "+
				"AND valide_au IS NULL ORDER BY id DESC LIMIT 1", in.Number)
		if err != nil {
			return err
		}
		if existing != nil {
			holder := mustInt(existing, "personne_id")
			system := rowString(existing, "systeme")
			if holder != in.PersonID {
				return &PhoneTakenError{IdentityID: mustInt(existing, "id"), PersonID: holder, System: system}
			}
			out = IdentityAddResult{ID: mustInt(existing, "id"), PersonID: holder, System: system, Existed: true}
			return d.markFoundOnConn(ctx, c, elementIdentity, out.ID)
		}
		if err := d.requireFreePhoneOnConn(ctx, c, in.Number); err != nil {
			return err
		}
		id, created, err := d.versionOnConn(ctx, c, "identite",
			[]Field{{Name: "personne_id", Value: in.PersonID}, {Name: "systeme", Value: "visum"},
				{Name: "type", Value: "telephone"}, {Name: "valeur", Value: in.Number}},
			nil, in.Now, in.By, 0)
		if err != nil {
			return err
		}
		out = IdentityAddResult{ID: id, PersonID: in.PersonID, System: "visum", Created: created}
		return nil
	})
	return out, err
}

// PersonName reads the name of one person, "" when there is none.
func (d *DB) PersonName(ctx context.Context, personID int64) (string, error) {
	var name string
	err := d.readConn(ctx, func(c *sql.Conn) error {
		row, err := oneRow(ctx, c, "SELECT nom FROM personne WHERE id=?", personID)
		if err != nil {
			return err
		}
		if row != nil {
			name = rowString(row, "nom")
		}
		return nil
	})
	return name, err
}

// IdentityChoice is one current identifier linked by name alone, as the decisions read it.
type IdentityChoice struct {
	ID       int64
	PersonID int64
	Type     string
	Value    string
	Sealed   bool // its person is sealed
}

// IdentityChoices picks the current identities the references name
// (`services_identites._choisies`): every reference must be a current identifier linked by name
// alone; the first one that is not is an IdentityNotByNameError, before anything is written.
func (d *DB) IdentityChoices(ctx context.Context, refs []string) ([]IdentityChoice, error) {
	choices := []IdentityChoice{}
	err := d.readConn(ctx, func(c *sql.Conn) error {
		linked, _, err := byNameIdentities(ctx, c)
		if err != nil {
			return err
		}
		for _, ref := range refs {
			text := strings.TrimLeft(strings.TrimSpace(ref), "#")
			var row map[string]any
			if isDigits(text) {
				id, convErr := strconv.ParseInt(text, 10, 64)
				if convErr != nil {
					return &IdentityNotByNameError{Ref: ref}
				}
				row, err = oneRow(ctx, c, "SELECT * FROM identite WHERE id=? AND valide_au IS NULL", id)
				if err != nil {
					return err
				}
			}
			if row == nil {
				return &IdentityNotByNameError{Ref: ref}
			}
			id := mustInt(row, "id")
			if !linked[id] {
				return &IdentityNotByNameError{Ref: ref}
			}
			sealedAt, err := sealedAtOnConn(ctx, c, mustInt(row, "personne_id"))
			if err != nil {
				return err
			}
			choices = append(choices, IdentityChoice{
				ID: id, PersonID: mustInt(row, "personne_id"), Sealed: core.IsPersonSealed(sealedAt),
				Type: rowString(row, "type"), Value: rowString(row, "valeur"),
			})
		}
		return nil
	})
	return choices, err
}

// IdentityConfirm records the owner-side confirmation of identifiers linked by name alone
// (`identite_confirmer`): one decision line each, nothing else.
func (d *DB) IdentityConfirm(ctx context.Context, choices []IdentityChoice, by string) error {
	return d.tx(ctx, func(c *sql.Conn) error {
		for _, choice := range choices {
			if err := d.historizeOnConn(ctx, c, "identite", choice.ID, core.IdentityDecisionField,
				nil, core.IdentityConfirmed, by, 0); err != nil {
				return err
			}
		}
		return nil
	})
}

// IdentityUnlink closes the identifiers linked by name alone (`identite_retirer`): each is closed,
// its closure and its removal are journaled, and the chat member carrying it is detached from its
// person, so collection attaches it again to its own person. An identifier belongs to the person, not to a space: the
// members are detached in every conversation, out of a key's reach too.
func (d *DB) IdentityUnlink(ctx context.Context, choices []IdentityChoice, by, now string) error {
	return d.tx(ctx, func(c *sql.Conn) error {
		for _, choice := range choices {
			if err := d.CloseVersionOnConn(ctx, c, "identite", choice.ID, now); err != nil {
				return err
			}
			if err := d.historizeOnConn(ctx, c, "identite", choice.ID, "valide_au", nil, now, by, 0); err != nil {
				return err
			}
			if err := d.historizeOnConn(ctx, c, "identite", choice.ID, core.IdentityDecisionField,
				nil, core.IdentityRemoved, by, 0); err != nil {
				return err
			}
			column := "lower(mail)" //nolint:misspell // stored column, shared with Python
			if choice.Type != "mail" {
				column = "lower(ref_compte)" //nolint:misspell // stored column, shared with Python
			}
			if _, err := c.ExecContext(ctx,
				fmt.Sprintf("UPDATE %s SET personne_id=NULL WHERE personne_id=? AND %s=lower(?)",
					d.writeTarget("canal_membre"), column),
				choice.PersonID, choice.Value); err != nil {
				return fmt.Errorf("detach the chat members of identity #%d: %w", choice.ID, err)
			}
		}
		return nil
	})
}

// IdentitiesWaiting answers how many identifiers linked by name alone still await a decision
// (`services_identites.a_confirmer`), after a write.
func (d *DB) IdentitiesWaiting(ctx context.Context) (int, error) {
	waiting := 0
	err := d.readConn(ctx, func(c *sql.Conn) error {
		linked, confirmed, err := byNameIdentities(ctx, c)
		if err != nil {
			return err
		}
		for id := range linked {
			if !confirmed[id] {
				waiting++
			}
		}
		return nil
	})
	return waiting, err
}
