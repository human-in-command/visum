package main

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/mcp"
)

func TestEachRoleListsExactlyTheToolsItsClassAllows(t *testing.T) {
	for _, role := range core.ClientRoles {
		for _, all := range []bool{false, true} {
			var want []string
			for _, d := range commandTable() {
				if d.mcp != mcpNever && (all || d.mcp == mcpShort) && core.RoleAllows(role, d.gateClass()) {
					want = append(want, d.toolName())
				}
			}
			got := toolNames(mcpToolSpecs(mcpListing{all: all, gated: true, role: role}))
			if !slices.Equal(got, want) {
				t.Errorf("%s, all %v:\n got %q\nwant %q", role, all, got, want)
			}
		}
	}
}

func TestOpenModeAndTheOwnerListEveryTool(t *testing.T) {
	var every []string
	for _, d := range commandTable() {
		if d.mcp != mcpNever {
			every = append(every, d.toolName())
		}
	}
	for _, listing := range []mcpListing{
		{all: true},
		{all: true, gated: true, role: core.RoleOwner},
		{all: true, gated: true, role: core.RoleAdmin},
	} {
		if got := toolNames(mcpToolSpecs(listing)); !slices.Equal(got, every) {
			t.Errorf("%+v: %d tools, want %d", listing, len(got), len(every))
		}
	}
}

func TestAGatedServerWithoutARoleListsNothing(t *testing.T) {
	for _, role := range []string{"", "unknown"} {
		if got := toolNames(mcpToolSpecs(mcpListing{all: true, gated: true, role: role})); len(got) != 0 {
			t.Errorf("role %q lists %q", role, got)
		}
	}
}

// A hidden tool stays callable, so that the gate of the CLI is what refuses it: the list is not the guard.
func TestAReaderListsNoWriteToolAndAHiddenCallReachesTheGate(t *testing.T) {
	var captured [][]string
	runner := newMCPToolRunner("/usr/local/bin/visum", nil, "", "")
	runner.listing = mcpListing{gated: true, role: core.RoleReader}
	runner.execFn = func(_ context.Context, argv []string) ([]byte, []byte, int, error) {
		captured = append(captured, slices.Clone(argv))
		return []byte(`{"ok":false,"error":{"code":"role_refused","exit":3,"family":"guardrail","message":"m","reason":"r"}}`),
			nil, core.ExitGuardrail, nil
	}
	reg, err := buildMCPRegistry(runner)
	if err != nil {
		t.Fatalf("buildMCPRegistry: %v", err)
	}
	input := `{"jsonrpc":"2.0","method":"tools/list","id":1}` + "\n" +
		`{"jsonrpc":"2.0","method":"tools/call","params":{"name":"send","arguments":{"message":12,"text":"hello"}},"id":2}` + "\n"
	var out bytes.Buffer
	srv := mcp.NewServer(reg, strings.NewReader(input), &out, mcp.ServerOptions{})
	if err := srv.Serve(context.Background()); err != nil {
		t.Fatalf("Serve: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 responses, got %q", out.String())
	}

	var list struct {
		Result struct{ Tools []struct{ Name string } }
	}
	if err := json.Unmarshal([]byte(lines[0]), &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Result.Tools) == 0 {
		t.Fatal("a reader lists no tool at all")
	}
	for _, tool := range list.Result.Tools {
		for _, d := range commandTable() {
			if d.toolName() == tool.Name && d.gateClass() != core.ClassRead {
				t.Errorf("a reader lists %s", tool.Name)
			}
		}
	}

	wantArgv := []string{"--json", "send", "--message", "12", "--text", "hello"}
	if len(captured) != 1 || !slices.Equal(captured[0], wantArgv) {
		t.Fatalf("child calls: got %q, want %q", captured, wantArgv)
	}
	if !strings.Contains(lines[1], `"code":"role_refused"`) {
		t.Errorf("hidden call: %s", lines[1])
	}
}

// The key given on the command line reaches the children through their environment, never through their arguments.
func TestTheKeyOfTheServerReachesItsChildren(t *testing.T) {
	environ := []string{envClientKey + "=from-env", "HOME=/h"}
	got := mcpChildEnv(environ, "from-flag")
	if !slices.Contains(got, envClientKey+"=from-flag") || slices.Contains(got, envClientKey+"=from-env") {
		t.Errorf("flag over environment: %q", got)
	}
	if got := mcpChildEnv(environ, ""); !slices.Contains(got, envClientKey+"=from-env") {
		t.Errorf("environment kept: %q", got)
	}
}
