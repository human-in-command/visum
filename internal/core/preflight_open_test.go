package core

import (
	"strings"
	"testing"
	"time"
)

func TestOpensNativelyGuards(t *testing.T) {
	base := OpenFacts{Action: PreflightActionMessage, SourceNative: true, ChatAccountsReadable: true}
	if !OpensNatively(base) {
		t.Fatal("plain chat message on native source should open natively")
	}
	cases := []struct {
		name  string
		facts OpenFacts
		want  bool
	}{
		{"reaction_native", OpenFacts{Action: PreflightActionReaction, SourceNative: true}, true},
		{"empty_action_validation", OpenFacts{Action: ""}, true},
		{"owner_mail_native", OpenFacts{Action: PreflightActionMail}, true},
		{"mail_op_native_source", OpenFacts{Action: PreflightActionMail, MailOperation: MailReply, MailSourceNative: true}, true},
		{"mail_op_non_native_delegated", OpenFacts{Action: PreflightActionMail, MailOperation: MailReply, MailSourceNative: false}, false},
		{"mail_op_wrong_action_native", OpenFacts{Action: PreflightActionMessage, MailOperation: MailReply}, true},
		{"agenda_local_native", OpenFacts{Action: PreflightActionAgenda, SourceNative: false}, true},
		{"agenda_reread_native", OpenFacts{Action: PreflightActionAgenda, AgendaNeedsReread: true, SourceNative: true}, true},
		{"agenda_reread_non_native_delegated", OpenFacts{Action: PreflightActionAgenda, AgendaNeedsReread: true, SourceNative: false}, false},
		{"inline_non_native", OpenFacts{Action: PreflightActionMessage, HasInline: true, SourceNative: false}, false},
		{"inline_native", OpenFacts{Action: PreflightActionMessage, HasInline: true, SourceNative: true}, true},
		{"group_members_non_native", OpenFacts{Action: PreflightActionMessage, NeedsGroupMembers: true, SourceNative: false}, false},
		{"group_members_native", OpenFacts{Action: PreflightActionMessage, NeedsGroupMembers: true, SourceNative: true}, true},
		{"new_chat_unreadable_accounts", OpenFacts{Action: PreflightActionMessage, NewChat: true, ChatAccountsReadable: false}, false},
		{"new_chat_readable_accounts", OpenFacts{Action: PreflightActionMessage, NewChat: true, ChatAccountsReadable: true}, true},
		{"nul_text_delegated", OpenFacts{Action: PreflightActionMessage, Texts: []string{"bad\x00text"}}, false},
		{"invalid_utf8_delegated", OpenFacts{Action: PreflightActionMessage, Texts: []string{"\xff"}}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := OpensNatively(tc.facts); got != tc.want {
				t.Fatalf("OpensNatively(%+v) = %v, want %v", tc.facts, got, tc.want)
			}
		})
	}
}

func TestChannelTypesAndDefaultAction(t *testing.T) {
	if got := DefaultPreflightAction(ChannelMail); got != PreflightActionMail {
		t.Fatalf("mail channel default = %q", got)
	}
	if got := DefaultPreflightAction(ChannelAgenda); got != PreflightActionAgenda {
		t.Fatalf("agenda channel default = %q", got)
	}
	if got := DefaultPreflightAction(ChannelTypeChat1a1); got != PreflightActionMessage {
		t.Fatalf("chat channel default = %q", got)
	}
	if !IsChannelTypeAllowedForAction(PreflightActionMessage, ChannelNotes) {
		t.Fatal("notes should allow message")
	}
	if !IsChannelTypeAllowedForAction(PreflightActionReaction, ChannelTypeGroupChat) {
		t.Fatal("group chat should allow reaction")
	}
	if IsChannelTypeAllowedForAction(PreflightActionMessage, ChannelMail) {
		t.Fatal("mail channel must not allow message action")
	}
	if IsChannelTypeAllowedForAction(PreflightActionReaction, ChannelAgenda) {
		t.Fatal("agenda channel must not allow reaction action")
	}
	if IsChannelTypeAllowedForAction("unknown", ChannelTypeChat1a1) {
		t.Fatal("unknown action must be refused")
	}
}

