// Unit tests of the message reads: `message show` at the source (full body, proven quote cut,
// attachments, recipients, journals), `message search`, `channel list` and `channel reactive`, and
// the local mail search and thread. Every read leaves the history journal unchanged.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"errors"
	"strings"
	"testing"
)

const messagesTestNow = "2026-10-20T10:00:00Z"

type messagesFixture struct {
	chatID     int64
	mailID     int64
	groupID    int64
	authorID   int64
	chatMsg    int64
	earlier    int64
	mailMsg    int64
	mailSecond int64
	longMsg    int64
}

func seedMessagesFixture(t *testing.T, db *DB) messagesFixture {
	t.Helper()
	seedPerson(t, db, 31, "nadia-fixture", "Nadia Essai")
	seedPerson(t, db, 32, "owner-fixture", "Owner Fixture")
	insertRow(t, db, "identite",
		Field{Name: "personne_id", Value: int64(32)}, Field{Name: "systeme", Value: "demo"},
		Field{Name: "type", Value: "mail"}, Field{Name: "valeur", Value: "owner@fixture.test"},
		Field{Name: "valide_du", Value: "2026-01-01T08:00:00Z"})
	execState(t, db, "UPDATE personne SET est_titulaire=1 WHERE id=32")
	fx := messagesFixture{authorID: 31}
	insertChannel := func(systeme, ctype, ref, title string, reactiveUntil any) int64 {
		execState(t, db,
			"INSERT INTO canal (systeme, type, ref_externe, titre, reactif_jusqu_a) VALUES (?,?,?,?,?)",
			systeme, ctype, ref, title, reactiveUntil)
		return scalar(t, db, "SELECT MAX(id) FROM canal")
	}
	fx.chatID = insertChannel("demo", "chat_1a1", "chat-fixture-1", "Fixture chat", nil) //nolint:misspell // stored channel type, shared with Python
	fx.mailID = insertChannel("demo", "conversation_mail", "mail-fixture-1", "Fixture mail", nil)
	fx.groupID = insertChannel("demo", "chat_groupe", "group-fixture-1", "Fixture group", "2026-10-20T11:00:00Z")
	insertMessage := func(canalID int64, ref string, conversation any, received, subject, body string, pieces int64, authorID *int64, reported any) int64 {
		execState(t, db,
			"INSERT INTO message (canal_id, ref_message, ref_conversation, auteur_personne_id, auteur_nom, auteur_mail, "+
				"recu_le, objet, corps_texte, a_pieces, statut, reveil_reporte_info) VALUES (?,?,?,?,?,?,?,?,?,?,?,?)",
			canalID, ref, conversation, authorID, "Nadia Essai", "nadia@fixture.test", received, subject, body, pieces, "nouveau", reported) //nolint:misspell // stored status value, shared with Python
		return scalar(t, db, "SELECT MAX(id) FROM message")
	}
	author := int64(31)
	fx.chatMsg = insertMessage(fx.chatID, "chat-ref-1", nil, "2026-10-20T08:00:00Z", "Renewal",
		"Please renew the contract soon.", 1, &author, nil)
	fx.longMsg = insertMessage(fx.chatID, "chat-ref-long", nil, "2026-10-19T08:00:00Z", "Long note",
		strings.Repeat("A long body that goes on and on. ", 30), 0, &author, nil)
	earlierBody := "The renewal landed on Friday morning, with the signed copy attached."
	fx.earlier = insertMessage(fx.mailID, "mail-ref-earlier", "thread-fixture-1", "2026-10-18T08:00:00Z", "Renewal", earlierBody, 0, &author, nil)
	quoted := "Here is the signed copy.\n\nFrom: Nadia Essai\nSent: Monday 19 October 2026 09:12\nTo: Nadia Essai\nSubject: Renewal\n" + earlierBody
	fx.mailMsg = insertMessage(fx.mailID, "mail-ref-1", "thread-fixture-1", "2026-10-19T09:12:00Z", "Renewal", quoted, 1, &author, nil)
	fx.mailSecond = insertMessage(fx.mailID, "mail-ref-2", "thread-fixture-1", "2026-10-20T06:00:00Z", "Renewal",
		"Thanks, contract secret: fixture-secret-value-never-printed inside.", 1, &author, nil)
	execState(t, db, "INSERT INTO piece (message_id, nom, type, taille, genre) VALUES (?,?,?,?,?)",
		fx.chatMsg, "scan.pdf", "application/pdf", 1200, "fichier")
	execState(t, db, "INSERT INTO piece (message_id, nom, type, taille, genre) VALUES (?,?,?,?,?)",
		fx.mailMsg, "signed.pdf", "application/pdf", 2400, "fichier")
	execState(t, db,
		"INSERT INTO message_destinataire (message_id, nom, mail, role, personne_id) VALUES (?,?,?,?,?)",
		fx.mailMsg, "Owner Fixture", "owner@fixture.test", "to", int64(32))
	execState(t, db,
		"INSERT INTO message_destinataire (message_id, nom, mail, role, personne_id) VALUES (?,?,?,?,?)",
		fx.mailMsg, "Nadia Essai", "nadia@fixture.test", "cc", int64(31))
	execState(t, db,
		"INSERT INTO message_statut (message_id, statut, le, par, raison) VALUES (?,?,?,?,?)",
		fx.chatMsg, "a_lire", "2026-10-20T08:05:00Z", "agent", "fixture") //nolint:misspell // stored status value, shared with Python
	execState(t, db,
		"INSERT INTO message_reaction (message_id, reaction, compte_id, nom, emetteur, le, vu_le) VALUES (?,?,?,?,?,?,?)",
		fx.chatMsg, "thumbs_up", "fixture-account", "Nadia Essai", "autrui", "2026-10-20T08:06:00Z", "2026-10-20T08:06:00Z") //nolint:misspell // stored sender value, shared with Python
	insertMessage(fx.groupID, "group-ref-pending", nil, "2026-10-20T09:00:00Z", "Pending",
		"A postponed group message.", 0, &author, `{"fixture":true}`)
	return fx
}

