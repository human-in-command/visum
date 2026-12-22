package imap

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/connectors/contracttest"
	"github.com/human-in-command/visum/internal/core"
)

func markingAdapter(t *testing.T, srv *fakeMailServer) core.ConnectorMarks {
	t.Helper()
	tr, err := core.NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	settings, err := json.Marshal(baseIMAPSettings("brouillon"))
	if err != nil {
		t.Fatal(err)
	}
	factory := NewFactory(WithDialer(srv.dial), WithTLSConfig(srv.tlsConfigFor), WithTimeout(3*time.Second))
	connector, err := factory(connectors.Environment{Config: contracttest.NoConfig{}, Clock: contracttest.Clock{},
		Secrets: contracttest.Secrets{Name: string(settings)}, Translator: tr})
	if err != nil {
		t.Fatal(err)
	}
	marks, ok := connector.(core.ConnectorMarks)
	if !ok {
		t.Fatal("IMAP marks")
	}
	return marks
}

func markAuthorization(t *testing.T, ref string) core.WriteAuthorization {
	t.Helper()
	tr, err := core.NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	authorization, err := core.AuthorizeMark(1, Name, ref, tr)
	if err != nil {
		t.Fatal(err)
	}
	return authorization
}

func TestSetMarkRefusesWithoutAnAuthorizationOfActionMark(t *testing.T) {
	srv := seedFakeServer(t)
	marks := markingAdapter(t, srv)
	mail, err := contracttest.Authorize(core.PreflightActionMail, "INBOX:10")
	if err != nil {
		t.Fatal(err)
	}
	for name, authorization := range map[string]core.WriteAuthorization{
		"none": {}, "other action": mail, "other mail": markAuthorization(t, "INBOX:11"),
	} {
		_, err := marks.SetMark(context.Background(), authorization,
			core.MarkWrite{MessageRef: "INBOX:10", Kind: core.MarkFlag})
		var refusal *core.RefusalsError
		if !errors.As(err, &refusal) || refusal.Exit() != core.ExitGuardrail {
			t.Errorf("%s: %v", name, err)
		}
	}
	if srv.connCount() != 0 {
		t.Errorf("a refused mark opened %d connections", srv.connCount())
	}
}

func TestSetMarkStoresOnlyWhenTheFlagDiffers(t *testing.T) {
	srv := seedFakeServer(t)
	marks := markingAdapter(t, srv)
	for _, step := range []struct {
		clear, already bool
	}{{false, false}, {false, true}, {true, false}, {true, true}} {
		receipt, err := marks.SetMark(context.Background(), markAuthorization(t, "INBOX:10"),
			core.MarkWrite{MessageRef: "INBOX:10", Kind: core.MarkFlag, Clear: step.clear})
		if err != nil || receipt.Already != step.already {
			t.Fatalf("%+v: %+v %v", step, receipt, err)
		}
	}
	want := []string{`10 +FLAGS.SILENT (\Flagged)`, `10 -FLAGS.SILENT (\Flagged)`}
	srv.mu.Lock()
	defer srv.mu.Unlock()
	if !slices.Equal(srv.stores, want) {
		t.Errorf("stores %q", srv.stores)
	}
}

func TestSetMarkACutStoreIsUncertain(t *testing.T) {
	srv := seedFakeServer(t)
	srv.dropStore = true
	_, err := markingAdapter(t, srv).SetMark(context.Background(), markAuthorization(t, "INBOX:10"),
		core.MarkWrite{MessageRef: "INBOX:10", Kind: core.MarkFlag})
	if !core.WriteMayHaveLeft(err) {
		t.Errorf("got %v", err)
	}
}
