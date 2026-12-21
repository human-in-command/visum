// Pure unit tests for missing connector capability refusals in cmd/visum. No SQLite database is opened.

package main

import (
	"bytes"
	"errors"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/connectors/demo"
	"github.com/human-in-command/visum/internal/core"
)

func pureCapabilityNative(t *testing.T) nativeRead {
	t.Helper()
	tr, err := core.NewTranslator(core.LangEnglish)
	if err != nil {
		t.Fatal(err)
	}
	return nativeRead{now: time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC), rt: runtimeConfig{loc: time.UTC, tr: tr}}
}

func assertUnsupportedEnvelope(t *testing.T, stdout, stderr string, code int, wantReason string) {
	t.Helper()
	if code != core.ExitGuardrail || stderr != "" {
		t.Fatalf("exit=%d stderr=%q stdout=%s, want exit %d", code, stderr, stdout, core.ExitGuardrail)
	}
	doc := decodeEnvelope(t, stdout)
	errCode, reason := errorReason(t, doc)
	if errCode != core.CodeUnsupportedCapability || reason != wantReason {
		t.Fatalf("code=%q reason=%q, want %q / %q", errCode, reason, core.CodeUnsupportedCapability, wantReason)
	}
	errObj, _ := doc["error"].(map[string]any)
	if errObj["family"] != "guardrail" || errObj["fix"] == nil || errObj["fix"] == "" {
		t.Fatalf("unexpected error object: %+v", errObj)
	}
}

func TestMailAndReactCapabilityFailuresUseUnsupportedCapability(t *testing.T) {
	native := pureCapabilityNative(t)

	var out, errs bytes.Buffer
	code := mailCapabilityFailure(native, "mail search", "m365", "chercher_mails", true, &out, &errs) //nolint:misspell // catalogue key
	assertUnsupportedEnvelope(t, out.String(), errs.String(), code, "connector “m365” does not support mail search")

	out.Reset()
	errs.Reset()
	code = reactCapabilityFailure(native, "react", "whatsapp", true, &out, &errs)
	assertUnsupportedEnvelope(t, out.String(), errs.String(), code, "connector “whatsapp” does not support reactions")
}

func TestConnectionProbeAndAgendaLocalCapabilityRefusals(t *testing.T) {
	native := pureCapabilityNative(t)

	var out, errs bytes.Buffer
	code := connectionProbeMissingFailure(native, "connection", "m365", true, &out, &errs)
	assertUnsupportedEnvelope(t, out.String(), errs.String(), code, "connector “m365” does not support account connection")

	out.Reset()
	errs.Reset()
	call := &agendaCall{native: native, internal: "agenda list", wantJSON: true, stdout: &out, stderr: &errs}
	_, code, ok := call.readWithoutCapability(nil, core.AgendaEvent{})
	if ok {
		t.Fatal("expected readWithoutCapability to refuse when row is nil")
	}
	assertUnsupportedEnvelope(t, out.String(), errs.String(), code, "connector “demo” does not support this operation")
}

func TestStubAndAgendaRefusalsUseUnsupportedCapability(t *testing.T) {
	native := pureCapabilityNative(t)
	stub := nonMailStubConnector{provider: "whatsapp", tr: native.rt.tr}

	for _, err := range []error{
		capabilityMissingError(native.rt.tr, "whatsapp", "voie_piece"), //nolint:misspell // catalogue key
		stub.unsupportedErr(),
		agendaCalendarRefusal(native, stub),
	} {
		var failure core.Failure
		if !errors.As(err, &failure) {
			t.Fatalf("expected core.Failure, got %T", err)
		}
		if block := failure.Block(); block.Code != core.CodeUnsupportedCapability || failure.Exit() != core.ExitGuardrail {
			t.Fatalf("code=%q exit=%d, want %q exit %d", block.Code, failure.Exit(), core.CodeUnsupportedCapability, core.ExitGuardrail)
		}
	}
	if got := agendaCalendarRefusal(native, stub).Error(); got != "connector “whatsapp” does not support this operation" {
		t.Fatalf("agendaCalendarRefusal reason = %q", got)
	}
	if got := capabilityMissingError(native.rt.tr, demo.Name, "connexion").Error(); got != "connector “demo” does not support account connection" { //nolint:misspell // catalogue key
		t.Fatalf("capabilityMissingError reason = %q", got)
	}
}

func TestSourceUnavailableAppErrorAndRereadFailureText(t *testing.T) {
	for _, code := range []string{"compte_inconnu", core.CodeExternal, core.CodeUnsupportedCapability} { //nolint:misspell // internal error code
		err := &core.AppError{Code: code, Reason: "connector “m365” does not support mail search"}
		if !isSourceUnavailableAppError(err) {
			t.Errorf("isSourceUnavailableAppError(%q) = false, want true", code)
		}
		if got := rereadOpenFailureText(err); got != err.Reason {
			t.Errorf("rereadOpenFailureText(%q) = %q, want %q", code, got, err.Reason)
		}
	}
	usageErr := &core.AppError{Code: core.CodeConfigInvalid, Reason: "bad config"}
	if isSourceUnavailableAppError(usageErr) {
		t.Error("isSourceUnavailableAppError(config_invalid) = true, want false")
	}
	if got := rereadOpenFailureText(usageErr); got != "ErreurUsage" {
		t.Errorf("rereadOpenFailureText(config_invalid) = %q, want ErreurUsage", got)
	}
}
