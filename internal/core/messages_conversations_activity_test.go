package core

import (
	"slices"
	"strings"
	"testing"
)

func convPair(id, channel int64, state, cause, received string) ConversationPair {
	ch := channel
	return ConversationPair{
		Message: ConversationMessage{ID: id, ChannelID: &ch, ReceivedAt: received, Urgency: "aucune"}, //nolint:misspell // stored urgency value, shared with Python
		State:   state, Cause: cause,
	}
}

func TestConversationSectionAndGrouping(t *testing.T) {
	if ConversationSectionOf(StateToHandle, []string{"first_contact"}) != ConversationSectionFirstContacts {
		t.Fatal("all first contacts make the first-contacts section")
	}
	if ConversationSectionOf(StateToHandle, []string{"first_contact", "other"}) != ConversationSectionToHandle {
		t.Fatal("a mixed cause stays in to-handle")
	}
	if ConversationSectionOf(StateClosed, nil) != "" {
		t.Fatal("closed has no section")
	}
	covered := int64(90)
	pairs := []ConversationPair{
		convPair(1, 10, StateToHandle, "first_contact", "2026-10-20T08:00:00Z"),
		convPair(2, 10, StateToConfirm, "", "2026-10-20T09:00:00Z"),
		convPair(3, 20, StateToRead, "", "2026-10-20T07:00:00Z"),
		convPair(4, 20, StateClosed, "", "2026-10-20T06:00:00Z"),
	}
	pairs[1].CoveredBy = &covered
	entries := GroupConversations(pairs, map[int64]ConversationChannel{
		10: {Type: "chat_1a1"}, //nolint:misspell // stored channel type, shared with Python
	})
	if len(entries) != 2 {
		t.Fatalf("one entry per conversation: %+v", entries)
	}
	first := entries[0]
	if first.Section != ConversationSectionFirstContacts || first.State != StateToHandle || first.Messages != 1 {
		t.Fatalf("the leading entry: %+v", first)
	}
	if len(first.ToConfirmIDs) != 1 || first.CoveredByReply == nil || *first.CoveredByReply != 90 {
		t.Fatalf("a covered confirmation is kept, not dropped: %+v", first)
	}
	counts := ConversationSectionCounts(entries)
	if counts[ConversationSectionFirstContacts] != 1 || counts[ConversationSectionToRead] != 1 {
		t.Fatalf("counts: %v", counts)
	}
	bySection := ConversationsBySection(entries, false)
	if _, hidden := bySection[ConversationSectionHandled]; hidden {
		t.Fatal("handled stays hidden without all")
	}
}

func TestWorkingDaysBetweenAcrossAWeekend(t *testing.T) {
	loc, err := LoadLocation("Europe/Paris")
	if err != nil {
		t.Fatal(err)
	}
	days, err := WorkingDaysBetween("2026-10-16T10:00:00Z", "2026-10-19T10:00:00Z", loc)
	if err != nil || days != 1 {
		t.Fatalf("friday to monday: %d %v", days, err)
	}
	back, err := WorkingDaysBetween("2026-10-19T10:00:00Z", "2026-10-16T10:00:00Z", loc)
	if err != nil || back != -1 {
		t.Fatalf("negative the other way: %d %v", back, err)
	}
	same, err := WorkingDaysBetween("2026-10-19T08:00:00Z", "2026-10-19T20:00:00Z", loc)
	if err != nil || same != 0 {
		t.Fatalf("same day: %d %v", same, err)
	}
}

func TestLastWordEntriesSkipMeetingAnswersAndOldOnes(t *testing.T) {
	loc, err := LoadLocation("Europe/Paris")
	if err != nil {
		t.Fatal(err)
	}
	owner := "titulaire" //nolint:misspell // stored sender value, shared with Python
	agent := "assistant" //nolint:misspell // stored sender value, shared with Python
	old := "2026-09-01T08:00:00Z"
	recent := "2026-10-19T08:00:00Z"
	last := []LastWordInput{
		{ChannelID: 1, Sender: &owner, ReceivedAt: &recent, ChannelType: "chat_1a1"},                           //nolint:misspell // stored channel type, shared with Python
		{ChannelID: 2, Sender: &agent, ReceivedAt: &recent, ChannelType: "chat_groupe", MeetingResponse: true}, //nolint:misspell // stored channel type, shared with Python
		{ChannelID: 3, Sender: &owner, ReceivedAt: &old, ChannelType: "chat_1a1"},                              //nolint:misspell // stored channel type, shared with Python
		{ChannelID: 4, Sender: &owner, ReceivedAt: &recent, ChannelType: "notes"},                              //nolint:misspell // stored channel type, shared with Python
	}
	entries := LastWordEntries(last, "2026-10-01T00:00:00Z", "2026-10-20T10:00:00Z", loc, nil)
	if len(entries) != 1 || entries[0].Conversation != 1 || entries[0].LastWord != "owner" {
		t.Fatalf("only the recent owner last word: %+v", entries)
	}
	unit, n, err := ElapsedParts("2026-10-20T09:30:00Z", "2026-10-20T10:00:00Z")
	if err != nil || unit != "min" || n != 30 {
		t.Fatalf("elapsed: %s %d %v", unit, n, err)
	}
}

