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
	built := BridgeReferenceText(3, 4)
	if ref, err := ReadApprovalReference(&built, tr); err != nil || ref.Thread != 3 || ref.Message != 4 {
		t.Errorf("the reference reads back as its two numbers: %+v %v", ref, err)
	}
	reference := BridgeReferenceText(-1, 4)
	if _, err := ReadApprovalReference(&reference, tr); err == nil {
		t.Error("a negative thread reads as no reference")
	}
}
