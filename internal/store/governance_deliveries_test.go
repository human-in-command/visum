// Unit tests of the delivery and pre-flight reads (ported from the `services_envoi`,
// `services_envoi_reprise` and `services_preflight` read cases): register lines, summary
// and candidates, proposals with their draft note, unreported and uncertain sends, and
// the pre-flight listing and card. Every read checks that `historique` did not move.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func seedGovMessage(t *testing.T, db *DB, id, canalID int64, recu, statut, emetteur string) {
	t.Helper()
	insertRow(t, db, "message",
		Field{Name: "id", Value: id}, Field{Name: "canal_id", Value: canalID},
		Field{Name: "auteur_personne_id", Value: int64(2)}, Field{Name: "auteur_nom", Value: "Example One"},
		Field{Name: "recu_le", Value: recu}, Field{Name: "statut", Value: statut},
		Field{Name: "sujet_id", Value: int64(1)}, Field{Name: "emetteur", Value: emetteur},
		Field{Name: "objet", Value: "Intro"})
}

func seedGovSend(t *testing.T, db *DB, id int64, canalID int64, mode, sendType, le string, fields ...Field) {
	t.Helper()
	base := []Field{
		Field{Name: "id", Value: id}, Field{Name: "canal_id", Value: canalID},
		Field{Name: "mode", Value: mode}, Field{Name: "type", Value: sendType}, Field{Name: "le", Value: le},
	}
	insertRow(t, db, "envoi", append(base, fields...)...)
}

func seedDeliveriesBase(t *testing.T, db *DB) {
	t.Helper()
	seedGovernanceBase(t, db)
	seedGovChannel(t, db, 3, "notes", "notes-ref-1", "Owner notes")
	seedGovChannel(t, db, 4, "chat_groupe", "a-very-long-external-reference-for-uncertain-sends", "Long ref")
	seedGovMessage(t, db, 1, 1, "2026-01-20T08:00:00Z", "a_repondre", "autrui")
	proposal := func(id int64, created, action, state, judgment string, extra ...Field) {
		t.Helper()
		fields := []Field{
			Field{Name: "id", Value: id}, Field{Name: "cree_le", Value: created},
			Field{Name: "message_id", Value: int64(1)}, Field{Name: "canal_id", Value: int64(1)},
			Field{Name: "destinataires", Value: "Example One"}, Field{Name: "texte", Value: "a reply text"},
			Field{Name: "jugement_auto", Value: judgment}, Field{Name: "action", Value: action},
			Field{Name: "etat", Value: state},
		}
		insertRow(t, db, "proposition", append(fields, extra...)...)
	}
	proposal(1, "2026-01-20T09:00:00Z", "propose", "decidee", "oui",
		Field{Name: "jugement_raison", Value: "could answer alone"},
		Field{Name: "tone_check", Value: "{\"mark\":true}"})
	proposal(2, "2026-01-21T09:00:00Z", "envoye", "envoyee", "oui")
	proposal(3, "2026-01-10T09:00:00Z", "rien", "ouverte", "non")
	proposal(4, "2026-01-18T09:00:00Z", "propose", "ouverte", "non")
	answer := func(id, prop int64, reponse, verdict string) {
		t.Helper()
		insertRow(t, db, "reponse_titulaire",
			Field{Name: "id", Value: id}, Field{Name: "proposition_id", Value: prop},
			Field{Name: "reponse", Value: reponse}, Field{Name: "verdict", Value: verdict})
	}
	answer(1, 1, "valide_tel_quel", "juste")
	answer(2, 2, "corrige", "a_tort_audacieux")
	// The owner answered in the channel after draft 4 was written.
	seedGovMessage(t, db, 2, 1, "2026-01-19T08:00:00Z", "nouveau", "titulaire")
	seedGovSend(t, db, 1, 1, "valide", "message", "2026-01-20T10:00:00Z",
		Field{Name: "proposition_id", Value: int64(1)}, Field{Name: "message_id", Value: int64(1)},
		Field{Name: "ref_message", Value: "ext-1"}, Field{Name: "http", Value: int64(200)},
		Field{Name: "marque", Value: "marquee"})
	seedGovSend(t, db, 2, 1, "auto", "message", "2026-01-28T08:00:00Z",
		Field{Name: "mandat_id", Value: int64(1)}, Field{Name: "proposition_id", Value: int64(2)},
		Field{Name: "message_id", Value: int64(1)}, Field{Name: "ref_message", Value: "ext-2"},
		Field{Name: "http", Value: int64(201)})
	seedGovSend(t, db, 3, 1, "auto", "message", "2026-01-10T08:00:00Z",
		Field{Name: "ref_message", Value: "ext-3"}, Field{Name: "http", Value: int64(200)})
	seedGovSend(t, db, 4, 1, "auto", "message", "2026-01-28T09:00:00Z",
		Field{Name: "ref_message", Value: "ext-4"}, Field{Name: "http", Value: int64(200)})
	insertRow(t, db, "lien",
		Field{Name: "objet_table", Value: "envoi"}, Field{Name: "objet_id", Value: int64(4)},
		Field{Name: "systeme", Value: "bridge"}, Field{Name: "type", Value: "compte_rendu"},
		Field{Name: "valeur", Value: "quotidien"})
	seedGovSend(t, db, 5, 3, "auto", "message", "2026-01-28T10:00:00Z",
		Field{Name: "ref_message", Value: "ext-5"}, Field{Name: "http", Value: int64(200)})
	seedGovSend(t, db, 6, 1, "auto", "message", "2026-01-28T11:00:00Z",
		Field{Name: "simule", Value: int64(1)}, Field{Name: "ref_message", Value: "ext-6"},
		Field{Name: "http", Value: int64(200)})
	seedGovSend(t, db, 7, 4, "valide", "message", "2026-01-29T08:00:00Z")
	seedGovSend(t, db, 8, 1, "auto", "reaction", "2026-01-28T12:00:00Z",
		Field{Name: "ref_message", Value: "ext-8"}, Field{Name: "http", Value: int64(200)})
}