func activityCand(id int64, received string) ActivityCandidate {
	channel := int64(10)
	author := int64(7)
	c := ActivityCandidate{
		ID: id, ChannelID: &channel, ChannelType: "chat_groupe", ReceivedAt: received, //nolint:misspell // stored channel type, shared with Python
		AuthorPersonID: &author, AuthorLabel: "Nadia Essai",
	}
	return c
}

func TestActivityMatchingIsStrictIDOnly(t *testing.T) {
	c := activityCand(1, "2026-10-20T09:00:00Z")
	current := int64(99)
	reasons := MatchReasons(c, []int64{7}, nil, &current, nil)
	if len(reasons) != 1 || reasons[0] != ActivityReasonSamePerson {
		t.Fatalf("same person on another channel: %v", reasons)
	}
	sameChannel := MatchReasons(c, []int64{7}, nil, c.ChannelID, nil)
	if len(sameChannel) != 0 {
		t.Fatalf("the current channel is not cross-channel: %v", sameChannel)
	}
	topic := int64(42)
	c.TopicID = &topic
	if got := MatchReasons(c, nil, []int64{42}, &current, nil); len(got) != 1 || got[0] != ActivityReasonSameTopic {
		t.Fatalf("same topic anywhere: %v", got)
	}
	notes := c
	notes.ChannelType = "notes" //nolint:misspell // stored channel type, shared with Python
	if got := MatchReasons(notes, []int64{7}, []int64{42}, &current, nil); len(got) != 0 {
		t.Fatalf("notes never match: %v", got)
	}
	ownerExcluded := MatchReasons(c, []int64{8}, nil, &current, []int64{8})
	if len(ownerExcluded) != 0 {
		t.Fatalf("owner ids are removed from the person ids: %v", ownerExcluded)
	}
}

func TestSelectActivityPreviewAndAfterOpen(t *testing.T) {
	current := int64(99)
	since := "2026-10-20T08:00:00Z"
	candidates := []ActivityCandidate{
		activityCand(1, "2026-10-20T07:00:00Z"),
		activityCand(2, "2026-10-20T09:00:00Z"),
		activityCand(3, "2026-10-20T10:00:00Z"),
	}
	preview := SelectActivity(candidates, ActivitySelection{PersonIDs: []int64{7}, ChannelID: &current, SinceISO: &since, Mode: ActivityModePreview})
	if len(preview) != 2 || preview[0].ID != 3 || preview[1].ID != 2 {
		t.Fatalf("preview is newest first, strictly after: %+v", preview)
	}
	maxOpen := int64(2)
	after := SelectActivity(candidates, ActivitySelection{
		PersonIDs: []int64{7}, ChannelID: &current, SinceISO: &since,
		Mode: ActivityModeAfterOpen, MaxOpenID: &maxOpen, Seen: []string{"msg:3"},
	})
	if len(after) != 1 || after[0].ID != 2 {
		t.Fatalf("seen after opening are skipped: %+v", after)
	}
	after = SelectActivity(candidates, ActivitySelection{
		PersonIDs: []int64{7}, ChannelID: &current, SinceISO: &since,
		Mode: ActivityModeAfterOpen, MaxOpenID: &maxOpen,
	})
	if len(after) != 2 || after[0].ID != 2 || after[1].ID != 3 || len(after[0].Reasons) != 1 {
		t.Fatalf("after opening, oldest first: %+v", after)
	}
	block := PreviewActivity(preview, 1, func(string) string { return "2026-10-20T12:00+02:00" }, func(id int64) string {
		return "visum message show 3"
	})
	if block == nil || block.Total != 2 || block.Remaining != 1 || len(block.Messages) != 1 {
		t.Fatalf("preview block cut: %+v", block)
	}
	if got := TrackingKey(nil, 5); got != "msg:5" {
		t.Fatalf("tracking key: %q", got)
	}
}