func TestHotQualificationEnabled(t *testing.T) {
	if HotQualificationEnabled(nil, "pro") {
		t.Fatal("nil config must disable hot qualification")
	}
	conf, err := ParseINI([]byte("[preflight]\njust_in_time_qualification = 1\n[space.perso]\njust_in_time_qualification = 0\n"))
	if err != nil {
		t.Fatalf("parse ini: %v", err)
	}
	if !HotQualificationEnabled(conf, "pro") {
		t.Fatal("global enabled should apply when space has no override")
	}
	if HotQualificationEnabled(conf, "perso") {
		t.Fatal("space override = 0 must disable hot qualification for that space")
	}
	offConf, _ := ParseINI([]byte("[preflight]\njust_in_time_qualification = 0\n[space.pro]\njust_in_time_qualification = yes\n"))
	if !HotQualificationEnabled(offConf, "pro") {
		t.Fatal("space override = yes must enable hot qualification for that space")
	}
	if HotQualificationEnabled(offConf, "") {
		t.Fatal("empty space slug should fall back to global 0")
	}
}

func TestQualificationRefusalEnvelope(t *testing.T) {
	tr, err := NewTranslator(DefaultLanguage)
	if err != nil {
		t.Fatalf("translator: %v", err)
	}
	pid := int64(7)
	req := EvaluateQualification(
		[]PersonCard{{ID: &pid, Slug: "alice-example", Name: "Alice Example", Addresses: []string{"alice@external.example"}}},
		DeclaredTopic{ToFrame: true, FreeText: "New Topic"},
		QualificationContext{OwnerAddresses: []string{"owner@company.example"}, OwnerName: "Bob Owner", SpaceSlug: "work"},
		tr,
	)
	if req == nil {
		t.Fatal("expected qualification request for unqualified recipient and free topic")
	}
	refErr := QualificationRefusalError(req, tr)
	if refErr == nil {
		t.Fatal("expected refusal error")
	}
	if refErr.Exit() != ExitGuardrail {
		t.Fatalf("exit = %d, want %d", refErr.Exit(), ExitGuardrail)
	}
	if refErr.Block().Code != CodeQualificationRequired {
		t.Fatalf("code = %q, want %q", refErr.Block().Code, CodeQualificationRequired)
	}
	env := FailureEnvelope("preflight ouvrir", refErr, time.Date(2026, 10, 20, 10, 0, 0, 0, time.UTC), time.UTC, tr)
	refusal, ok := env.Get("refusal")
	if !ok || refusal.Kind != ValueObject {
		t.Fatal("envelope missing refusal object")
	}
	qual, ok := refusal.Object.Get("qualification_required")
	if !ok || qual.Kind != ValueObject {
		t.Fatal("refusal missing translated qualification_required block")
	}
	if _, ok := qual.Object.Get("people_to_qualify"); !ok {
		t.Fatal("qualification_required missing people_to_qualify")
	}
	if _, ok := qual.Object.Get("topic_to_scope"); !ok {
		t.Fatal("qualification_required missing topic_to_scope")
	}
}

func TestInsertAgreementAlertAndSort(t *testing.T) {
	alerts := []PreflightAlert{
		{Code: "b1", Severity: AlertBlocking, Text: "block"},
		{Code: "a1", Severity: AlertAttention, Text: "warn"},
		{Code: "i1", Severity: AlertInfo, Text: "info"},
	}
	tr, _ := NewTranslator(DefaultLanguage)
	merged := InsertAgreementAlert(alerts, AgreementAlert(nil, tr))
	if len(merged) != 4 || merged[0].Code != "b1" || merged[1].Code != "engagement_accord_requis" || merged[2].Code != "a1" {
		t.Fatalf("unexpected alert order: %+v", merged)
	}
	sorted := SortPreflightAlerts([]PreflightAlert{
		{Code: "i1", Severity: AlertInfo},
		{Code: "b1", Severity: AlertBlocking},
		{Code: "a1", Severity: AlertAttention},
	})
	if sorted[0].Code != "b1" || sorted[1].Code != "a1" || sorted[2].Code != "i1" {
		t.Fatalf("unexpected sorted alerts: %+v", sorted)
	}
}

