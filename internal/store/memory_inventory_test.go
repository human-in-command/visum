// Unit tests of `person inventory`: volumes both ways, the owner read by the sender column
// only, mandates and follow rules, the presentation reasons, the summary mode, filters and
// limits, the unattached one-to-one count, and the read-only guarantee.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"errors"
	"testing"
)

// seedInventory builds the owner (1), two contacts (2 with exchanges, 3 without), a mail
// channel, a one-to-one chat, and one message each way plus an agent message that must
// never count.
func seedInventory(t *testing.T, db *DB) {
	t.Helper()
	insertRow(t, db, "personne",
		Field{Name: "id", Value: int64(1)}, Field{Name: "slug", Value: "acc-owner"},
		Field{Name: "nom", Value: "Owner Example"}, Field{Name: "nature", Value: "humain"},
		Field{Name: "est_titulaire", Value: int64(1)})
	seedPerson(t, db, 2, "acc-2", "Alex Example")
	seedPerson(t, db, 3, "acc-3", "Blair Sample")
	insertRow(t, db, "canal",
		Field{Name: "id", Value: int64(10)}, Field{Name: "systeme", Value: "demo"},
		Field{Name: "type", Value: "conversation_mail"}, Field{Name: "ref_externe", Value: "mail:10"},
		Field{Name: "titre", Value: "Mail Ten"})
	insertRow(t, db, "canal",
		Field{Name: "id", Value: int64(11)}, Field{Name: "systeme", Value: "demo"},
		Field{Name: "type", Value: "chat_1a1"}, Field{Name: "ref_externe", Value: "chat:11"},
		Field{Name: "titre", Value: "Chat Eleven"})
	insertRow(t, db, "message",
		Field{Name: "id", Value: int64(20)}, Field{Name: "canal_id", Value: int64(10)},
		Field{Name: "auteur_personne_id", Value: int64(2)}, Field{Name: "emetteur", Value: "autrui"},
		Field{Name: "recu_le", Value: "2026-10-01T09:00:00Z"}, Field{Name: "statut", Value: "a_lire"})
	insertRow(t, db, "message",
		Field{Name: "id", Value: int64(21)}, Field{Name: "canal_id", Value: int64(10)},
		Field{Name: "auteur_personne_id", Value: int64(1)}, Field{Name: "emetteur", Value: "titulaire"},
		Field{Name: "recu_le", Value: "2026-10-02T09:00:00Z"}, Field{Name: "statut", Value: "envoye"})
	insertRow(t, db, "message_destinataire",
		Field{Name: "message_id", Value: int64(21)}, Field{Name: "personne_id", Value: int64(2)},
		Field{Name: "role", Value: "to"})
	insertRow(t, db, "message",
		Field{Name: "id", Value: int64(22)}, Field{Name: "canal_id", Value: int64(11)},
		Field{Name: "auteur_personne_id", Value: int64(2)}, Field{Name: "emetteur", Value: "autrui"},
		Field{Name: "recu_le", Value: "2026-10-03T09:00:00Z"}, Field{Name: "statut", Value: "a_lire"})
	insertRow(t, db, "message",
		Field{Name: "id", Value: int64(23)}, Field{Name: "canal_id", Value: int64(11)},
		Field{Name: "auteur_personne_id", Value: int64(1)}, Field{Name: "emetteur", Value: "titulaire"},
		Field{Name: "recu_le", Value: "2026-10-04T09:00:00Z"}, Field{Name: "statut", Value: "envoye"})
	insertRow(t, db, "canal_membre",
		Field{Name: "canal_id", Value: int64(11)}, Field{Name: "personne_id", Value: int64(2)})
	// an agent message in the mail channel: never counted either way
	insertRow(t, db, "message",
		Field{Name: "id", Value: int64(24)}, Field{Name: "canal_id", Value: int64(10)},
		Field{Name: "auteur_personne_id", Value: int64(2)}, Field{Name: "emetteur", Value: "assistant"},
		Field{Name: "recu_le", Value: "2026-10-05T09:00:00Z"}, Field{Name: "statut", Value: "envoye"})
	insertRow(t, db, "confiance",
		Field{Name: "personne_id", Value: int64(2)}, Field{Name: "niveau", Value: "haute"},
		Field{Name: "source", Value: "suppose"}, Field{Name: "valide_du", Value: "2026-01-01T08:00:00Z"})
	insertRow(t, db, "fait_personne",
		Field{Name: "personne_id", Value: int64(2)}, Field{Name: "attribut", Value: "fonction"},
		Field{Name: "valeur", Value: "Analyst"}, Field{Name: "source", Value: "observe"},
		Field{Name: "valide_du", Value: "2026-01-01T08:00:00Z"})
	insertRow(t, db, "regle_mode",
		Field{Name: "personne_id", Value: int64(2)}, Field{Name: "envoi", Value: "auto"},
		Field{Name: "marque", Value: "marquee"})
	insertRow(t, db, "follow_rule",
		Field{Name: "axe", Value: "sender"}, Field{Name: "personne_id", Value: int64(2)},
		Field{Name: "niveau", Value: "urgent"}, Field{Name: "valide_du", Value: "2026-01-01T08:00:00Z"})
	// an owner message in a one-to-one chat where nobody else ever wrote: unattached
	insertRow(t, db, "canal",
		Field{Name: "id", Value: int64(12)}, Field{Name: "systeme", Value: "demo"},
		Field{Name: "type", Value: "chat_1a1"}, Field{Name: "ref_externe", Value: "chat:12"},
		Field{Name: "titre", Value: "Chat Twelve"})
	insertRow(t, db, "message",
		Field{Name: "id", Value: int64(25)}, Field{Name: "canal_id", Value: int64(12)},
		Field{Name: "auteur_personne_id", Value: int64(1)}, Field{Name: "emetteur", Value: "titulaire"},
		Field{Name: "recu_le", Value: "2026-10-06T09:00:00Z"}, Field{Name: "statut", Value: "envoye"})
}

