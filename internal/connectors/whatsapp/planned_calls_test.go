// Tests of the calls the dry run of a first message shows, without any call.

package whatsapp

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
	if path, _ := call.Get("chemin"); path.Text != "/send/message" {
		t.Errorf("path %q", path.Text)
	}
	if role, _ := call.Get("role"); role.Text == "" {
		t.Error("no role")
	}
	if phone, ok := call.Get("phone"); !ok || phone.Text != "33612345678@s.whatsapp.net" {
		t.Errorf("phone %v %q", ok, phone.Text)
	}
	if _, ok := call.Get("cible"); ok {
		t.Error("unexpected cible key")
	}
	if _, ok := c.PlannedCalls(core.ChatTarget{Name: "Nobody"}); ok {
		t.Error("a target without anything to write to plans no call")
	}
}
