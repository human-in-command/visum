package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/ipc"
	"github.com/human-in-command/visum/internal/store"
)

func TestSummaryCommandsCarryTheGateWarning(t *testing.T) {
	_, dbPath := settingEnv(t)
	mustCall(t, 0, "--json", "state")
	ctx := context.Background()
	db, err := store.OpenDepot(ctx, dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Tx(ctx, func(ops core.StoreOps) error {
		_, err := ops.Exec(ctx, "INSERT INTO espace (id, slug, nom) VALUES (1,'lab','Lab')")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	const plain = "fixture-client-key"
	if _, err := db.CreateClientKeyWithReach(ctx, "lab-agent", core.HashClientKey(plain), "fixture", core.RoleOwner,
		"titulaire", "2026-01-01T08:00:00Z", []int64{1}, nil); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()

	for _, command := range [][]string{{"welcome"}, {"state"}, {"to-handle"}, {"wakeup", "list"}} {
		argv := append([]string{"--client-key", plain, "--json"}, command...)
		warnings, _ := mustCall(t, 0, argv...)["warnings"].([]any)
		seen := 0
		for _, warning := range warnings {
			if text, _ := warning.(string); strings.Contains(text, "lab-agent") {
				seen++
			}
		}
		if seen != 1 {
			t.Errorf("%v: gate warning seen %d times in %v", command, seen, warnings)
		}
	}
	_, stderr, code := call(t, "--client-key", plain, "to-handle")
	if code != 0 || strings.Count(stderr, "lab-agent") != 1 {
		t.Errorf("text to-handle: exit %d stderr %q", code, stderr)
	}
}

func TestGateWarningsComeFirstAndOnce(t *testing.T) {
	native := nativeRead{gateWarnings: &warnSink{lines: []string{"gate"}}}
	got := withGateWarnings(native, []string{"other", "gate"})
	if !slices.Equal(got, []string{"gate", "other"}) {
		t.Fatalf("%v", got)
	}
}

func TestServedConfigErrorNamesNoPathNorLine(t *testing.T) {
	for name, content := range map[string]string{
		"syntax":   "marker-line-9731\n",
		"timezone": "[general]\nfuseau = Nowhere/marker-line-9731\n",
		"language": "[general]\nlangue = marker-line-9731\n",
	} {
		t.Run(name, func(t *testing.T) {
			dir, _ := settingEnv(t)
			conf := filepath.Join(dir, "visum.ini")
			if err := os.WriteFile(conf, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			t.Setenv("ASSISTANT_CONF", conf)
			t.Setenv("VISUM_LANG", "")
			t.Setenv("ASSISTANT_LANG", "")
			answer := func() string {
				var out, errs bytes.Buffer
				if code := run([]string{"--json", "state"}, &out, &errs); code != exitUsage {
					t.Fatalf("exit %d: %s%s", code, out.String(), errs.String())
				}
				return out.String() + errs.String()
			}
			if local := answer(); !strings.Contains(local, "marker-line-9731") {
				t.Errorf("a local call keeps the detail: %s", local)
			}
			t.Setenv(envServedBySocket, "1")
			served := answer()
			if strings.Contains(served, "marker-line-9731") || strings.Contains(served, dir) ||
				!strings.Contains(served, "config_invalid") {
				t.Errorf("served answer: %s", served)
			}
		})
	}
}

func TestServeLogsTheConfigurationErrorItWithholds(t *testing.T) {
	dir, _ := settingEnv(t)
	conf := filepath.Join(dir, "visum.ini")
	if err := os.WriteFile(conf, []byte("marker-line-9731\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ASSISTANT_CONF", conf)
	var out, errs, log bytes.Buffer
	runner := childRunner{exe: "/bin/false", log: &log}
	runner.run(context.Background(), ipc.Request{Args: []string{"state"}}, &out, &errs)
	if !strings.Contains(log.String(), conf) || strings.Contains(out.String()+errs.String(), conf) {
		t.Errorf("log %q, answer %q %q", log.String(), out.String(), errs.String())
	}
}