func TestRegisterShowAndSummary(t *testing.T) {
	db := openTestDB(t)
	seedDeliveriesBase(t, db)
	ctx := context.Background()
	before := historiqueRows(t, db)

	all, err := db.RegisterShow(ctx, RegisterShowOptions{})
	if err != nil || len(all.Lines) != 4 || all.Lines[0].ProposalID != 4 {
		t.Fatalf("newest proposal first: %+v err=%v", all.Lines, err)
	}
	right, err := db.RegisterShow(ctx, RegisterShowOptions{AutoJudgment: "oui", Verdict: "juste"})
	if err != nil || len(right.Lines) != 1 || right.Lines[0].ProposalID != 1 {
		t.Fatalf("the right-and-bold filter: %+v err=%v", right.Lines, err)
	}
	if right.Lines[0].Person == nil || *right.Lines[0].Person != "Example One" {
		t.Fatalf("the joined person name: %+v", right.Lines[0])
	}
	if _, err := db.RegisterShow(ctx, RegisterShowOptions{Verdict: "maybe"}); !errors.Is(err, ErrInvalidRegisterFilter) {
		t.Fatalf("an unknown verdict is refused: %v", err)
	}
	if _, err := db.RegisterShow(ctx, RegisterShowOptions{AutoJudgment: "maybe"}); !errors.Is(err, ErrInvalidJudgment) {
		t.Fatalf("an unknown judgment is refused: %v", err)
	}

	summary, err := db.RegisterSummary(ctx, RegisterSummaryOptions{Now: govNow})
	if err != nil || len(summary.Lines) != 1 {
		t.Fatalf("one person-by-topic line: %+v err=%v", summary, err)
	}
	line := summary.Lines[0]
	if line.Total != 4 || line.NoAction != 1 || line.Proposed != 2 || line.Sent != 1 || line.Decided != 2 ||
		line.Right != 1 || line.WrongTooBold != 1 || line.Accuracy == nil || *line.Accuracy != 0.5 {
		t.Fatalf("the summary figures: %+v", line)
	}
	if summary.AutomaticSends != 5 {
		t.Fatalf("every automatic non-simulated send counts here: %d", summary.AutomaticSends)
	}
	week, err := db.RegisterSummary(ctx, RegisterSummaryOptions{Week: true, Now: govNow})
	if err != nil || len(week.Lines) != 0 || week.Since == nil || *week.Since != "2026-01-25T08:00:00Z" {
		t.Fatalf("the week window cuts the January lines: %+v err=%v", week, err)
	}
	if got := historiqueRows(t, db); got != before {
		t.Fatal("register reads write nothing")
	}
}

