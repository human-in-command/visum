// Pure tests of the writes of a trial database: each is refused before anything is asked, a certain failure, even with
// a valid authorization.
package demo_test

import (
	"context"
	"errors"
	"testing"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/connectors/contracttest"
	"github.com/human-in-command/visum/internal/connectors/demo"
	"github.com/human-in-command/visum/internal/core"
)

func TestWritesRefuseEverything(t *testing.T) {
	tr, err := core.NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	writes := demo.NewWrites(tr)
	chat, err := contracttest.Authorize(core.PreflightActionMessage, "chat-daniel")
	if err != nil {
		t.Fatal(err)
	}
	mail, err := contracttest.Authorize(core.PreflightActionMail, core.WriteOwnerMailRef)
	if err != nil {
		t.Fatal(err)
	}
	reaction, err := contracttest.Authorize(core.PreflightActionReaction, "chat-daniel")
	if err != nil {
		t.Fatal(err)
	}
	for name, call := range map[string]func() (core.WriteReceipt, error){
		"chat": func() (core.WriteReceipt, error) {
			return writes.SendChat(context.Background(), chat, core.ChatMessageWrite{ChatRef: "chat-daniel", Body: "Hi"})
		},
		"owner mail": func() (core.WriteReceipt, error) {
			return writes.SendOwnerMail(context.Background(), mail, core.OwnerMailWrite{Subject: "Re: x", Text: "Hi"})
		},
		"reaction": func() (core.WriteReceipt, error) {
			return writes.React(context.Background(), reaction,
				core.ReactionWrite{ChatRef: "chat-daniel", MessageRef: "m-1", Reaction: "like"})
		},
	} {
		receipt, err := call()
		var failure *core.ConnectorError
		if !errors.As(err, &failure) || failure.Exit() != 4 || failure.Status != 0 {
			t.Fatalf("%s: want a connector failure without a status, got %v", name, err)
		}
		if core.WriteMayHaveLeft(err) {
			t.Errorf("%s: the refusal of a trial database is certain: the reservation must be released", name)
		}
		if failure.Reason != tr.T("msg.demo.nothing_sent") || receipt != (core.WriteReceipt{}) {
			t.Errorf("%s: reason %q, receipt %+v", name, failure.Reason, receipt)
		}
	}
}

// TestConnectorStillDeclaresNoWrite keeps the trial connector itself out of the write port: only Writes writes.
func TestConnectorStillDeclaresNoWrite(t *testing.T) {
	connector, err := demo.Open(connectors.Environment{})
	if err != nil {
		t.Fatal(err)
	}
	if _, writes := connector.(core.ConnectorWrite); writes || connector.Capabilities().CanWrite {
		t.Error("the trial connector must declare and implement no write")
	}
}
