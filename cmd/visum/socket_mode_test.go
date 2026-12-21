package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"slices"
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/ipc"
)

func TestSocketSelection(t *testing.T) {
	cases := []struct {
		name     string
		argv     []string
		env      string
		wantPath string
		wantRest []string
	}{
		{"none", []string{"state"}, "", "", []string{"state"}},
		{"env only", []string{"state"}, "/e.sock", "/e.sock", []string{"state"}},
		{"option", []string{"--socket", "/o.sock", "state"}, "", "/o.sock", []string{"state"}},
		{"option beats env", []string{"--socket", "/o.sock", "state"}, "/e.sock", "/o.sock", []string{"state"}},
		{"inline form", []string{"--socket=/o.sock", "--json", "state"}, "", "/o.sock", []string{"--json", "state"}},
		{"other globals kept", []string{"--as", "owner", "--socket", "/o.sock", "--json", "person", "show"}, "",
			"/o.sock", []string{"--as", "owner", "--json", "person", "show"}},
		{"value of --as is not the option", []string{"--as", "--socket", "state"}, "", "", []string{"--as", "--socket", "state"}},
		{"after the command it is the command's own", []string{"serve", "--socket", "/s.sock"}, "",
			"", []string{"serve", "--socket", "/s.sock"}},
	}
	for _, c := range cases {
		path, rest := socketSelection(c.argv, scan(c.argv), c.env)
		if path != c.wantPath || !slices.Equal(rest, c.wantRest) {
			t.Errorf("%s: got %q %q, want %q %q", c.name, path, rest, c.wantPath, c.wantRest)
		}
	}
}

func TestScanReadsTheSocketOption(t *testing.T) {
	if r := scan([]string{"--socket", "/s", "state"}); r.command != "state" || r.index != 2 || r.missing != "" {
		t.Errorf("got %+v", r)
	}
	if r := scan([]string{"--socket=/s", "state"}); r.command != "state" || r.index != 1 {
		t.Errorf("got %+v", r)
	}
	if r := scan([]string{"--socket"}); r.missing != "--socket" {
		t.Errorf("got %+v", r)
	}
}

func TestStdinShouldRead(t *testing.T) {
	cases := map[string]struct {
		mode fs.FileMode
		want bool
	}{
		"regular file": {0o644, true},
		"pipe":         {fs.ModeNamedPipe | 0o600, true},
		"socket":       {fs.ModeSocket | 0o600, true},
		"terminal":     {fs.ModeDevice | fs.ModeCharDevice | 0o620, false},
		"dev null":     {fs.ModeDevice | fs.ModeCharDevice | 0o666, false},
		"directory":    {fs.ModeDir | 0o755, false},
	}
	for name, c := range cases {
		if got := stdinShouldRead(c.mode); got != c.want {
			t.Errorf("%s: got %v, want %v", name, got, c.want)
		}
	}
}

func TestClientFailureReasonAndCodes(t *testing.T) {
	tr, err := core.NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	down := clientFailureReason(tr, "/run/visum.sock", errors.New("connection refused"))
	if !strings.Contains(down, "/run/visum.sock") || !strings.Contains(down, "connection refused") {
		t.Errorf("unavailable: %q", down)
	}
	refused := clientFailureReason(tr, "/s", errors.Join(ipc.ErrServer, errors.New("bad")))
	if strings.Contains(refused, "cannot reach") || !strings.Contains(refused, "did not run") {
		t.Errorf("refused: %q", refused)
	}
	fr, err := core.NewTranslator("fr")
	if err != nil {
		t.Fatal(err)
	}
	if clientFailureReason(fr, "/s", errors.New("x")) == down {
		t.Error("the French text is the English one")
	}
}

func TestWriteBlockFailure(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := writeBlockFailure([]string{"--json", "state"}, codeSocketUnavailable, "no server", &stdout, &stderr)
	if code != 4 || stderr.Len() != 0 {
		t.Fatalf("json: exit %d, stderr %q", code, stderr.String())
	}
	var got struct {
		OK      bool    `json:"ok"`
		Command *string `json:"command"`
		Error   struct {
			Code   string `json:"code"`
			Exit   int    `json:"exit"`
			Family string `json:"family"`
			Reason string `json:"reason"`
		} `json:"error"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.OK || got.Command != nil || got.Error.Code != "socket_unavailable" || got.Error.Exit != 4 ||
		got.Error.Family != "external" || got.Error.Reason != "no server" {
		t.Errorf("envelope: %+v", got)
	}
	stdout.Reset()
	code = writeBlockFailure([]string{"state"}, codeSocketPathOption, "no files", &stdout, &stderr)
	if code != 2 || stdout.Len() != 0 || !strings.HasPrefix(stderr.String(), "visum: error: no files\n  fix: ") {
		t.Errorf("text: exit %d, stderr %q", code, stderr.String())
	}
}

func TestClientReadsStdin(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want bool
	}{
		{"connection", []string{"connection", "--settings"}, true},
		{"connection after globals", []string{"--json", "--as", "owner", "connection", "sign-in"}, true},
		{"another command", []string{"send", "--text", "hello"}, false},
		{"a value named connection", []string{"person", "show", "connection"}, false},
		{"no command", nil, false},
	}
	for _, c := range cases {
		if got := clientReadsStdin(c.args); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestSocketSelectionForwardsTheClientKey(t *testing.T) {
	argv := []string{"--json", "--client-key", "vk_key", "--client-key=vk_other", "state"}
	r := scan(argv)
	path, rest := socketSelection(argv, r, "")
	if path != "" {
		t.Errorf("no socket was asked for: %q", path)
	}
	want := []string{"--json", "--client-key", "vk_key", "--client-key=vk_other", "state"}
	if !slices.Equal(rest, want) {
		t.Errorf("the client key must reach the server: got %q, want %q", rest, want)
	}
}

func TestRunClientRefusesClientKey(t *testing.T) {
	var out, errOut bytes.Buffer
	code := runClient("/nonexistent.sock", []string{"client-key", "list"}, "visum", nil, &out, &errOut)
	if code != exitUsage {
		t.Errorf("exit code: got %d, want %d", code, exitUsage)
	}
	if text := errOut.String(); !strings.Contains(text, "client-key") {
		t.Errorf("the refusal names the command: %q", text)
	}
}