func TestCandidatesAndSuggestions(t *testing.T) {
	db := openTestDB(t)
	seedDeliveriesBase(t, db)
	ctx := context.Background()
	before := historiqueRows(t, db)
	cands, err := db.Candidates(ctx)
	if err != nil || len(cands.Candidates) != 1 {
		t.Fatalf("one candidate group: %+v err=%v", cands, err)
	}
	cand := cands.Candidates[0]
	if cand.Proposals != 2 || cand.ValidatedAsIs != 1 || cand.Corrected != 1 || cand.Right != 1 || cand.Wrong != 1 {
		t.Fatalf("the candidate figures: %+v", cand)
	}
	sugg, err := db.MandateSuggestions(ctx, MandateSuggestionsOptions{Now: govNow})
	if err != nil || len(sugg.Candidates) != 1 || sugg.Candidates[0].CurrentMode == nil {
		t.Fatalf("suggestions carry the current mode: %+v err=%v", sugg, err)
	}
	mode := sugg.Candidates[0].CurrentMode
	if mode.Send != "auto" || mode.MandateID == nil || *mode.MandateID != 1 {
		t.Fatalf("the candidate context already resolves auto under mandate 1: %+v", mode)
	}
	if got := historiqueRows(t, db); got != before {
		t.Fatal("candidates and suggestions write nothing")
	}
}

func TestProposalListAndShow(t *testing.T) {
	db := openTestDB(t)
	seedDeliveriesBase(t, db)
	ctx := context.Background()
	before := historiqueRows(t, db)

	list, err := db.ProposalList(ctx, ProposalListOptions{Location: parisLoc(t)})
	if err != nil || len(list.Proposals) != 3 {
		t.Fatalf("the nothing-entry aside by default: %+v err=%v", list.Proposals, err)
	}
	if list.Proposals[0].ID != 4 || list.Proposals[0].ToNote == nil ||
		!strings.Contains(*list.Proposals[0].ToNote, "draft 4 is older than the last answer (") ||
		!strings.Contains(*list.Proposals[0].ToNote, "proposal drop 4") {
		t.Fatalf("the overtaken draft carries its note: %+v", list.Proposals[0])
	}
	withAll, err := db.ProposalList(ctx, ProposalListOptions{All: true})
	if err != nil || len(withAll.Proposals) != 4 {
		t.Fatalf("all entries on request: %+v err=%v", withAll.Proposals, err)
	}
	decided, err := db.ProposalList(ctx, ProposalListOptions{State: "decidee"})
	if err != nil || len(decided.Proposals) != 1 || decided.Proposals[0].ID != 1 {
		t.Fatalf("the decided filter: %+v err=%v", decided.Proposals, err)
	}
	if _, err := db.ProposalList(ctx, ProposalListOptions{State: "maybe"}); !errors.Is(err, ErrInvalidProposalState) {
		t.Fatalf("an unknown proposal state is refused: %v", err)
	}

	show, err := db.ProposalShow(ctx, 1)
	if err != nil || show.Proposal.ID != 1 || len(show.Answers) != 1 || len(show.Sends) != 1 {
		t.Fatalf("the card: %+v err=%v", show, err)
	}
	if string(show.Proposal.ToneCheck) != "{\"mark\":true}" {
		t.Fatalf("the tone check answers decoded: %s", show.Proposal.ToneCheck)
	}
	if show.Message == nil || show.Message.Author == nil || *show.Message.Author != "Example One" {
		t.Fatalf("the answered message rides along: %+v", show.Message)
	}
	if _, err := db.ProposalShow(ctx, 999); !errors.Is(err, ErrProposalNotFound) {
		t.Fatalf("a missing proposal is refused: %v", err)
	}
	if got := historiqueRows(t, db); got != before {
		t.Fatal("proposal reads write nothing")
	}
}

