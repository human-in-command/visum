// Pure test of what a reader key may run (#911): its own wake-up, and no other write.
package main

import (
	"testing"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

func TestAReaderRunsWakeupCloseAndNoOtherWrite(t *testing.T) {
	tr, err := core.NewTranslator("en")
	if err != nil {
		t.Fatalf("translator: %v", err)
	}
	rt := runtimeConfig{tr: tr, prog: "visum"}
	reader := &store.ClientKeyRecord{ID: 4, Label: "watcher", Role: core.RoleReader}
	// the two leaves run on one's own wake-ups start at reading; their verbs then hold a reader to its own
	for _, leaf := range []string{"wakeup close", "checkpoint close"} {
		if err := checkClientKeyRole(rt, reader, leaf); err != nil {
			t.Errorf("%s on its own: %v", leaf, err)
		}
	}
	for _, leaf := range []string{"message qualify", "message confirm", "message claim"} {
		if checkClientKeyRole(rt, reader, leaf) == nil {
			t.Errorf("%s stays refused to a reader", leaf)
		}
	}
}
