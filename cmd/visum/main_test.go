package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/connectors/router"
	"github.com/human-in-command/visum/internal/core"
)

// call runs one command line on two buffers and returns what it printed, and its exit code.
func call(t *testing.T, argv ...string) (stdout, stderr string, code int) {
	t.Helper()
	t.Setenv("VISUM_LANG", "en")
	var out, errs bytes.Buffer
	code = run(argv, &out, &errs)
	return out.String(), errs.String(), code
}

// closedWriter fails on every write, like a closed pipe.
type closedWriter struct{}

func (closedWriter) Write([]byte) (int, error) { return 0, errors.New("closed") }

func TestScan(t *testing.T) {
	for _, c := range []struct {
		argv []string
		want request
	}{
		{argv: nil, want: request{index: 0}},
		{argv: []string{"--json"}, want: request{index: 1}},
		{argv: []string{"--help"}, want: request{option: "help", index: 0}},
		{argv: []string{"-h"}, want: request{option: "help", index: 0}},
		{argv: []string{"--json", "--version"}, want: request{option: "version", index: 1}},
		{argv: []string{"--version", "--help"}, want: request{option: "version", index: 0}},
		{argv: []string{"--db", "PATH", "--as=owner", "--json", "state", "--json"},
			want: request{command: "state", index: 4}},
		{argv: []string{"--", "--json"}, want: request{command: "--json", index: 1}},
		{argv: []string{"--json", "--", "nope", "--json"}, want: request{command: "nope", index: 2}},
		{argv: []string{"--db"}, want: request{missing: "--db", index: 1}},
		{argv: []string{"--json", "--db"}, want: request{missing: "--db", index: 2}},
	} {
		if got := scan(c.argv); got != c.want {
			t.Errorf("%q: got %+v, want %+v", c.argv, got, c.want)
		}
	}
}

func TestWantsJSON(t *testing.T) {
	for _, c := range []struct {
		argv []string
		want bool
	}{
		{argv: nil, want: false},
		{argv: []string{"nope"}, want: false},
		{argv: []string{"--json"}, want: true},
		{argv: []string{"--json", "nope"}, want: true},
		{argv: []string{"nope", "--json"}, want: true},
		{argv: []string{"--db", "PATH", "nope", "--json"}, want: true},
		{argv: []string{"--json", "--", "nope"}, want: true},
		{argv: []string{"--", "--json"}, want: false},
		{argv: []string{"nope", "--", "--json"}, want: false},
	} {
		if got := wantsJSON(c.argv); got != c.want {
			t.Errorf("%q: got %t, want %t", c.argv, got, c.want)
		}
	}
}

func TestVersion(t *testing.T) {
	for _, argv := range [][]string{
		{"--version"},
		{"--json", "--version"},
		{"--db", "PATH", "--as", "owner", "--version"},
	} {
		stdout, stderr, code := call(t, argv...)
		if code != exitOK || stdout != "visum "+version+"\n" || stderr != "" {
			t.Errorf("%s: exit %d, stdout %q, stderr %q", strings.Join(argv, " "), code, stdout, stderr)
		}
	}
}

func TestHelp(t *testing.T) {
	for _, argv := range [][]string{{"--help"}, {"-h"}, {"--json", "--help"}} {
		stdout, stderr, code := call(t, argv...)
		if code != exitOK || stderr != "" || !strings.HasPrefix(stdout, "usage: visum ") {
			t.Errorf("%s: exit %d, stdout %q, stderr %q", strings.Join(argv, " "), code, stdout, stderr)
		}
	}
}