func TestCollectionFreshnessReport(t *testing.T) {
	loc, err := LoadLocation("Europe/Paris")
	if err != nil {
		t.Fatal(err)
	}
	fresh := "2026-10-20T09:30:00Z"
	staleAt := "2026-10-20T07:00:00Z"
	report := EvaluateCollectionFreshness([]CollectionPass{
		{Connector: "zeta", FinishedAt: &fresh},
		{Connector: "src1", FinishedAt: &staleAt},
		{Connector: "mu"},
	}, "2026-10-20T10:00:00Z", loc, 60, testTranslator(t))
	if report == nil || len(report.Sources) != 2 {
		t.Fatalf("stale and never-finished: %+v", report)
	}
	if !strings.Contains(report.Warning, "src1") || !strings.Contains(report.Warning, "mu") {
		t.Fatalf("the warning names the sources: %q", report.Warning)
	}
	// A provider that only has chats is read by --teams, so the warning names that.
	chat := EvaluateCollectionFreshness([]CollectionPass{{Connector: "whatsapp", FinishedAt: &staleAt}},
		"2026-10-20T10:00:00Z", loc, 60, testTranslator(t))
	if chat == nil || !strings.Contains(chat.Warning, "collect --teams") {
		t.Fatalf("a chat-only pass needs --teams: %+v", chat)
	}
	both := EvaluateCollectionFreshness([]CollectionPass{
		{Connector: "gmail", FinishedAt: &staleAt},
		{Connector: "m365:teams", FinishedAt: &staleAt},
	}, "2026-10-20T10:00:00Z", loc, 60, testTranslator(t))
	if both == nil || !strings.Contains(both.Warning, "collect --teams") || !strings.Contains(both.Warning, "for mail and calendar") {
		t.Fatalf("both kinds name both commands: %+v", both)
	}
	if got := EvaluateCollectionFreshness([]CollectionPass{{Connector: "zeta", FinishedAt: &fresh}}, "2026-10-20T10:00:00Z", loc, 60, testTranslator(t)); got != nil {
		t.Fatalf("fresh is silent: %+v", got)
	}
	start, err := RecentWindowStart("2026-10-20T10:00:00Z", 7)
	if err != nil || start != "2026-10-13T10:00:00Z" {
		t.Fatalf("recent window: %q %v", start, err)
	}
}

func TestStaleCollectAdviceNamesTheCommandThatRefreshes(t *testing.T) {
	stale := func(connectors ...string) []StaleSource {
		out := make([]StaleSource, 0, len(connectors))
		for _, c := range connectors {
			out = append(out, StaleSource{Connector: c})
		}
		return out
	}
	cases := map[string]struct {
		sources []StaleSource
		key     string
	}{
		"a mail pass":                    {stale("gmail"), "msg.activite.collection_stale"},
		"a chat pass":                    {stale("m365:teams"), "msg.activite.collection_stale_teams"},
		"a provider that only has chats": {stale("whatsapp"), "msg.activite.collection_stale_teams"},
		"both kinds":                     {stale("gmail", "m365:teams"), "msg.activite.collection_stale_both"},
	}
	for name, c := range cases {
		if got := staleCollectAdvice(c.sources); got != c.key {
			t.Error(name, got)
		}
	}
}

