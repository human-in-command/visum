//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"errors"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

const reservedAt = "2026-02-01T08:00:00Z"

func isStateConflict(err error) bool {
	var failure *core.AppError
	return errors.As(err, &failure) && failure.Code == "etat_conflit" && failure.Exit() == core.ExitConflict
}

func seedProposalState(t *testing.T, db *DB, id int64, state, answer string) {
	t.Helper()
	insertRow(t, db, "proposition", Field{Name: "id", Value: id}, Field{Name: "message_id", Value: int64(2)},
		Field{Name: "canal_id", Value: int64(1)}, Field{Name: "destinataires", Value: "Example One"},
		Field{Name: "texte", Value: "a reply text"}, Field{Name: "action", Value: "propose"},
		Field{Name: "etat", Value: state})
	if answer != "" {
		insertRow(t, db, "reponse_titulaire", Field{Name: "proposition_id", Value: id},
			Field{Name: "reponse", Value: answer})
	}
}

func TestReservationReadsTheProposalStateAgain(t *testing.T) {
	for name, c := range map[string]struct {
		state, answer string
		sendable      bool
	}{
		"validated":    {"decidee", "valide_tel_quel", true},
		"corrected":    {"decidee", "corrige", true},
		"refused":      {"decidee", "refuse", false},
		"no follow-up": {"decidee", "sans_suite", false},
		"dropped":      {"abandonnee", "", false},
		"sent":         {"envoyee", "valide_tel_quel", false},
		"still open":   {"ouverte", "", false},
	} {
		t.Run(name, func(t *testing.T) {
			db := openTestDB(t)
			seedDeliveriesBase(t, db)
			seedProposalState(t, db, 10, c.state, c.answer)
			ctx, id, tr := context.Background(), int64(10), ruleTranslator(nil)
			before := scalar(t, db, "SELECT COUNT(*) FROM envoi")

			_, err := db.ReserveMailSend(ctx, MailSendReservation{Operation: core.MailReply, ProposalID: &id,
				ChannelID: 2, Mark: core.MarkMarquee, Text: "a reply text", Key: "key-10", PreflightID: 999,
				Now: reservedAt, Translator: tr})
			if err == nil || isStateConflict(err) == c.sendable {
				t.Fatalf("mail reservation: %v", err)
			}
			if n := scalar(t, db, "SELECT COUNT(*) FROM envoi"); n != before {
				t.Fatalf("a refused mail keeps no reservation: %d, want %d", n, before)
			}

			_, err = db.ReserveSend(ctx, SendReservation{ProposalID: &id, ChannelID: 1, Text: "a reply text",
				MarkedText: "a reply text", Mode: core.SendMode{Mark: core.MarkMarquee}, Now: reservedAt, Translator: tr})
			if c.sendable {
				if err != nil {
					t.Fatalf("a sendable proposal is reserved: %v", err)
				}
				return
			}
			if !isStateConflict(err) {
				t.Fatalf("message reservation: %v", err)
			}
			if n := scalar(t, db, "SELECT COUNT(*) FROM envoi"); n != before {
				t.Fatalf("a refused message keeps no reservation: %d, want %d", n, before)
			}
		})
	}
}

func TestCompletionRefusesAReservationThatIsGone(t *testing.T) {
	db := openTestDB(t)
	seedDeliveriesBase(t, db)
	seedProposalState(t, db, 10, "decidee", "valide_tel_quel")
	ctx, id, tr := context.Background(), int64(10), ruleTranslator(nil)
	before := historiqueRows(t, db)
	for name, complete := range map[string]func() error{
		"message": func() error {
			_, err := db.CompleteSend(ctx, SendCompletion{SendID: 999, ProposalID: id, ChannelID: 1, Status: 201,
				By: "assistant", Now: reservedAt, Translator: tr})
			return err
		},
		"mail": func() error {
			_, err := db.CompleteMailSend(ctx, MailCompletion{SendID: 999, Operation: core.MailReply, ProposalID: &id,
				ChannelID: 2, By: "assistant", Now: reservedAt, Translator: tr})
			return err
		},
		"reaction": func() error {
			_, err := db.CompleteReaction(ctx, ReactionCompletion{SendID: 999, Reaction: "like", By: "assistant",
				Now: reservedAt, Translator: tr})
			return err
		},
		"calendar": func() error {
			_, err := db.CompleteAgendaSend(ctx, AgendaCompletion{SendID: 999, Operation: core.CalendarCreate,
				CreatedRef: "event-ref", By: "assistant", Now: reservedAt, Translator: tr})
			return err
		},
		"move": func() error { return db.MoveSendChannel(ctx, 999, id, 2) },
	} {
		if err := complete(); !errors.Is(err, ErrSendReservationGone) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if n := scalar(t, db, "SELECT COUNT(*) FROM proposition WHERE id=10 AND etat='decidee' AND canal_id=1"); n != 1 {
		t.Fatal("a refused completion leaves the proposal as it was")
	}
	if got := historiqueRows(t, db); got != before {
		t.Fatal("a refused completion writes nothing")
	}
}

func TestResolveDeliveryLeavesASendInFlight(t *testing.T) {
	db := openTestDB(t)
	seedDeliveriesBase(t, db)
	seedGovSend(t, db, 20, 1, "valide", "message", reservedAt)
	seedGovSend(t, db, 21, 1, "valide", "message", reservedAt)
	ctx := context.Background()
	resolve := func(id int64, outcome, now string) error {
		_, err := db.ResolveDelivery(ctx, DeliveryResolution{ID: id, Outcome: outcome, By: "assistant", Now: now,
			ConfirmedReason: "confirmed", DeletedReason: "deleted", Translator: ruleTranslator(nil)})
		return err
	}
	for _, outcome := range []string{core.DeliverySent, core.DeliveryNotSent} {
		if err := resolve(20, outcome, "2026-02-01T08:01:59Z"); !errors.Is(err, ErrDeliveryInFlight) {
			t.Fatalf("%s within the window: %v", outcome, err)
		}
	}
	if n := scalar(t, db, "SELECT COUNT(*) FROM envoi WHERE id=20 AND ref_message IS NULL AND http IS NULL"); n != 1 {
		t.Fatal("a reservation in flight is left as it was")
	}
	if err := resolve(20, core.DeliveryNotSent, "2026-02-01T08:02:00Z"); err != nil {
		t.Fatalf("not sent after the window: %v", err)
	}
	if err := resolve(21, core.DeliverySent, "2026-02-01T08:02:00Z"); err != nil {
		t.Fatalf("sent after the window: %v", err)
	}
	if n := scalar(t, db, "SELECT COUNT(*) FROM envoi WHERE id=20 OR (id=21 AND http IS NULL)"); n != 0 {
		t.Fatalf("both are settled: %d left", n)
	}
}
