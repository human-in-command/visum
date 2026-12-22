package core

import (
	"errors"
	"strings"
	"testing"
)

// bridgeObject builds a bridge answer object from key and value pairs.
func bridgeObject(fields ...Field) Value { return ObjectValue(NewOrderedObject(fields...)) }

func TestBridgeApprovalMessageReadsTheThreadWhenTheChannelIsNull(t *testing.T) {
	msg := BridgeApprovalMessage(bridgeObject(
		Field{Key: "channel", Value: NullValue()}, Field{Key: "thread_id", Value: IntValue(10)},
		Field{Key: "author", Value: bridgeObject(Field{Key: "handle", Value: StringValue("owner")})},
		Field{Key: "content", Value: StringValue("ok")}, Field{Key: "created_at", Value: StringValue("2026-10-20T09:00:00Z")}))
	if msg == nil || msg.Channel != nil || msg.ThreadID == nil || *msg.ThreadID != "10" || msg.Author != "owner" ||
		msg.Content != "ok" || msg.CreatedAt != "2026-10-20T09:00:00Z" {
		t.Fatalf("unexpected reading: %+v", msg)
	}
	if BridgeApprovalMessage(NullValue()) != nil {
		t.Error("a bridge that answers no object holds no message")
	}
}

func TestBridgeApprovalCheckRefusesWhatDoesNotCount(t *testing.T) {
	tr := approvalTestTranslator(t)
	cases := []struct {
		name string
		msg  Value
		code string
	}{
		{"absent message", NullValue(), CodeApprovalUnverified},
		{"another channel", bridgeObject(Field{Key: "channel", Value: StringValue("99")},
			Field{Key: "author", Value: StringValue("owner")}), CodeApprovalUnverified},
		{"wrong author", bridgeObject(Field{Key: "channel", Value: IntValue(10)},
			Field{Key: "author", Value: StringValue("agent")}), CodeWrongAuthor},
		{"author without handle", bridgeObject(Field{Key: "author", Value: bridgeObject()}), CodeWrongAuthor},
	}
	for _, c := range cases {
		check := VerifyBridgeApproval(BridgeApprovalMessage(c.msg), "10", "owner")
		err := BridgeApprovalRefusal(check, 10, 42, "owner", tr)
		if err == nil {
			t.Fatalf("%s: must be refused", c.name)
		}
		code, _ := firstRefusal(t, err)
		if code != c.code {
			t.Errorf("%s: code %q, want %q", c.name, code, c.code)
		}
	}
	ok := VerifyBridgeApproval(BridgeApprovalMessage(bridgeObject(Field{Key: "author", Value: StringValue(" OWNER ")})),
		"10", "owner")
	if BridgeApprovalRefusal(ok, 10, 42, "owner", tr) != nil {
		t.Error("the owner's own message must count")
	}
	unconfigured := VerifyBridgeApproval(BridgeApprovalMessage(bridgeObject(Field{Key: "author", Value: StringValue("")})),
		"10", "")
	if BridgeApprovalRefusal(unconfigured, 10, 42, "", tr) == nil {
		t.Error("an author that is not configured verifies nobody")
	}
}

func TestBridgeWrongAuthorFixCitesTheThread(t *testing.T) {
	tr := approvalTestTranslator(t)
	check := VerifyBridgeApproval(BridgeApprovalMessage(bridgeObject(Field{Key: "channel", Value: IntValue(10)},
		Field{Key: "author", Value: StringValue("agent")})), "10", "owner")
	err := BridgeApprovalRefusal(check, 10, 42, "owner", tr)
	var refusals *RefusalsError
	if !errors.As(err, &refusals) || len(refusals.Refusals) != 1 {
		t.Fatalf("expected one refusal, got %v", err)
	}
	refusal := refusals.Refusals[0]
	if refusal.Code != CodeWrongAuthor || refusal.Fix == nil {
		t.Fatalf("unexpected refusal: %+v", refusal)
	}
	if !strings.Contains(*refusal.Fix, `"thread N msg M"`) || strings.Contains(*refusal.Fix, "notes <id>") {
		t.Errorf("bridge fix: %q", *refusal.Fix)
	}
	if got := refusals.Block().Fix; got == nil || !strings.Contains(*got, "thread N msg M") {
		t.Errorf("the error block carries the bridge fix: %+v", got)
	}
	missing := VerifyBridgeApproval(BridgeApprovalMessage(NullValue()), "10", "owner")
	if err := BridgeApprovalRefusal(missing, 10, 42, "owner", tr); err != nil {
		var other *RefusalsError
		if errors.As(err, &other) && other.Refusals[0].Fix != nil {
			t.Errorf("a missing message keeps the catalogue fix: %q", *other.Refusals[0].Fix)
		}
	}
}

func TestBridgeReadRefusalOnlyAnswersADeniedReading(t *testing.T) {
	tr := approvalTestTranslator(t)
	denied := &AppError{Code: codeBridgeFailed, Reason: "  Permission DENIED by the room  "}
	refusal := BridgeReadRefusal(denied, 10, tr)
	if refusal == nil {
		t.Fatal("a denied reading is a refusal")
	}
	code, reason := firstRefusal(t, refusal)
	if code != CodeApprovalUnverifiable || ExitCode(code) != 3 || !strings.Contains(reason, "Permission DENIED by the room") {
		t.Errorf("unexpected refusal %q: %s", code, reason)
	}
	if BridgeReadRefusal(&AppError{Code: codeBridgeFailed, Reason: "bridge returned ok=false"}, 10, tr) != nil {
		t.Error("another bridge failure stays an external error")
	}
	if BridgeReadRefusal(&AppError{Code: "config_invalid", Reason: "access denied"}, 10, tr) != nil {
		t.Error("a configuration error is never a refusal of the reading")
	}
	if BridgeReadRefusal(errors.New("refused"), 10, tr) != nil {
		t.Error("a failure that is not the bridge's stays as it stands")
	}
	long := BridgeReadRefusal(&AppError{Code: codeBridgeFailed, Reason: "refused " + strings.Repeat("x", 400)}, 10, tr)
	if _, text := firstRefusal(t, long); strings.Count(text, "x") != 192 {
		t.Errorf("the detail is cut at 200 characters: %d", strings.Count(text, "x"))
	}
}

func TestOutsideOwnerThreadWarningAndReference(t *testing.T) {
	tr := approvalTestTranslator(t)
	if _, outside := OutsideOwnerThreadWarning(10, "10", tr); outside {
		t.Error("the owner's thread is no warning")
	}
	warning, outside := OutsideOwnerThreadWarning(11, "10", tr)
	if !outside || !strings.Contains(warning, "11") || !strings.Contains(warning, "10") {
		t.Errorf("unexpected warning %q", warning)
	}
	built := BridgeReferenceText(3, 4, tr)
	if built != "thread 3 msg 4" {
		t.Errorf("the English reference: %q", built)
	}
	if ref, err := ReadApprovalReference(&built, tr); err != nil || ref.Thread != 3 || ref.Message != 4 {
		t.Errorf("the reference reads back as its two numbers: %+v %v", ref, err)
	}
	fr, err := NewTranslator("fr")
	if err != nil {
		t.Fatal(err)
	}
	if got := BridgeReferenceText(12, 4, fr); got != "fil 12 msg 4" { //nolint:misspell // French label
		t.Errorf("the French reference: %q", got)
	}
	reference := BridgeReferenceText(-1, 4, tr)
	if _, err := ReadApprovalReference(&reference, tr); err == nil {
		t.Error("a negative thread reads as no reference")
	}
}