func TestFilterRelevantCollectionPassesAndFreshness(t *testing.T) {
	loc, err := LoadLocation("Europe/Paris")
	if err != nil {
		t.Fatal(err)
	}
	staleAt := "2026-10-20T07:00:00Z"
	now := "2026-10-20T10:00:00Z"
	tr := testTranslator(t)

	supportsChats := func(provider string) bool {
		switch provider {
		case "gmail", "imap":
			return false
		case "m365", "whatsapp":
			return true
		default:
			return true
		}
	}

	filtered := FilterRelevantCollectionPasses([]CollectionPass{
		{Connector: "gmail:teams", FinishedAt: &staleAt},
		{Connector: "imap:teams"},
	}, supportsChats)
	if len(filtered) != 0 {
		t.Fatalf("non-chat :teams passes must be dropped, got %+v", filtered)
	}
	if report := EvaluateCollectionFreshness(filtered, now, loc, 60, tr); report != nil {
		t.Fatalf("non-chat :teams passes must not warn, got %+v", report)
	}

	gmailFiltered := FilterRelevantCollectionPasses([]CollectionPass{
		{Connector: "gmail", FinishedAt: &staleAt},
		{Connector: "gmail:teams", FinishedAt: &staleAt},
	}, supportsChats)
	report := EvaluateCollectionFreshness(gmailFiltered, now, loc, 60, tr)
	if report == nil || len(report.Sources) != 1 || report.Sources[0].Connector != "gmail" {
		t.Fatalf("bare gmail must still warn, got %+v", report)
	}

	chatFiltered := FilterRelevantCollectionPasses([]CollectionPass{
		{Connector: "m365:teams", FinishedAt: &staleAt},
		{Connector: "whatsapp:teams", FinishedAt: &staleAt},
		{Connector: "custom:teams", FinishedAt: &staleAt},
	}, supportsChats)
	chatReport := EvaluateCollectionFreshness(chatFiltered, now, loc, 60, tr)
	if chatReport == nil || len(chatReport.Sources) != 3 {
		t.Fatalf("chat and unknown :teams passes must warn, got %+v", chatReport)
	}

	upgraded := FilterRelevantCollectionPasses([]CollectionPass{
		{Connector: "whatsapp", FinishedAt: &staleAt},
		{Connector: "whatsapp:teams", FinishedAt: &staleAt},
		{Connector: "gmessages", FinishedAt: &staleAt},
		{Connector: "gmessages:teams", FinishedAt: &now},
		{Connector: "m365", FinishedAt: &staleAt},
		{Connector: "custom", FinishedAt: &staleAt},
	}, supportsChats)
	upgradedReport := EvaluateCollectionFreshness(upgraded, now, loc, 60, tr)
	if upgradedReport == nil {
		t.Fatal("old passes that are still read must warn")
	}
	var warned []string
	for _, source := range upgradedReport.Sources {
		warned = append(warned, source.Connector)
	}
	if want := []string{"custom", "m365", "whatsapp:teams"}; !slices.Equal(warned, want) {
		t.Fatalf("warned %v, want %v", warned, want)
	}
	alone := []CollectionPass{{Connector: "slack", FinishedAt: &staleAt}}
	for _, supports := range []func(string) bool{nil, supportsChats} {
		if got := FilterRelevantCollectionPasses(alone, supports); len(got) != 1 {
			t.Fatalf("a plain pass without its :teams pass must be kept, got %+v", got)
		}
	}
	collected := []CollectionPass{{Connector: "slack", FinishedAt: &staleAt}, {Connector: "slack:teams", FinishedAt: &now}}
	if report := EvaluateCollectionFreshness(FilterRelevantCollectionPasses(collected, nil), now, loc, 60, tr); report != nil {
		t.Fatalf("an old plain pass beside a fresh :teams pass must not warn, got %+v", report)
	}
	chatsOff := func(string) bool { return false }
	for _, off := range [][]CollectionPass{alone, collected} {
		if got := FilterRelevantCollectionPasses(off, chatsOff); len(got) != 0 {
			t.Fatalf("chats turned off leave nothing to judge, got %+v", got)
		}
	}

	all := []CollectionPass{{Connector: "gmail:teams", FinishedAt: &staleAt}}
	if got := FilterRelevantCollectionPasses(all, nil); len(got) != 1 {
		t.Fatalf("nil supportsChats must keep all passes, got %+v", got)
	}
}

func TestMailReadHelpers(t *testing.T) {
	if normalized, ok := NormalizeMailAddress("  Nadia@Example.Test "); !ok || normalized != "nadia@example.test" {
		t.Fatalf("normalized: %q %v", normalized, ok)
	}
	if _, ok := NormalizeMailAddress("not an address"); ok {
		t.Fatal("an unreadable address is refused")
	}
	if domain, ok := MailDomain("a@sub.example.test"); !ok || domain != "sub.example.test" {
		t.Fatalf("domain: %q %v", domain, ok)
	}
	alerts := DomainAlerts(MailRecipients{To: []string{"a@other.test"}, Cc: []string{"b@example.test"}}, "example.test")
	if len(alerts) != 1 || alerts[0].Role != "to" {
		t.Fatalf("outside the owner domain: %+v", alerts)
	}
	if got := ParseBlocklist("Blocked.Test, x@y.test; z.test"); len(got) != 3 {
		t.Fatalf("blocklist parse: %v", got)
	}
	hits := BlocklistHits(MailRecipients{To: []string{"a@sub.blocked.test", "b@fine.test"}, Bcc: []string{"x@y.test"}}, []string{"@blocked.test", "x@y.test"})
	if len(hits) != 2 {
		t.Fatalf("domain and exact hits: %+v", hits)
	}
	if !AttachmentsToList(true, 0) || AttachmentsToList(true, 1) || AttachmentsToList(false, 0) {
		t.Fatal("the not-listed signal")
	}
	query, err := FTSQuery("renewal; contract 2026")
	if err != nil || query != `"renewal" "contract" "2026"` {
		t.Fatalf("safe query: %q %v", query, err)
	}
	if _, err := FTSQuery("  ;;  "); err == nil {
		t.Fatal("an empty query is refused")
	}
	cid := "img-1"
	if !HasInlineMark(&cid) || HasInlineMark(nil) {
		t.Fatal("the inline mark")
	}
}