func TestPersonInventoryVolumesAndGuarantee(t *testing.T) {
	db := openTestDB(t)
	seedInventory(t, db)
	loc := parisLoc(t)
	before := historiqueRows(t, db)

	result, err := db.PersonInventory(context.Background(), InventoryOptions{Location: loc})
	if err != nil {
		t.Fatalf("inventory: %v", err)
	}
	if result.Total != 1 || len(result.Lines) != 1 {
		t.Fatalf("one contact at the default floor: %+v", result)
	}
	line := result.Lines[0]
	if line.ID != 2 {
		t.Fatalf("the contact: %+v", line)
	}
	if line.Received.Mail != 1 || line.Received.Chat1a1 != 1 || line.Received.Group != 0 || line.Received.Total != 2 {
		t.Fatalf("received: %+v", line.Received)
	}
	if line.Sent.Mail != 1 || line.Sent.Chat1a1 != 1 || line.Sent.Total != 2 {
		t.Fatalf("sent: %+v", line.Sent)
	}
	if line.SentGroups != 0 || !line.Card || line.Trust == nil || *line.Trust != "haute" {
		t.Fatalf("card: %+v", line)
	}
	if len(line.Mandate) != 1 || line.Mandate[0].Send != "auto" {
		t.Fatalf("mandate rows: %+v", line.Mandate)
	}
	if len(line.FollowUp) != 1 || line.FollowUp[0].Level != "urgent" {
		t.Fatalf("follow rules: %+v", line.FollowUp)
	}
	contains := func(list []string, want string) bool {
		for _, v := range list {
			if v == want {
				return true
			}
		}
		return false
	}
	if contains(line.Statuses, "sans_fiche") || contains(line.Statuses, "sans_mandat") || contains(line.Statuses, "a_qualifier") {
		t.Fatalf("a known contact with a mandate carries none of those: %v", line.Statuses)
	}
	if contains(line.Statuses, "jamais_presente") == false {
		t.Fatalf("never presented to the owner: %v", line.Statuses)
	}
	if line.Channels["mail"] != 1 || line.Channels["chat_1a1"] != 1 {
		t.Fatalf("channels: %v", line.Channels)
	}
	if len(line.ChannelTitles) != 2 {
		t.Fatalf("titles: %v", line.ChannelTitles)
	}
	// the unattached one-to-one chat is counted apart
	if result.Unattached.Channels != 1 || result.Unattached.OwnerMessages != 1 || len(result.Unattached.Detail) != 1 {
		t.Fatalf("unattached: %+v", result.Unattached)
	}
	if result.Unattached.Detail[0].Reason != "aucun_auteur_autrui" {
		t.Fatalf("reason: %+v", result.Unattached.Detail[0])
	}
	if got := historiqueRows(t, db); got != before {
		t.Fatal("an inventory writes nothing")
	}
}

func TestPersonInventoryFiltersLimitsSummary(t *testing.T) {
	db := openTestDB(t)
	seedInventory(t, db)
	zero := 0
	// floor 0: every known human, the silent contact included
	result, err := db.PersonInventory(context.Background(), InventoryOptions{MinMessages: &zero})
	if err != nil || result.Total != 2 {
		t.Fatalf("floor zero: %+v err=%v", result, err)
	}
	// summary mode counts without listing
	summary, err := db.PersonInventory(context.Background(), InventoryOptions{MinMessages: &zero, SummaryOnly: true})
	if err != nil || summary.Summary == nil || summary.Summary.Contacts != 2 || len(summary.Lines) != 0 {
		t.Fatalf("summary: %+v err=%v", summary, err)
	}
	if summary.Summary.NoMandate != 1 { // the silent contact has no mandate row
		t.Fatalf("no-mandate count: %+v", summary.Summary)
	}
	// status filter and validation refusals
	filtered, err := db.PersonInventory(context.Background(), InventoryOptions{MinMessages: &zero, Status: "sans_mandat"})
	if err != nil || filtered.Total != 1 || filtered.Lines[0].ID != 3 {
		t.Fatalf("status filter: %+v err=%v", filtered, err)
	}
	if _, err := db.PersonInventory(context.Background(), InventoryOptions{Sort: "size"}); !errors.Is(err, ErrInvalidInventorySort) {
		t.Fatalf("an unknown sort: %v", err)
	}
	if _, err := db.PersonInventory(context.Background(), InventoryOptions{Status: "done"}); !errors.Is(err, ErrInvalidInventoryStatus) {
		t.Fatalf("an unknown status: %v", err)
	}
	// limit cuts the listing
	one := 1
	cut, err := db.PersonInventory(context.Background(), InventoryOptions{MinMessages: &zero, Limit: &one})
	if err != nil || len(cut.Lines) != 1 || cut.Total != 2 {
		t.Fatalf("limit: %+v err=%v", cut, err)
	}
	// by name order
	byName, err := db.PersonInventory(context.Background(), InventoryOptions{MinMessages: &zero, Sort: "nom"})
	if err != nil || byName.Lines[0].ID != 2 || byName.Lines[1].ID != 3 {
		t.Fatalf("by name: %+v err=%v", byName.Lines, err)
	}
}