func TestActivityAndReactionHelpers(t *testing.T) {
	tr, _ := NewTranslator(DefaultLanguage)
	preview := &ActivityPreview{
		Total: 4, Remaining: 1,
		Messages: []ActivityPreviewItem{
			{ID: 12, Channel: "Inbox", ChannelID: 5, ChannelType: ChannelMail, WhenLocal: "2026-10-20T10:00+00:00",
				Author: "Alice", Reasons: []string{ActivityReasonSamePerson}, Command: "visum message show 12", Excerpt: "Hello"},
		},
	}
	alertText := ActivityAlertText(preview, tr)
	if !strings.Contains(alertText, "#12") || !strings.Contains(alertText, "visum message show 12") {
		t.Fatalf("unexpected activity alert text: %q", alertText)
	}
	val := ActivityPreviewValue(preview)
	if val.Kind != ValueObject {
		t.Fatal("expected object value for activity preview")
	}
	if _, ok := val.Object.Get("reste"); !ok {
		t.Fatal("expected reste key when Remaining > 0")
	}
	reac := OwnerReactionsText([]OwnerReaction{{MessageID: 5, Reaction: "like", At: "2026-10-20T06:00:00Z"}}, time.UTC, tr)
	if !strings.Contains(reac, "like") || !strings.Contains(reac, "#5") {
		t.Fatalf("unexpected reaction text: %q", reac)
	}
	imgLine := MessageImagesLine([]int64{41, 42}, tr)
	if !strings.Contains(imgLine, "41") || !strings.Contains(imgLine, "42") {
		t.Fatalf("unexpected images line: %q", imgLine)
	}
}

func TestPreflightModeAndChatRenderHelpers(t *testing.T) {
	tr, _ := NewTranslator(DefaultLanguage)
	ruleID, mandateID := int64(2), int64(1)
	mode := SendMode{
		Send: SendAuto, Mark: MarkMarquee, RuleID: &ruleID, MandateID: &mandateID,
		Explanation: []string{"rule 2"},
	}
	rawMode := PreflightModeValue(mode)
	encoded, err := PythonJSON(rawMode)
	if err != nil {
		t.Fatalf("encode mode: %v", err)
	}
	parsed, ok := ParsePreflightMode(encoded)
	if !ok || parsed.Send != SendAuto || parsed.Mark != MarkMarquee {
		t.Fatalf("round-trip ParsePreflightMode failed: %+v ok=%v", parsed, ok)
	}
	outMode := PreflightOutputModeValue(mode, NullValue(), PreflightActionMessage, tr)
	if v, ok := outMode.Object.Get("texte_marque"); !ok || v.Text != DefaultMarkText {
		t.Fatalf("expected default mark text, got %+v", v)
	}
	cid := int64(9)
	pair := NewChatPairRender("Alice", true, &cid, []int64{10}, nil, tr)
	if v, ok := pair.Object.Get("chat_existant"); !ok || !v.Bool { //nolint:misspell // internal key shared with Python
		t.Fatalf("expected existing pair chat render, got %+v", pair)
	}
	group := NewChatGroupRender(&cid, "Sync", GroupTargets{
		Targets: []ChatTarget{{PersonID: 2, Name: "Alice", User: "alice@example.com", By: "mail"}},
	}, []KnownGroupRef{{ChannelID: 3, Title: "Team"}}, "", tr)
	if v, ok := group.Object.Get("discussion_a_plusieurs"); !ok || !v.Bool {
		t.Fatalf("expected group chat render, got %+v", group)
	}
}