func TestFTSQueryAndExcerptCJK(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"税", `"税"`},
		{"项目预算", `"项 目 预 算"`},
		{"飞书API文档", `"飞 书" "API" "文 档"`},
		{"Q3预算", `"Q3" "预 算"`},
		{"renewal; contract 2026", `"renewal" "contract" "2026"`},
	}
	for _, c := range cases {
		got, err := FTSQuery(c.in)
		if err != nil || got != c.want {
			t.Errorf("FTSQuery(%q) = (%q, %v), want (%q, nil)", c.in, got, err, c.want)
		}
	}
	if !MatchesAllFTSWords("项目通知", "请看飞书API文档和预算", "飞书API文档") {
		t.Error("MatchesAllFTSWords mixed query failed")
	}
	if MatchesAllFTSWords("", "rapid飞书文档", "API 飞书") {
		t.Error("MatchesAllFTSWords matched latin substring inside another word")
	}
	if got := MessageSearchExcerpt("请看飞书API文档", "飞书"); got != "请看[飞书]API文档" {
		t.Errorf("MessageSearchExcerpt highlight: got %q", got)
	}
	if got := MessageSearchExcerpt("请看飞书API文档", "api"); got != "请看飞书[API]文档" {
		t.Errorf("MessageSearchExcerpt case-insensitive latin: got %q", got)
	}
	secretVal := "Tr0ub4" + "dor&3"
	secretExcerpt := MessageSearchExcerpt("password: "+secretVal+" 明天讨论项目预算", "项目预算")
	if strings.Contains(secretExcerpt, secretVal) || !strings.Contains(secretExcerpt, SecretMask) || !strings.Contains(secretExcerpt, "[项目预算]") {
		t.Errorf("MessageSearchExcerpt secret masking: got %q", secretExcerpt)
	}
	longBody := strings.Repeat("前", 60) + "项目预算" + strings.Repeat("后", 80)
	windowed := MessageSearchExcerpt(longBody, "项目预算")
	if !strings.HasPrefix(windowed, "…") || !strings.HasSuffix(windowed, "…") || !strings.Contains(windowed, "[项目预算]") {
		t.Errorf("MessageSearchExcerpt windowing: got %q", windowed)
	}
	if got := MessageSearchExcerpt("", "预算"); got != "" {
		t.Errorf("MessageSearchExcerpt empty: got %q", got)
	}
}

func TestSelectActivityEdgeCases(t *testing.T) {
	current := int64(99)
	since := "2026-10-20T08:00:00Z"
	createdAfter := "2026-10-20T09:00:00Z"
	cOld := activityCand(1, "2026-10-20T07:00:00Z")
	cOld.CreatedAt = &createdAfter
	cTieA := activityCand(2, "2026-10-20T10:00:00Z")
	cTieB := activityCand(3, "2026-10-20T10:00:00Z")
	cBad := activityCand(4, "not-a-timestamp")
	candidates := []ActivityCandidate{cOld, cTieA, cTieA, cTieB, cBad}

	preview := SelectActivity(candidates, ActivitySelection{
		PersonIDs: []int64{7}, ChannelID: &current, SinceISO: &since,
	})
	if len(preview) != 2 || preview[0].ID != 3 || preview[1].ID != 2 {
		t.Fatalf("expected default preview mode descending tie-break [3 2], got %+v", preview)
	}

	after := SelectActivity(candidates, ActivitySelection{
		PersonIDs: []int64{7}, ChannelID: &current, SinceISO: &since, Mode: ActivityModeAfterOpen,
	})
	if len(after) != 3 || after[0].ID != 1 || after[1].ID != 2 || after[2].ID != 3 {
		t.Fatalf("expected after-open CreatedAt fallback and ascending tie-break [1 2 3], got %+v", after)
	}
}