func TestMessageShowReadsFullBodyAndJournals(t *testing.T) {
	db := openTestDB(t)
	fx := seedMessagesFixture(t, db)
	before := historiqueRows(t, db)
	loc := parisLoc(t)
	shown, err := db.MessageShow(context.Background(), fx.chatMsg, MessageShowOptions{Location: loc, Now: messagesTestNow})
	if err != nil {
		t.Fatalf("show: %v", err)
	}
	if shown.BodyText != "Please renew the contract soon." {
		t.Fatalf("full body at the source: %q", shown.BodyText)
	}
	if shown.Author == nil || *shown.Author != "Nadia Essai" || shown.ChannelType == nil || *shown.ChannelType != "chat_1a1" {
		t.Fatalf("summary: %+v", shown.MessageSummaryLine)
	}
	if shown.AuthorPerson == nil || shown.AuthorPerson.ID != 31 || shown.AuthorPerson.Slug != "nadia-fixture" {
		t.Fatalf("author person: %+v", shown.AuthorPerson)
	}
	if len(shown.Attachments) != 1 || shown.Attachments[0].Name != "scan.pdf" || shown.AttachmentsNotListed {
		t.Fatalf("attachments: %+v notListed=%v", shown.Attachments, shown.AttachmentsNotListed)
	}
	if len(shown.ToSummarise) != 1 || shown.ToSummarise[0] != shown.Attachments[0].ID {
		t.Fatalf("to summarise: %v", shown.ToSummarise)
	}
	if len(shown.StatusHistory) != 1 || len(shown.Reactions) != 1 || shown.Reactions[0].Reaction != "thumbs_up" {
		t.Fatalf("history and reactions: %+v %+v", shown.StatusHistory, shown.Reactions)
	}
	if len(shown.RecentConversation) != 1 || shown.RecentConversation[0].ID != fx.longMsg {
		t.Fatalf("recent conversation: %+v", shown.RecentConversation)
	}
	long, err := db.MessageShow(context.Background(), fx.longMsg, MessageShowOptions{Location: loc, Now: messagesTestNow})
	if err != nil {
		t.Fatalf("show long: %v", err)
	}
	if len(long.Preview) >= len(long.BodyText) || len(long.BodyText) < 900 {
		t.Fatalf("the preview is short but the body is whole: preview=%d body=%d", len(long.Preview), len(long.BodyText))
	}
	if _, err := db.MessageShow(context.Background(), 9999, MessageShowOptions{Location: loc, Now: messagesTestNow}); !errors.Is(err, ErrMessageNotFound) {
		t.Fatalf("unknown message: %v", err)
	}
	if got := historiqueRows(t, db); got != before {
		t.Fatalf("a show writes nothing: historique %d -> %d", before, got)
	}
}