func TestUnreportedAndUncertainSends(t *testing.T) {
	db := openTestDB(t)
	seedDeliveriesBase(t, db)
	ctx := context.Background()
	before := historiqueRows(t, db)

	unreported, err := db.UnreportedAutoDeliveries(ctx, parisLoc(t))
	if err != nil || len(unreported.Unreported) != 2 {
		t.Fatalf("the reported, simulated, notes and reaction sends aside: %+v err=%v", unreported.Unreported, err)
	}
	if unreported.Unreported[0].ID != 2 || unreported.Unreported[0].Mandate == nil || *unreported.Unreported[0].Mandate != "Intro answers" {
		t.Fatalf("the first unreported send with its mandate: %+v", unreported.Unreported[0])
	}
	// Listing twice changes nothing: nothing gets marked as reported by a read.
	again, err := db.UnreportedAutoDeliveries(ctx, parisLoc(t))
	if err != nil || len(again.Unreported) != 2 {
		t.Fatalf("still unreported after a read: %+v err=%v", again.Unreported, err)
	}

	uncertain, err := db.UncertainDeliveries(ctx, parisLoc(t))
	if err != nil || len(uncertain.Uncertain) != 1 || uncertain.Uncertain[0].ID != 7 {
		t.Fatalf("the one reservation with unknown outcome: %+v err=%v", uncertain.Uncertain, err)
	}
	if len(uncertain.Uncertain[0].ExternalRef) != 40 {
		t.Fatalf("the external reference is cut at forty: %q", uncertain.Uncertain[0].ExternalRef)
	}
	if !strings.Contains(uncertain.Guidance, "delivery resolve ID --outcome sent") {
		t.Fatalf("the guidance says how to resolve: %s", uncertain.Guidance)
	}
	if got := historiqueRows(t, db); got != before {
		t.Fatal("send reads write nothing")
	}
}

func seedGovPreflight(t *testing.T, db *DB) {
	t.Helper()
	insertRow(t, db, "preflight",
		Field{Name: "id", Value: int64(1)},
		Field{Name: "canal_id", Value: int64(1)}, Field{Name: "action", Value: "message"},
		Field{Name: "destinataires", Value: "[{\"personne_id\":2,\"nom\":\"Example One\"}]"},
		Field{Name: "sujet_texte", Value: "intro"}, Field{Name: "engagement", Value: "oui"},
		Field{Name: "message_id", Value: int64(1)}, Field{Name: "cree_le", Value: "2026-01-30T08:00:00Z"},
		Field{Name: "expire_le", Value: "2026-01-30T08:20:00Z"}, Field{Name: "etat", Value: "confirme"},
		Field{Name: "confirme_le", Value: "2026-01-30T08:05:00Z"},
		Field{Name: "texte_sha256", Value: "abc123"}, Field{Name: "texte_confirme", Value: "the final reply"},
		Field{Name: "contexte", Value: "{\"mode_note\":\"x\"}"})
	insertRow(t, db, "preflight",
		Field{Name: "id", Value: int64(2)}, Field{Name: "canal_id", Value: int64(1)},
		Field{Name: "action", Value: "message"}, Field{Name: "destinataires", Value: "[]"},
		Field{Name: "sujet_texte", Value: "intro"}, Field{Name: "engagement", Value: "non"},
		Field{Name: "cree_le", Value: "2026-01-01T08:00:00Z"}, Field{Name: "expire_le", Value: "2026-01-01T08:20:00Z"},
		Field{Name: "etat", Value: "ouvert"})
	insertRow(t, db, "preflight",
		Field{Name: "id", Value: int64(3)}, Field{Name: "canal_id", Value: int64(1)},
		Field{Name: "action", Value: "message"}, Field{Name: "destinataires", Value: "[]"},
		Field{Name: "sujet_texte", Value: "intro"}, Field{Name: "engagement", Value: "non"},
		Field{Name: "cree_le", Value: "2026-01-30T09:00:00Z"}, Field{Name: "expire_le", Value: "2026-01-30T09:20:00Z"},
		Field{Name: "etat", Value: "consomme"}, Field{Name: "envoi_id", Value: int64(1)},
		Field{Name: "texte_sha256", Value: "def456"},
		Field{Name: "consomme_le", Value: "2026-01-30T09:10:00Z"})
}

