package main

import (
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/ipc"
)

func TestServedPathOption(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want string
	}{
		{"none", []string{"person", "show", "ada"}, ""},
		{"global db", []string{"--db", "/x.db", "state"}, "--db"},
		{"db inline", []string{"--db=/x.db", "state"}, "--db"},
		{"socket", []string{"--socket", "/s", "state"}, "--socket"},
		{"file", []string{"send", "--file", "/etc/passwd"}, "--file"},
		{"file inline", []string{"send", "--file=/etc/passwd"}, "--file"},
		{"attach", []string{"mail", "create", "--attach", "/home/x"}, "--attach"},
		{"inline image", []string{"mail", "reply", "--inline", "logo=/x.png"}, "--inline"},
		{"backup dir", []string{"backup", "--dir", "/tmp/b"}, "--dir"},
		{"after double dash", []string{"note", "add", "--", "--file"}, "--file"},
		{"double dash before the command", []string{"--", "state", "--db", "/x.db"}, "--db"},
		{"double dash before the command, inline", []string{"--", "state", "--db=/x.db"}, "--db"},
		{"double dash before the verb", []string{"style", "--", "import", "--file", "/x"}, "--file"},
		{"before double dash it still counts", []string{"note", "--file", "x", "--", "y"}, "--file"},
		{"a longer option is another option", []string{"x", "--file-name", "y", "--dirs"}, ""},
		{"stored path is not opened", []string{"repo", "qualify", "r", "--path", "/srv/r"}, ""},
	}
	for _, c := range cases {
		got, refused := servedPathOption(c.args)
		if got != c.want || refused != (c.want != "") {
			t.Errorf("%s: got %q %v, want %q", c.name, got, refused, c.want)
		}
	}
}

var pathMetavar = regexp.MustCompile(`^(FILE|PATH|DIR|DIRECTORY|FOLDER|ATTACH|NAME=PATH)$`)

// storedOnlyPaths are the options with a path metavar whose value is stored and never opened.
var storedOnlyPaths = []string{"--path"}

func TestServedPathOptionsCoverTheCatalogue(t *testing.T) {
	var catalogue struct {
		Commands map[string]struct {
			Options []struct {
				Flags   []string `json:"flags"`
				Metavar string   `json:"metavar"`
			} `json:"options"`
			Positionals []struct {
				Name string `json:"name"`
			} `json:"positionals"`
		} `json:"commands"`
	}
	if err := json.Unmarshal(helpTextsEmbed, &catalogue); err != nil {
		t.Fatal(err)
	}
	checked := 0
	for command, entry := range catalogue.Commands {
		for _, opt := range entry.Options {
			if !pathMetavar.MatchString(opt.Metavar) {
				continue
			}
			checked++
			for _, flag := range opt.Flags {
				if !slices.Contains(servedPathOptions, flag) && !slices.Contains(storedOnlyPaths, flag) {
					t.Errorf("%s: %s takes a path (%s) and is not refused in socket mode", command, flag, opt.Metavar)
				}
			}
		}
		for _, pos := range entry.Positionals {
			if pathMetavar.MatchString(strings.ToUpper(pos.Name)) {
				t.Errorf("%s: positional %s names a path: socket mode does not cover positionals", command, pos.Name)
			}
		}
	}
	if checked < 10 {
		t.Errorf("only %d path options seen in the catalogue: the check would pass blind", checked)
	}
}

func TestServeIsDeclared(t *testing.T) {
	if _, ok := commands["serve"]; !ok {
		t.Error("serve is not in the command table")
	}
	if _, ok := catalogueEntryFor("serve"); !ok {
		t.Error("serve has no help entry")
	}
}

func TestParseServeArgs(t *testing.T) {
	cases := []struct {
		name   string
		tokens []string
		want   serveArgs
	}{
		{"path", []string{"--socket", "/s"}, serveArgs{socket: "/s"}},
		{"inline", []string{"--socket=/s"}, serveArgs{socket: "/s"}},
		{"none", nil, serveArgs{}},
		{"help", []string{"-h"}, serveArgs{help: true}},
		{"missing value", []string{"--socket"}, serveArgs{missing: true}},
		{"unknown", []string{"--db", "x"}, serveArgs{unknown: []string{"--db", "x"}}},
		{"json is global", []string{"--json", "--socket", "/s"}, serveArgs{socket: "/s"}},
	}
	for _, c := range cases {
		got := parseServeArgs(c.tokens)
		if got.socket != c.want.socket || got.help != c.want.help || got.missing != c.want.missing ||
			!slices.Equal(got.unknown, c.want.unknown) {
			t.Errorf("%s: got %+v, want %+v", c.name, got, c.want)
		}
	}
}