func TestMessageShowCutsProvenQuoteOnly(t *testing.T) {
	db := openTestDB(t)
	fx := seedMessagesFixture(t, db)
	loc := parisLoc(t)
	shown, err := db.MessageShow(context.Background(), fx.mailMsg, MessageShowOptions{Location: loc, Now: messagesTestNow})
	if err != nil {
		t.Fatalf("show mail: %v", err)
	}
	if shown.BodyText != "Here is the signed copy." {
		t.Fatalf("the proven quote is cut: %q", shown.BodyText)
	}
	if shown.QuotedCut == nil || shown.QuotedCut.SourceID != fx.earlier || shown.QuotedCut.WordsRemoved == 0 {
		t.Fatalf("the cut names its source: %+v", shown.QuotedCut)
	}
	if shown.Recipients == nil || !shown.Recipients.OwnerListed || len(shown.Recipients.List) != 2 {
		t.Fatalf("recipients: %+v", shown.Recipients)
	}
	full, err := db.MessageShow(context.Background(), fx.mailMsg, MessageShowOptions{Full: true, Location: loc, Now: messagesTestNow})
	if err != nil {
		t.Fatalf("show full: %v", err)
	}
	if !strings.Contains(full.BodyText, "From: Nadia Essai") || full.QuotedCut != nil {
		t.Fatalf("the full form keeps the quoted history: %q cut=%+v", full.BodyText, full.QuotedCut)
	}
	second, err := db.MessageShow(context.Background(), fx.mailSecond, MessageShowOptions{Location: loc, Now: messagesTestNow})
	if err != nil {
		t.Fatalf("show second mail: %v", err)
	}
	if !second.AttachmentsNotListed || second.Attachments != nil {
		t.Fatalf("a mail with attachments none listed is a signal, never an empty list: %+v listed=%v", second.Attachments, second.AttachmentsNotListed)
	}
}

func TestMessageSearchFTSAndRefusals(t *testing.T) {
	db := openTestDB(t)
	fx := seedMessagesFixture(t, db)
	loc := parisLoc(t)
	before := historiqueRows(t, db)
	result, err := db.MessageSearch(context.Background(), "renew contract", 10, loc)
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	found := map[int64]bool{}
	for _, hit := range result.Results {
		found[hit.ID] = true
		if hit.Excerpt == "" {
			t.Fatalf("a hit carries its excerpt: %+v", hit)
		}
	}
	if !found[fx.chatMsg] {
		t.Fatalf("the chat message holding both words is found: %+v", result.Results)
	}
	if _, err := db.MessageSearch(context.Background(), "  ;;  ", 10, loc); !errors.Is(err, ErrEmptyMessageSearch) {
		t.Fatalf("an empty search is refused: %v", err)
	}
	if got := historiqueRows(t, db); got != before {
		t.Fatalf("a search writes nothing: %d -> %d", before, got)
	}
}

func TestChannelListFiltersAndCutoff(t *testing.T) {
	db := openTestDB(t)
	fx := seedMessagesFixture(t, db)
	loc := parisLoc(t)
	before := historiqueRows(t, db)
	result, err := db.ChannelList(context.Background(), ChannelListOptions{Location: loc, Now: messagesTestNow})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(result.Channels) != 3 || result.Total != 3 || result.Truncated {
		t.Fatalf("all channels: %+v", result)
	}
	if result.Channels[0].ID != fx.groupID || !result.Channels[0].Reactive {
		t.Fatalf("most recent first, the group is reactive: %+v", result.Channels[0])
	}
	chatType := "chat_1a1" //nolint:misspell // stored channel type, shared with Python
	onlyChat, err := db.ChannelList(context.Background(), ChannelListOptions{Type: &chatType, Location: loc, Now: messagesTestNow})
	if err != nil || len(onlyChat.Channels) != 1 || onlyChat.Channels[0].ID != fx.chatID {
		t.Fatalf("by type: %+v err=%v", onlyChat, err)
	}
	search := "Fixture mail"
	bySearch, err := db.ChannelList(context.Background(), ChannelListOptions{Search: &search, Location: loc, Now: messagesTestNow})
	if err != nil || len(bySearch.Channels) != 1 || bySearch.Channels[0].ID != fx.mailID {
		t.Fatalf("by title search: %+v err=%v", bySearch, err)
	}
	one := 1
	var warnings []string
	capped, err := db.ChannelList(context.Background(), ChannelListOptions{
		Limit: &one, Location: loc, Now: messagesTestNow,
		Warn: func(line string) { warnings = append(warnings, line) },
	})
	if err != nil || len(capped.Channels) != 1 || capped.Total != 3 || !capped.Truncated {
		t.Fatalf("capped with its true total: %+v err=%v", capped, err)
	}
	if len(warnings) != 1 {
		t.Fatalf("the cutoff warns once: %v", warnings)
	}
	if got := historiqueRows(t, db); got != before {
		t.Fatalf("a listing writes nothing: %d -> %d", before, got)
	}
}

