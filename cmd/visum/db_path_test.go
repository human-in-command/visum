package main

import (
	"errors"
	"runtime"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

func TestResolveDBPathExplicitOverridesAndMissingProfile(t *testing.T) {
	tr, err := core.NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	conf := core.DefaultINI(core.GoSystem(runtime.GOOS))

	got, err := resolveDBPath(conf, globalOpts{db: "/explicit/one.db"}, tr)
	if err != nil || got != "/explicit/one.db" {
		t.Fatalf("flag db: got %q, %v", got, err)
	}

	t.Setenv("ASSISTANT_DB", "/env/two.db")
	got, err = resolveDBPath(conf, globalOpts{}, tr)
	if err != nil || got != "/env/two.db" {
		t.Fatalf("env db: got %q, %v", got, err)
	}

	t.Setenv("ASSISTANT_DB", "")
	if runtime.GOOS != "windows" {
		t.Setenv("HOME", "")
		_, err = resolveDBPath(conf, globalOpts{}, tr)
		var app *core.AppError
		if !errors.As(err, &app) || app.Exit() != core.ExitUsage {
			t.Fatalf("missing HOME should refuse with usage error, got %v", err)
		}
	}
}
