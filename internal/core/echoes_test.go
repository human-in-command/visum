// Pure unit tests of notification repeats (ported from tests/test_notification_echoes.py): a chat
// platform notification mail matched to the collected chat message it repeats.
package core

import "testing"

func TestDetectNotificationRepeat(t *testing.T) {
	info, ok := DetectEcho(EchoMessage{
		AuthorMail: "no-reply@teams.mail.microsoft",
		Subject:    "Nadia Essai sent you a message",
		AuthorName: "Microsoft Teams",
		Body:       "The renewal is signed, see the attached copy.\nOpen the chat to reply.",
	})
	if !ok {
		t.Fatal("the notification mail must be recognized")
	}
	if info.Platform != "teams" || !info.HasName || info.Name != "Nadia Essai" {
		t.Fatalf("info: %+v", info)
	}
	if info.Excerpt == "" {
		t.Fatal("an excerpt is required to match")
	}
}

func TestNotificationSummaryNamesNobody(t *testing.T) {
	name, ok := NotifiedName("You have new activity in Teams", "You have new activity in Teams")
	if ok {
		t.Fatalf("a summary names nobody, got %q", name)
	}
}

func TestFindNotificationOriginal(t *testing.T) {
	info, ok := DetectEcho(EchoMessage{
		AuthorMail: "noreply@email.teams.microsoft.com",
		Subject:    "Nadia Essai sent a message",
		Body:       "The renewal is signed, see the attached copy.",
	})
	if !ok {
		t.Fatal("recognized expected")
	}
	candidates := []EchoCandidate{
		{ID: 1, ChannelType: "chat_1a1", ReceivedAt: "2026-10-20T08:30:00Z",
			AuthorName: "Nadia Essai", Body: "Unrelated first line here."},
		{ID: 2, ChannelType: "chat_1a1", ReceivedAt: "2026-10-20T08:32:00Z",
			AuthorName: "Nadia Essai", Body: "The renewal is signed, see the attached copy. Thanks!"},
		{ID: 3, ChannelType: "conversation_mail", ReceivedAt: "2026-10-20T08:32:30Z",
			AuthorName: "Nadia Essai", Body: "The renewal is signed, see the attached copy."},
	}
	id, found := FindEchoOriginal(info, "2026-10-20T08:33:00Z", candidates)
	if !found || id != 2 {
		t.Fatalf("original id=%d found=%v", id, found)
	}
}

func TestNormalizeForEchoFoldsAccents(t *testing.T) {
	if got := NormalizeForEcho("  Café   RENEWAL "); got != "cafe renewal" {
		t.Fatalf("got %q", got)
	}
	if got := EchoSkeleton("Café: renewal!"); got != "caferenewal" {
		t.Fatalf("got %q", got)
	}
}

func TestPartialReadingHint(t *testing.T) {
	all := []PartialMessage{
		{ID: 1, ReceivedAt: "2026-10-20T08:00:00Z", ChannelType: "chat_1a1"},
		{ID: 2, ReceivedAt: "2026-10-20T09:00:00Z", ChannelType: "conversation_mail"},
	}
	hint, ok := PartialReadingHint(all, all[:1])
	if !ok || hint.ID != 2 || hint.ChannelType != "conversation_mail" {
		t.Fatalf("hint: %+v ok=%v", hint, ok)
	}
	if _, ok := PartialReadingHint(all, all); ok {
		t.Fatal("nothing retained outside the filter")
	}
}
