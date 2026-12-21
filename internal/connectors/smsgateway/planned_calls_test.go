// Tests of the calls the dry run of a first message shows, without any call.

package smsgateway

import (
	"testing"

	"github.com/human-in-command/visum/internal/connectors/contracttest"
	"github.com/human-in-command/visum/internal/core"
)

func TestPlannedCalls(t *testing.T) {
	c, err := openWithTransport(t, baseSettings(), contracttest.NewTape(), nil)
	if err != nil {
		t.Fatal(err)
	}
	calls, ok := c.PlannedCalls(core.ChatTarget{Name: "Priya", User: "+33612345678", By: "telephone", Phone: "+33612345678"})
	if !ok || len(calls.List) != 1 {
		t.Fatalf("calls %v %v", calls, ok)
	}
	call := calls.List[0].Object
	if path, _ := call.Get("chemin"); path.Text != "/messages" {
		t.Errorf("path %q", path.Text)
	}
	if role, _ := call.Get("role"); role.Text == "" {
		t.Error("no role")
	}
	if target, ok := call.Get("cible"); !ok || target.Text != "+33612345678" {
		t.Errorf("target %v %q", ok, target.Text)
	}
	if _, ok := call.Get("phone"); ok {
		t.Error("unexpected phone key")
	}
	body, ok := call.Get("corps")
	if !ok || body.Kind != core.ValueObject {
		t.Fatalf("body %v %v", ok, body.Kind)
	}
	msg, ok := body.Object.Get("textMessage")
	if !ok || msg.Kind != core.ValueObject {
		t.Fatalf("textMessage %v %v", ok, msg.Kind)
	}
	if text, ok := msg.Object.Get("text"); !ok || text.Text != "..." {
		t.Errorf("textMessage.text %v %q", ok, text.Text)
	}
	if phones, ok := body.Object.Get("phoneNumbers"); !ok || len(phones.List) != 1 || phones.List[0].Text != "+33612345678" {
		t.Errorf("phoneNumbers %v %+v", ok, phones.List)
	}
	if report, ok := body.Object.Get("withDeliveryReport"); !ok || report.Kind != core.ValueBool || !report.Bool {
		t.Errorf("withDeliveryReport %v %+v", ok, report)
	}
	if _, ok := c.PlannedCalls(core.ChatTarget{Name: "Nobody"}); ok {
		t.Error("a target without anything to write to plans no call")
	}
}
