package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
)

// call runs one command line on two buffers and returns what it printed, and its exit code. Nothing else is touched.
func call(t *testing.T, argv ...string) (stdout, stderr string, code int) {
	t.Helper()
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
		{argv: nil, want: request{}},
		{argv: []string{"--json"}, want: request{}},
		{argv: []string{"--help"}, want: request{option: "help"}},
		{argv: []string{"-h"}, want: request{option: "help"}},
		{argv: []string{"--json", "--version"}, want: request{option: "version"}},
		{argv: []string{"--version", "--help"}, want: request{option: "version"}},
		{argv: []string{"--db", "PATH", "--as=owner", "--json", "state", "--json"},
			want: request{command: "state"}},
		{argv: []string{"--", "--json"}, want: request{command: "--json"}},
		{argv: []string{"--json", "--", "nope", "--json"}, want: request{command: "nope"}},
		{argv: []string{"--db"}, want: request{}},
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
		if code != exitOK || stdout != "visum 0.22.0rc1\n" || stderr != "" {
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

func TestUsageErrors(t *testing.T) {
	const fix = "`visum --help`, `visum <object> <verb> --help`"
	for _, c := range []struct {
		name, reason string
		argv         []string
		inJSON       bool
	}{
		{name: "no command", reason: "missing command"},
		{name: "option without its value", argv: []string{"--db"}, reason: "missing command"},
		{name: "no command, json", argv: []string{"--json"}, reason: "missing command", inJSON: true},
		{name: "unknown command", argv: []string{"nope"}, reason: "invalid choice: 'nope'"},
		{name: "unknown command, json first", argv: []string{"--json", "nope"}, reason: "invalid choice: 'nope'", inJSON: true},
		{name: "unknown command, json last", argv: []string{"nope", "--json"}, reason: "invalid choice: 'nope'", inJSON: true},
		{name: "unknown option", argv: []string{"--bogus"}, reason: "unrecognized arguments: --bogus"},
		{name: "unknown option, json", argv: []string{"--json", "--bogus"}, reason: "unrecognized arguments: --bogus", inJSON: true},
		{name: "json asked before --", argv: []string{"--json", "--", "nope"}, reason: "invalid choice: 'nope'", inJSON: true},
		{name: "json after -- is a command word", argv: []string{"--", "--json"}, reason: "unrecognized arguments: --json"},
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

// The envelope is printed as the Python implementation prints it: one space of indentation per level, the angle
// brackets of the fix left as written. The two answers can be compared byte for byte.
func TestEnvelopeIsPrintedAsPythonPrintsIt(t *testing.T) {
	stdout, stderr, code := call(t, "--json", "nope")
	want := "{\n" +
		" \"ok\": false,\n" +
		" \"command\": null,\n" +
		" \"error\": {\n" +
		"  \"code\": \"usage\",\n" +
		"  \"exit\": 2,\n" +
		"  \"family\": \"usage\",\n" +
		"  \"message\": \"Invalid arguments or command.\",\n" +
		"  \"reason\": \"invalid choice: 'nope'\",\n" +
		"  \"fix\": \"`visum --help`, `visum <object> <verb> --help`\"\n" +
		" }\n" +
		"}\n"
	if code != exitUsage || stderr != "" || stdout != want {
		t.Errorf("exit %d, stderr %q, stdout:\n%s\nwant:\n%s", code, stderr, stdout, want)
	}
}

func TestEnvelopeKeepsAngleBracketsAsWritten(t *testing.T) {
	stdout, _, code := call(t, "--json", "a<b>&c")
	if code != exitUsage || !strings.Contains(stdout, "\"reason\": \"invalid choice: 'a<b>&c'\"") {
		t.Errorf("exit %d, stdout:\n%s", code, stdout)
	}
	if strings.Contains(stdout, `\u00`) {
		t.Errorf("a character was escaped:\n%s", stdout)
	}
}

func TestAMessageThatCannotBeWrittenIsACrash(t *testing.T) {
	for _, argv := range [][]string{{"--version"}, {"--help"}, {"nope"}, {"--json", "nope"}} {
		if code := run(argv, closedWriter{}, closedWriter{}); code != exitCrash {
			t.Errorf("%s: exit %d, want %d", strings.Join(argv, " "), code, exitCrash)
		}
	}
}
