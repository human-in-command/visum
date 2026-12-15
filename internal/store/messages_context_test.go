// Unit tests of the context reads and the exchanges: `context message`, `context person` and
// `context case` with their cards, applicable mandates, reply history and recent log, and
// `exchanges` across channels with its refusals. Every read leaves the history journal unchanged.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func seedContextFixture(t *testing.T, db *DB) messagesFixture {
	t.Helper()
	fx := seedMessagesFixture(t, db)
	// The owner's reply in the one-to-one chat, and an owner mail addressed to her.
	execState(t, db,
		"INSERT INTO message (canal_id, ref_message, auteur_nom, de_titulaire, emetteur, recu_le, objet, corps_texte, statut) "+
			"VALUES (?,?,?,?,?,?,?,?,?)",
		fx.chatID, "chat-ref-owner", "Owner Fixture", 1, "titulaire", "2026-10-20T08:30:00Z", "Renewal",
		"I will renew it tomorrow.", "envoye") //nolint:misspell // stored sender and status values, shared with Python
	execState(t, db,
		"INSERT INTO message (canal_id, ref_message, auteur_nom, de_titulaire, emetteur, recu_le, objet, corps_texte, statut) "+
			"VALUES (?,?,?,?,?,?,?,?,?)",
		fx.mailID, "mail-ref-owner", "Owner Fixture", 1, "titulaire", "2026-10-19T10:00:00Z", "Renewal",
		"The signed copy is attached.", "envoye") //nolint:misspell // stored sender and status values, shared with Python
	ownerMail := scalar(t, db, "SELECT MAX(id) FROM message")
	execState(t, db,
		"INSERT INTO message_destinataire (message_id, nom, mail, role, personne_id) VALUES (?,?,?,?,?)",
		ownerMail, "Nadia Essai", "nadia@fixture.test", "to", int64(31))
	// Group exchanges: hers, then the owner's reply inside the window, and an owner message before any
	// of hers (kept out by the group rule).
	execState(t, db,
		"INSERT INTO message (canal_id, ref_message, auteur_nom, de_titulaire, emetteur, recu_le, corps_texte, statut) VALUES (?,?,?,?,?,?,?,?)",
		fx.groupID, "group-ref-early-owner", "Owner Fixture", 1, "titulaire", "2026-10-19T07:00:00Z",
		"An early owner note.", "envoye")
	execState(t, db,
		"INSERT INTO message (canal_id, ref_message, auteur_personne_id, auteur_nom, recu_le, corps_texte, statut) VALUES (?,?,?,?,?,?,?)",
		fx.groupID, "group-ref-her", 31, "Nadia Essai", "2026-10-19T08:00:00Z",
		"Can the group meet on Friday?", "nouveau") //nolint:misspell // stored status value, shared with Python
	execState(t, db,
		"INSERT INTO message (canal_id, ref_message, auteur_nom, de_titulaire, emetteur, recu_le, corps_texte, statut) VALUES (?,?,?,?,?,?,?,?)",
		fx.groupID, "group-ref-owner", "Owner Fixture", 1, "titulaire", "2026-10-19T20:00:00Z",
		"Friday works for the group.", "envoye") //nolint:misspell // stored sender and status values, shared with Python
	// The send matrix: one rule aiming at the chat, one pure system default.
	insertRow(t, db, "regle_mode",
		Field{Name: "canal_id", Value: fx.chatID}, Field{Name: "envoi", Value: "proposition"},
		Field{Name: "marque", Value: "ninja"})
	insertRow(t, db, "regle_mode",
		Field{Name: "envoi", Value: "jamais"}, Field{Name: "marque", Value: "marquee"},
		Field{Name: "defaut_systeme", Value: int64(1)})
	// A case, its member, and the chat message attached to it.
	execState(t, db,
		"INSERT INTO dossier (titre, etat, ouvert_le) VALUES (?,?,?)",
		"Renewal case", "ouvert", "2026-10-20T08:00:00Z")
	caseID := scalar(t, db, "SELECT MAX(id) FROM dossier")
	execState(t, db, "INSERT INTO dossier_personne (dossier_id, personne_id) VALUES (?,?)", caseID, int64(31))
	execState(t, db, "INSERT INTO dossier_etat (dossier_id, etat, le, par) VALUES (?,?,?,?)",
		caseID, "ouvert", "2026-10-20T08:00:00Z", "agent")
	// A proposal answered by the owner, and a real send, in the chat.
	execState(t, db,
		"INSERT INTO proposition (canal_id, message_id, destinataires, texte, action, etat, cree_le) VALUES (?,?,?,?,?,?,?)",
		fx.chatID, fx.chatMsg, "nadia@fixture.test", "A proposed reply text.", "propose", "decidee", "2026-10-20T08:10:00Z")
	proposalID := scalar(t, db, "SELECT MAX(id) FROM proposition")
	execState(t, db,
		"INSERT INTO reponse_titulaire (proposition_id, reponse, verdict, cree_le) VALUES (?,?,?,?)",
		proposalID, "valide_tel_quel", "juste", "2026-10-20T08:12:00Z")
	execState(t, db,
		"INSERT INTO envoi (canal_id, message_id, mode, marque, le, simule, type) VALUES (?,?,?,?,?,?,?)",
		fx.chatID, fx.chatMsg, "valide", "ninja", "2026-10-20T08:15:00Z", 0, "message")
	// A log entry on the person.
	execState(t, db,
		"INSERT INTO journal (le, type, titre, texte, personne_id) VALUES (?,?,?,?,?)",
		"2026-10-20T08:20:00Z", "interaction", "Contract discussion", "Discussed the renewal terms.", int64(31))
	return fx
}