// An unknown word and a missing command are usage failures, answered here.
func TestUnknownAndMissingCommand(t *testing.T) {
	const missing = "the following arguments are required: <object> [verb]"
	unknown := "argument <object> [verb]: invalid choice: 'nope' (choose from " + commandList() + ")"
	for _, c := range []struct {
		argv   []string
		reason string
	}{
		{argv: []string{"--json", "nope"}, reason: unknown},
		{argv: []string{"nope", "--json"}, reason: unknown},
		{argv: []string{"--json"}, reason: missing},
		{argv: []string{"--json", "--db", "PATH"}, reason: missing},
	} {
		stdout, stderr, code := call(t, c.argv...)
		if code != exitUsage || stderr != "" {
			t.Fatalf("%v: exit %d, stderr %q", c.argv, code, stderr)
		}
		doc := decodeEnvelope(t, stdout)
		if errCode, reason := errorReason(t, doc); errCode != "usage" || reason != c.reason {
			t.Errorf("%v: code %q, reason %q, want %q", c.argv, errCode, reason, c.reason)
		}
	}
	stdout, stderr, code := call(t)
	if code != exitUsage || stdout != "" || !strings.HasPrefix(stderr, "visum: error: "+missing+"\n") {
		t.Errorf("no argument: exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
}

// An external router module is a configuration error (the database is not involved).
func TestExternalRouterModuleIsRefused(t *testing.T) {
	conf := core.NewINI()
	if err := conf.Set("routage", "routeur", "my.module"); err != nil {
		t.Fatal(err)
	}
	_, _, _, err := router.Resolve(conf, nil)
	if err == nil {
		t.Fatal("a router module must be refused")
	}
	tr, terr := core.NewTranslator(core.DefaultLanguage)
	if terr != nil {
		t.Fatal(terr)
	}
	var out, errs bytes.Buffer
	code := writeAppFailure(nativeRead{rt: runtimeConfig{loc: time.UTC, tr: tr}}, "router", err, true, &out, &errs) //nolint:misspell // internal command name
	if code != exitUsage || errs.Len() != 0 {
		t.Fatalf("exit %d, stderr %q", code, errs.String())
	}
	if errCode, _ := errorReason(t, decodeEnvelope(t, out.String())); errCode != "config_invalid" {
		t.Errorf("code %q", errCode)
	}
}

// The failures the Go pre-router answers itself keep the envelope of the Python parser.
func TestUsageErrors(t *testing.T) {
	const fix = "`visum --help`, `visum <object> <verb> --help`"
	for _, c := range []struct {
		name, reason string
		argv         []string
		inJSON       bool
	}{
		{name: "option without its value", argv: []string{"--db"}, reason: "argument --db: expected one argument"},
		{name: "option without its value, json", argv: []string{"--json", "--db"},
			reason: "argument --db: expected one argument", inJSON: true},
		{name: "unknown option", argv: []string{"--bogus"}, reason: "unrecognized arguments: --bogus"},
		{name: "unknown option, json", argv: []string{"--json", "--bogus"},
			reason: "unrecognized arguments: --bogus", inJSON: true},
		{name: "unknown option, json last", argv: []string{"--bogus", "--json"},
			reason: "unrecognized arguments: --bogus", inJSON: true},
		{name: "json after -- is a command word", argv: []string{"--", "--json"},
			reason: "unrecognized arguments: --json"},
	} {
		t.Run(c.name, func(t *testing.T) {
			stdout, stderr, code := call(t, c.argv...)
			if code != exitUsage {
				t.Fatalf("exit %d, want %d", code, exitUsage)
			}
			if !c.inJSON {
				want := "visum: error: " + c.reason + "\n  fix: " + fix + "\n"
				if stdout != "" || stderr != want {
					t.Fatalf("stdout %q, stderr %q, want stderr %q", stdout, stderr, want)
				}
				return
			}
			var got map[string]any
			if err := json.Unmarshal([]byte(stdout), &got); err != nil {
				t.Fatalf("stdout is not JSON: %v", err)
			}
			want := map[string]any{
				"ok":      false,
				"command": nil,
				"error": map[string]any{
					"code":    "usage",
					"exit":    float64(exitUsage),
					"family":  "usage",
					"message": "Invalid arguments or command.",
					"reason":  c.reason,
					"fix":     fix,
				},
			}
			if stderr != "" || !reflect.DeepEqual(got, want) {
				t.Fatalf("stderr %q, stdout:\n%s\nwant: %v", stderr, stdout, want)
			}
		})
	}
}

// The envelope is printed as the Python implementation prints it: one space of indentation per level, the
// angle brackets of the fix left as written. The two answers can be compared byte for byte.
func TestEnvelopeIsPrintedAsPythonPrintsIt(t *testing.T) {
	stdout, stderr, code := call(t, "--json", "--bogus")
	want := "{\n" +
		" \"ok\": false,\n" +
		" \"command\": null,\n" +
		" \"error\": {\n" +
		"  \"code\": \"usage\",\n" +
		"  \"exit\": 2,\n" +
		"  \"family\": \"usage\",\n" +
		"  \"message\": \"Invalid arguments or command.\",\n" +
		"  \"reason\": \"unrecognized arguments: --bogus\",\n" +
		"  \"fix\": \"`visum --help`, `visum <object> <verb> --help`\"\n" +
		" }\n" +
		"}\n"
	if code != exitUsage || stderr != "" || stdout != want {
		t.Errorf("exit %d, stderr %q, stdout:\n%s\nwant:\n%s", code, stderr, stdout, want)
	}
}

func TestEnvelopeKeepsAngleBracketsAsWritten(t *testing.T) {
	stdout, _, code := call(t, "--json", "--bogus<a<b>&c>")
	if code != exitUsage || !strings.Contains(stdout, "\"reason\": \"unrecognized arguments: --bogus<a<b>&c>\"") {
		t.Errorf("exit %d, stdout:\n%s", code, stdout)
	}
	if strings.Contains(stdout, `\u00`) {
		t.Errorf("a character was escaped:\n%s", stdout)
	}
}

func TestAMessageThatCannotBeWrittenIsACrash(t *testing.T) {
	for _, argv := range [][]string{{"--version"}, {"--help"}, {"--bogus"}, {"--json", "--bogus"}} {
		if code := run(argv, closedWriter{}, closedWriter{}); code != exitCrash {
			t.Errorf("%s: exit %d, want %d", strings.Join(argv, " "), code, exitCrash)
		}
	}
}

func TestVersionInjection(t *testing.T) {
	prev := version
	t.Cleanup(func() { version = prev })
	version = "1.2.3-rc.1"
	stdout, stderr, code := call(t, "--version")
	if code != exitOK || stdout != "visum 1.2.3-rc.1\n" || stderr != "" {
		t.Errorf("--version after injection: exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
}
