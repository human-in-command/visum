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
	found := false
	for _, key := range []string{"phone", "cible"} {
		if v, ok := call.Get(key); ok && v.Text == "33612345678@s.whatsapp.net" {
			found = true
		}
	}
	if !found {
		t.Errorf("target not shown: %v", call.Keys())
	}
	if _, ok := c.PlannedCalls(core.ChatTarget{Name: "Nobody"}); ok {
		t.Error("a target without anything to write to plans no call")
	}
}