func contextOpts(t *testing.T) ContextOptions {
	t.Helper()
	return ContextOptions{Location: parisLoc(t), Now: messagesTestNow}
}

func TestContextMessageAssemblesItsBlocks(t *testing.T) {
	db := openTestDB(t)
	fx := seedContextFixture(t, db)
	before := historiqueRows(t, db)
	result, err := db.ContextMessage(context.Background(), fx.chatMsg, contextOpts(t))
	if err != nil {
		t.Fatalf("context message: %v", err)
	}
	if result.Message.BodyText != "Please renew the contract soon." {
		t.Fatalf("the readable body: %q", result.Message.BodyText)
	}
	if len(result.RecentConversation) == 0 {
		t.Fatal("the recent conversation stands")
	}
	if result.Person == nil || result.Person.ID != 31 {
		t.Fatalf("the author card: %+v", result.Person)
	}
	if len(result.Person.FactHistory) != 0 || len(result.Person.TrustHistory) != 0 {
		t.Fatalf("the message context card carries no history: %+v", result.Person)
	}
	if len(result.ApplicableMandates) < 2 {
		t.Fatalf("the aiming rule and the pure default apply: %+v", result.ApplicableMandates)
	}
	foundAiming := false
	for _, mandate := range result.ApplicableMandates {
		if mandate.Send == "proposition" {
			foundAiming = true
		}
	}
	if !foundAiming {
		t.Fatalf("the chat rule is among them: %+v", result.ApplicableMandates)
	}
	if len(result.ReplyHistory.Proposals) != 1 || result.ReplyHistory.Proposals[0].OwnerResponse == nil ||
		*result.ReplyHistory.Proposals[0].OwnerResponse != "valide_tel_quel" {
		t.Fatalf("the reply history: %+v", result.ReplyHistory)
	}
	if len(result.ReplyHistory.Sends) != 1 {
		t.Fatalf("the sends: %+v", result.ReplyHistory.Sends)
	}
	if len(result.RecentLog) != 1 || result.RecentLog[0].Title != "Contract discussion" {
		t.Fatalf("the recent log: %+v", result.RecentLog)
	}
	if _, err := db.ContextMessage(context.Background(), 9999, contextOpts(t)); !errors.Is(err, ErrMessageNotFound) {
		t.Fatalf("an unknown message is refused: %v", err)
	}
	if got := historiqueRows(t, db); got != before {
		t.Fatalf("a context read writes nothing: %d -> %d", before, got)
	}
}

func TestContextPersonAndCase(t *testing.T) {
	db := openTestDB(t)
	fx := seedContextFixture(t, db)
	before := historiqueRows(t, db)
	opts := contextOpts(t)
	person, err := db.ContextPerson(context.Background(), "nadia-fixture", opts)
	if err != nil {
		t.Fatalf("context person: %v", err)
	}
	if person.Person.ID != 31 || len(person.RecentMessages) == 0 {
		t.Fatalf("the person card and her messages: %+v", person.RecentMessages)
	}
	if len(person.OpenCases) != 1 || person.OpenCases[0].Title != "Renewal case" {
		t.Fatalf("her open cases: %+v", person.OpenCases)
	}
	if len(person.RecentLog) != 1 {
		t.Fatalf("her log: %+v", person.RecentLog)
	}
	if _, err := db.ContextPerson(context.Background(), "nobody-fixture-xyz", opts); !errors.Is(err, ErrPersonNotFound) {
		t.Fatalf("an unknown person is refused: %v", err)
	}
	caseID := scalar(t, db, "SELECT id FROM dossier WHERE titre='Renewal case'")
	caseResult, err := db.ContextCase(context.Background(), caseID, opts)
	if err != nil {
		t.Fatalf("context case: %v", err)
	}
	if caseResult.Case.ID != caseID || len(caseResult.People) != 1 || caseResult.People[0].ID != 31 {
		t.Fatalf("the case card and its people: %+v", caseResult.Case)
	}
	_ = fx
	if _, err := db.ContextCase(context.Background(), 9999, opts); !errors.Is(err, ErrCaseNotFound) {
		t.Fatalf("an unknown case is refused: %v", err)
	}
	if got := historiqueRows(t, db); got != before {
		t.Fatalf("context reads write nothing: %d -> %d", before, got)
	}
}