func TestPreflightListAndShow(t *testing.T) {
	db := openTestDB(t)
	seedDeliveriesBase(t, db)
	seedGovPreflight(t, db)
	ctx := context.Background()
	loc := parisLoc(t)
	before := historiqueRows(t, db)

	list, err := db.PreflightList(ctx, PreflightListOptions{Now: govNow, Location: loc})
	if err != nil || len(list.Preflights) != 3 || list.Preflights[0].Reference != "PF-3" {
		t.Fatalf("newest first: %+v err=%v", list.Preflights, err)
	}
	if list.Preflights[2].State != "expire" {
		t.Fatalf("a confirmed pre-flight past expiry reads expired: %+v", list.Preflights[2])
	}
	consumed, err := db.PreflightList(ctx, PreflightListOptions{State: "consomme", Now: govNow})
	if err != nil || len(consumed.Preflights) != 1 || consumed.Total != 3 {
		t.Fatalf("the consumed filter keeps the page total: %+v err=%v", consumed, err)
	}
	if _, err := db.PreflightList(ctx, PreflightListOptions{State: "maybe"}); !errors.Is(err, ErrInvalidPreflightState) {
		t.Fatalf("an unknown pre-flight state is refused: %v", err)
	}

	show, err := db.PreflightShow(ctx, "PF-1", PreflightShowOptions{Now: govNow, Location: loc})
	if err != nil {
		t.Fatalf("show: %v", err)
	}
	if show.Reference != "PF-1" || len(show.Recipients) != 1 || show.Recipients[0] != "Example One" {
		t.Fatalf("the card summary: %+v", show.PreflightSummary)
	}
	if show.TextSHA256 == nil || *show.TextSHA256 != "abc123" || show.ConfirmedText == nil || *show.ConfirmedText != "the final reply" {
		t.Fatalf("the bound text answers: %+v", show)
	}
	if string(show.RenderedContext) != "{\"mode_note\":\"x\"}" {
		t.Fatalf("the rendered context answers raw: %s", show.RenderedContext)
	}
	if show.ExpiresLocal == nil || *show.ExpiresLocal != "2026-01-30T09:20+01:00" {
		t.Fatalf("the expiry renders locally: %v", show.ExpiresLocal)
	}
	if _, err := db.PreflightShow(ctx, "PF-999", PreflightShowOptions{Now: govNow}); !errors.Is(err, ErrPreflightNotFound) {
		t.Fatalf("an absent pre-flight is refused: %v", err)
	}
	if _, err := db.PreflightShow(ctx, "bogus", PreflightShowOptions{Now: govNow}); !errors.Is(err, ErrPreflightNotFound) {
		t.Fatalf("an unreadable reference is refused as not found: %v", err)
	}
	if got := historiqueRows(t, db); got != before {
		t.Fatal("pre-flight reads write nothing")
	}
}