func TestReactiveChannelListReadsRemainingAndPending(t *testing.T) {
	db := openTestDB(t)
	seedMessagesFixture(t, db)
	loc := parisLoc(t)
	before := historiqueRows(t, db)
	result, err := db.ReactiveChannelList(context.Background(), messagesTestNow, loc)
	if err != nil {
		t.Fatalf("reactive list: %v", err)
	}
	if len(result.Channels) != 1 {
		t.Fatalf("one reactive channel: %+v", result.Channels)
	}
	line := result.Channels[0]
	if line.RemainingMin != 60 || line.PostponedPending != 1 {
		t.Fatalf("remaining minutes and pending postponed: %+v", line)
	}
	if got := historiqueRows(t, db); got != before {
		t.Fatalf("a reactive read writes nothing: %d -> %d", before, got)
	}
}

func TestLocalMailSearchAndThread(t *testing.T) {
	db := openTestDB(t)
	fx := seedMessagesFixture(t, db)
	before := historiqueRows(t, db)
	result, err := db.MailSearchLocal(context.Background(), "contract secret", 20)
	if err != nil {
		t.Fatalf("mail search: %v", err)
	}
	foundMail := false
	for _, hit := range result.Results {
		if hit.MessageID != nil && *hit.MessageID == fx.mailSecond {
			foundMail = true
		}
		if hit.MessageID != nil && *hit.MessageID == fx.chatMsg {
			t.Fatalf("a chat message never joins a mail search: %+v", hit)
		}
	}
	if !foundMail {
		t.Fatalf("the stored mail holding both words is found: %+v", result.Results)
	}
	for _, hit := range result.Results {
		if strings.Contains(hit.Excerpt, "fixture-secret-value-never-printed") {
			t.Fatal("a preview never carries a secret")
		}
	}
	thread, err := db.MailThreadLocal(context.Background(), fx.mailMsg)
	if err != nil {
		t.Fatalf("thread: %v", err)
	}
	if thread.MessageID != fx.mailMsg || len(thread.Messages) != 3 {
		t.Fatalf("the whole thread in full: %+v", thread)
	}
	if thread.Messages[0].BodyText != "The renewal landed on Friday morning, with the signed copy attached." {
		t.Fatalf("the first mail in full: %q", thread.Messages[0].BodyText)
	}
	if strings.Contains(thread.Messages[2].BodyText, "fixture-secret-value-never-printed") {
		t.Fatal("a thread body never carries a secret")
	}
	if !thread.Messages[2].AttachmentsNotListed || thread.Messages[2].Pieces != nil {
		t.Fatalf("the last mail lists nothing and says so: %+v", thread.Messages[2])
	}
	if _, err := db.MailThreadLocal(context.Background(), fx.chatMsg); !errors.Is(err, ErrNoMailThread) {
		t.Fatalf("a message without a thread reference is refused: %v", err)
	}
	if _, err := db.MailThreadLocal(context.Background(), 9999); !errors.Is(err, ErrMessageNotFound) {
		t.Fatalf("an unknown message is refused: %v", err)
	}
	if got := historiqueRows(t, db); got != before {
		t.Fatalf("mail reads write nothing: %d -> %d", before, got)
	}
}

func TestMessageShowExposesEditedAt(t *testing.T) {
	db := openTestDB(t)
	fx := seedMessagesFixture(t, db)
	loc := parisLoc(t)
	// give the chat message an edited_at
	execState(t, db, "UPDATE message SET edited_at='2026-10-20T09:00:00Z' WHERE id=?", fx.chatMsg)
	shown, err := db.MessageShow(context.Background(), fx.chatMsg, MessageShowOptions{Location: loc, Now: messagesTestNow})
	if err != nil {
		t.Fatalf("show: %v", err)
	}
	if shown.EditedLocal == nil || *shown.EditedLocal != "2026-10-20T11:00:00+02:00" {
		t.Fatalf("edited_at_local: got %v, want Paris local time", shown.EditedLocal)
	}
	// without edited_at, the field is absent
	shown2, err := db.MessageShow(context.Background(), fx.mailMsg, MessageShowOptions{Location: loc, Now: messagesTestNow})
	if err != nil {
		t.Fatalf("show mail: %v", err)
	}
	if shown2.EditedLocal != nil {
		t.Fatalf("edited_at_local absent: got %v, want nil", shown2.EditedLocal)
	}
}
