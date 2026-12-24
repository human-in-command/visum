package main

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

func TestTextModeWritesDropTerminalControls(t *testing.T) {
	tr, err := core.NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	const hostile = "a\x1b[2J\x1b]0;title\x07\r\u009bKb"
	for name, write := range map[string]func(stdout, stderr *bytes.Buffer){
		"error": func(stdout, stderr *bytes.Buffer) {
			writeFailure("x", &core.AppError{Code: "usage", Reason: hostile}, time.Now(), time.UTC, tr, false, stdout, stderr)
		},
		"refusal": func(stdout, stderr *bytes.Buffer) {
			writeFailure("x", core.NewRefusals(core.Refusal{Code: core.CodeApprovalUnverified, Reason: hostile}),
				time.Now(), time.UTC, tr, false, stdout, stderr)
		},
		"warning": func(stdout, stderr *bytes.Buffer) {
			writeSuccess("x", core.StringValue("ok"), []string{hostile}, time.Now(), time.UTC, tr, "en", false, stdout, stderr)
		},
		"screen": func(stdout, stderr *bytes.Buffer) {
			writeScreenLines(nativeRead{}, []string{hostile}, hostile, stdout, stderr)
		},
	} {
		var stdout, stderr bytes.Buffer
		write(&stdout, &stderr)
		text := stdout.String() + stderr.String()
		if !strings.Contains(text, "ab") || strings.ContainsAny(text, "\x1b\x07\r\u009b") {
			t.Errorf("%s: %q", name, text)
		}
	}
}
