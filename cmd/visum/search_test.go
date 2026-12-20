// Native Go CLI unit tests for `search` (`search "<query>"`, scoped filters, `search state`,
// `search index --dry-run`, `search install --dry-run`, `search --help`): verifies zero
// `pythonDelegate` calls, graceful FTS5 fallback, and offline dry-run planning.
package main

import (
	"bytes"
	"encoding/json"
	"io"
	"path/filepath"
	"strings"
	"testing"
)

func forbidPythonDelegate(t *testing.T) {
	t.Helper()
	prev := pythonDelegate
	pythonDelegate = func(argv []string, _, _ io.Writer) int {
		t.Fatalf("pythonDelegate must never be called for search: %v", argv)
		return exitCrash
	}
	t.Cleanup(func() { pythonDelegate = prev })
}

func TestSearchHelpIsNative(t *testing.T) {
	forbidPythonDelegate(t)
	var out, errBuf bytes.Buffer
	code := runArgs([]string{"search", "--help"}, "visum", &out, &errBuf)
	if code != exitOK {
		t.Fatalf("search --help: exit %d stderr %s", code, errBuf.String())
	}
	if !strings.Contains(out.String(), "usage: visum search") || !strings.Contains(out.String(), "--space") {
		t.Errorf("unexpected help output: %s", out.String())
	}
}

func TestSearchInstallDryRunAndStateAndIndexDryRunAreNative(t *testing.T) {
	forbidPythonDelegate(t)
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)
	t.Setenv("ASSISTANT_CONF", filepath.Join(tmp, "nonexistent.ini"))
	t.Setenv("VISUM_LANG", "en")
	dbPath := filepath.Join(tmp, "search.db")

	// 1. search install --dry-run
	var out, errBuf bytes.Buffer
	code := runArgs([]string{"--db", dbPath, "--json", "search", "install", "--dry-run"}, "visum", &out, &errBuf)
	if code != exitOK {
		t.Fatalf("search install --dry-run: exit %d stdout=%s stderr=%s", code, out.String(), errBuf.String())
	}
	var envInstall struct {
		OK   bool `json:"ok"`
		Data struct {
			DryRun           bool     `json:"dry_run"`
			AlreadyInstalled bool     `json:"already_installed"`
			Plan             []string `json:"plan"`
			State            struct {
				Installed  bool   `json:"installed"`
				RuntimeDir string `json:"runtime_dir"`
				ModelDir   string `json:"model_dir"`
			} `json:"state"`
		} `json:"data"`
	}
	if err := json.Unmarshal(out.Bytes(), &envInstall); err != nil {
		t.Fatalf("decode install dry-run: %v (%s)", err, out.String())
	}
	if !envInstall.OK || !envInstall.Data.DryRun || envInstall.Data.AlreadyInstalled || len(envInstall.Data.Plan) != 3 {
		t.Fatalf("install dry-run payload: %+v", envInstall)
	}
	if envInstall.Data.State.RuntimeDir == "" || envInstall.Data.State.ModelDir == "" {
		t.Errorf("expected runtime_dir and model_dir in state: %+v", envInstall.Data.State)
	}

	// 2. search state
	out.Reset()
	errBuf.Reset()
	code = runArgs([]string{"--db", dbPath, "--json", "search", "state"}, "visum", &out, &errBuf)
	if code != exitOK {
		t.Fatalf("search state: exit %d stdout=%s stderr=%s", code, out.String(), errBuf.String())
	}
	if strings.Contains(out.String(), `"venv"`) {
		t.Errorf("search state must not expose Python venv: %s", out.String())
	}

	// 3. search index --dry-run
	out.Reset()
	errBuf.Reset()
	code = runArgs([]string{"--db", dbPath, "--json", "search", "index", "--dry-run"}, "visum", &out, &errBuf)
	if code != exitOK {
		t.Fatalf("search index --dry-run: exit %d stdout=%s stderr=%s", code, out.String(), errBuf.String())
	}
	if !strings.Contains(out.String(), `"dry_run": true`) {
		t.Errorf("search index --dry-run missing dry_run flag: %s", out.String())
	}

	// 4. Scoped search degrades cleanly to lexical FTS5 without calling Python.
	out.Reset()
	errBuf.Reset()
	code = runArgs([]string{"--db", dbPath, "--json", "search", "dashboard", "--space", "pro", "--tool", "teams"}, "visum", &out, &errBuf)
	if code != exitOK {
		t.Fatalf("scoped search: exit %d stdout=%s stderr=%s", code, out.String(), errBuf.String())
	}
	if !strings.Contains(out.String(), `"semantic": "unavailable"`) {
		t.Errorf("expected graceful lexical fallback: %s", out.String())
	}
}