func TestSystemdSocketPassed(t *testing.T) {
	env := func(pairs map[string]string) func(string) string {
		return func(key string) string { return pairs[key] }
	}
	cases := []struct {
		name string
		env  map[string]string
		want bool
	}{
		{"passed", map[string]string{"LISTEN_PID": "42", "LISTEN_FDS": "1"}, true},
		{"another process", map[string]string{"LISTEN_PID": "41", "LISTEN_FDS": "1"}, false},
		{"two sockets", map[string]string{"LISTEN_PID": "42", "LISTEN_FDS": "2"}, false},
		{"no sockets", map[string]string{"LISTEN_PID": "42", "LISTEN_FDS": "0"}, false},
		{"unset", map[string]string{}, false},
		{"not a number", map[string]string{"LISTEN_PID": "x", "LISTEN_FDS": "1"}, false},
	}
	for _, c := range cases {
		if got := systemdSocketPassed(env(c.env), 42); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestChildEnv(t *testing.T) {
	server := []string{
		"HOME=/home/visum", "ASSISTANT_DB=/var/lib/visum/a.db", "VISUM_LANG=en",
		"VISUM_SOCKET=/s", "LISTEN_PID=42", "LISTEN_FDS=1", "LISTEN_FDNAMES=x", "PATH=/usr/bin",
	}
	got := childEnv(server, map[string]string{"VISUM_LANG": "fr", "ASSISTANT_LANG": "fr"})
	want := []string{"HOME=/home/visum", "ASSISTANT_DB=/var/lib/visum/a.db", "PATH=/usr/bin",
		"ASSISTANT_LANG=fr", "VISUM_LANG=fr"}
	if !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	if got := childEnv(server, nil); slices.Contains(got, "VISUM_SOCKET=/s") || !slices.Contains(got, "VISUM_LANG=en") {
		t.Errorf("without overlay: %q", got)
	}
}

func TestAuditLine(t *testing.T) {
	known := ipc.Peer{Known: true, UID: 1001, PID: 4242}
	cases := []struct {
		name string
		peer ipc.Peer
		args []string
		want string
	}{
		{"object and verb", known, []string{"mail", "reply", "--message", "12", "--text", "secret body"}, "uid 1001 pid 4242: mail reply"},
		{"globals first", known, []string{"--json", "--as", "owner", "person", "show", "Ada"}, "uid 1001 pid 4242: person show"},
		{"bare command", known, []string{"send", "--text", "hello"}, "uid 1001 pid 4242: send"},
		{"a positional is not a verb", known, []string{"state", "Ada"}, "uid 1001 pid 4242: state"},
		{"unknown command is not echoed", known, []string{"rm -rf"}, "uid 1001 pid 4242: ?"},
		{"no command", known, nil, "uid 1001 pid 4242: -"},
		{"unknown peer", ipc.Peer{}, []string{"state"}, "uid ?: state"},
	}
	for _, c := range cases {
		if got := auditLine(ipc.Request{Peer: c.peer, Args: c.args}); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

func TestServedChildEnv(t *testing.T) {
	server := []string{"HOME=/home/visum", "VISUM_LANG=en", envServedBySocket + "=1", envServedPeerUID + "=9999"}
	known := ipc.Peer{Known: true, UID: 1001, PID: 42}
	got := servedChildEnv(server, map[string]string{"VISUM_LANG": "fr", envServedPeerUID: "1"}, known)
	// The served mark and the kernel-vouched uid come from the server, not from the overlay or the server env.
	if value := envLookup(got, envServedBySocket); value != "1" {
		t.Errorf("served mark: %q", value)
	}
	if value := envLookup(got, envServedPeerUID); value != "1001" {
		t.Errorf("peer uid: %q, want the kernel's 1001", value)
	}
	if value := envLookup(got, "VISUM_LANG"); value != "fr" {
		t.Errorf("the allow-listed overlay must still win: %q", value)
	}
	unknown := servedChildEnv(server, nil, ipc.Peer{})
	if value := envLookup(unknown, envServedPeerUID); value != "" {
		t.Errorf("an unknown peer writes no uid: %q", value)
	}
}

func TestServedChildEnvClientKey(t *testing.T) {
	server := []string{"HOME=/home/visum", envClientKey + "=server-key"}
	cases := []struct {
		name    string
		overlay map[string]string
		want    []string
	}{
		{"the caller presents none", nil, nil},
		{"the caller presents its own", map[string]string{envClientKey: "caller-key"}, []string{envClientKey + "=caller-key"}},
	}
	for _, c := range cases {
		var got []string
		for _, entry := range servedChildEnv(server, c.overlay, ipc.Peer{}) {
			if strings.HasPrefix(entry, envClientKey+"=") {
				got = append(got, entry)
			}
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}