func TestExchangesAcrossChannelsInFull(t *testing.T) {
	db := openTestDB(t)
	seedContextFixture(t, db)
	before := historiqueRows(t, db)
	opts := ExchangeOptions{PersonRef: "nadia-fixture", Location: parisLoc(t), Now: messagesTestNow}
	result, err := db.Exchanges(context.Background(), opts)
	if err != nil {
		t.Fatalf("exchanges: %v", err)
	}
	if result.Person.ID != 31 || result.TotalFound == 0 || result.Returned != len(result.Exchanges) {
		t.Fatalf("the exchanges answer: %+v", result)
	}
	texts := map[string]string{}
	for _, entry := range result.Exchanges {
		texts[entry.Text] = entry.Direction
	}
	if texts["Please renew the contract soon."] != "from_contact" {
		t.Fatalf("her chat message, in full: %v", texts)
	}
	if texts["I will renew it tomorrow."] != "from_owner" {
		t.Fatalf("the owner reply in one-to-one: %v", texts)
	}
	if texts["Friday works for the group."] != "from_owner" {
		t.Fatalf("the owner group reply inside the window: %v", texts)
	}
	if _, kept := texts["An early owner note."]; kept {
		t.Fatalf("an owner group message before hers is kept out: %v", texts)
	}
	if _, kept := texts["Subject: Renewal\nThe signed copy is attached."]; !kept {
		t.Fatalf("the owner mail to her, with its subject: %v", texts)
	}
	previous := ""
	for _, entry := range result.Exchanges {
		if entry.WhenLocal < previous {
			t.Fatalf("chronological order: %q after %q", entry.WhenLocal, previous)
		}
		previous = entry.WhenLocal
	}
	since := "2026-10-20"
	sinceResult, err := db.Exchanges(context.Background(), ExchangeOptions{
		PersonRef: "nadia-fixture", Since: &since, Location: parisLoc(t), Now: messagesTestNow,
	})
	if err != nil {
		t.Fatalf("exchanges since: %v", err)
	}
	if sinceResult.Period.N != 50 || sinceResult.TotalFound >= result.TotalFound {
		t.Fatalf("the since bound narrows and counts 50 by default: %+v", sinceResult.Period)
	}
	badCount := 0
	if _, err := db.Exchanges(context.Background(), ExchangeOptions{
		PersonRef: "nadia-fixture", N: &badCount, Location: parisLoc(t), Now: messagesTestNow,
	}); !errors.Is(err, ErrInvalidExchangeCount) {
		t.Fatalf("a count below one is refused: %v", err)
	}
	badChannel := "nowhere-fixture"
	if _, err := db.Exchanges(context.Background(), ExchangeOptions{
		PersonRef: "nadia-fixture", ChannelRef: &badChannel, Location: parisLoc(t), Now: messagesTestNow,
	}); !errors.Is(err, ErrChannelNotFound) {
		t.Fatalf("an unresolvable channel is refused: %v", err)
	}
	badSince := "next week"
	if _, err := db.Exchanges(context.Background(), ExchangeOptions{
		PersonRef: "nadia-fixture", Since: &badSince, Location: parisLoc(t), Now: messagesTestNow,
	}); err == nil {
		t.Fatal("an unreadable since is refused")
	}
	chatType := "chat_1a1" //nolint:misspell // stored channel type, shared with Python
	filtered, err := db.Exchanges(context.Background(), ExchangeOptions{
		PersonRef: "nadia-fixture", ChannelRef: &chatType, Location: parisLoc(t), Now: messagesTestNow,
	})
	if err != nil {
		t.Fatalf("exchanges by type: %v", err)
	}
	for _, entry := range filtered.Exchanges {
		if entry.ChannelType != chatType {
			t.Fatalf("the filter keeps only its type: %+v", entry)
		}
	}
	if !strings.Contains(result.Order, "chronological") {
		t.Fatalf("the order is named: %q", result.Order)
	}
	if got := historiqueRows(t, db); got != before {
		t.Fatalf("exchanges write nothing: %d -> %d", before, got)
	}
}
