// Command visum is the Go entry point of the Visum CLI.
//
// This first step of the migration (ADR 0002) answers the global options only: the version, the help, and the usage
// error of a missing or unknown command, in the envelope of the Python implementation. It implements no command yet:
// the installed launcher still runs Python.
package main

import (
	"encoding/json"
	"io"
	"os"
	"strings"
)

// version is the one of the Python package, which this binary is released with (pyproject.toml).
const version = "0.22.0rc1"

// The exit codes of the CLI contract, and the one of a message that could not be written.
const (
	exitOK    = 0
	exitUsage = 2
	exitCrash = 1
)

// usageMessage and usageFix quote the `usage` entry of the public catalogue (assistant/erreurs.py): a published
// message or fix is never reworded.
const (
	usageMessage = "Invalid arguments or command."
	usageFix     = "`visum --help`, `visum <object> <verb> --help`"
)

const helpText = `usage: visum [--json] <object> <verb> [options]

Personal assistant CLI for the owner (agent interface).

Global options, read before the command:
  --version    print the version and exit
  -h, --help   show this help and exit
  --json       answer in JSON: a failed call then writes its error envelope to stdout
  --db PATH    path to the SQLite database
  --as WHO     actor for the audit history

This build implements no command yet: every command still comes from the Python implementation.
`

// envelope is the JSON answer of a failed call. The field order is the one the Python implementation prints.
type envelope struct {
	OK      bool       `json:"ok"`
	Command *string    `json:"command"` // null: a failed call ran no command
	Error   errorBlock `json:"error"`
}

// errorBlock is the `error` object of the envelope.
type errorBlock struct {
	Code    string `json:"code"`
	Exit    int    `json:"exit"`
	Family  string `json:"family"`
	Message string `json:"message"`
	Reason  string `json:"reason"`
	Fix     string `json:"fix"`
}

// usageEnvelope is the failure of a call that ran no command: only its reason changes.
func usageEnvelope(reason string) envelope {
	return envelope{
		OK: false,
		Error: errorBlock{
			Code:    "usage",
			Exit:    exitUsage,
			Family:  "usage",
			Message: usageMessage,
			Reason:  reason,
			Fix:     usageFix,
		},
	}
}

// request is what a command line asks for, read the way the Python parser reads it: the global options come first,
// then the command word and its own arguments.
type request struct {
	option  string // "help" or "version": a global option that answers by itself ends the reading
	command string // the first word that is neither a global option nor the value of one; "" when there is none
}

// scan reads argv, without the program name, up to the command word. Pure.
func scan(argv []string) request {
	var r request
	for i := 0; i < len(argv); i++ {
		arg := argv[i]
		if arg == "--json" {
			continue // wantsJSON reads it on the whole command line, after the command too
		}
		switch arg {
		case "--help", "-h":
			r.option = "help"
			return r
		case "--version":
			r.option = "version"
			return r
		case "--db", "--as":
			i++ // the value of the option is never the command
		case "--":
			// Everything after -- is positional: the next word is the command, whatever it looks like.
			if i+1 < len(argv) {
				r.command = argv[i+1]
			}
			return r
		default:
			if strings.HasPrefix(arg, "--db=") || strings.HasPrefix(arg, "--as=") {
				continue
			}
			r.command = arg
			return r
		}
	}
	return r
}

// wantsJSON reports whether --json comes before any --, wherever it stands. Like json_demande in the Python
// implementation, the request for JSON is read on the whole command line: the flag is also accepted after the
// command.
func wantsJSON(argv []string) bool {
	for _, arg := range argv {
		switch arg {
		case "--":
			return false
		case "--json":
			return true
		}
	}
	return false
}

// usageReason says what is wrong with the call, in the vocabulary of the Python parser.
func usageReason(r request) string {
	switch {
	case r.command == "":
		return "missing command"
	case strings.HasPrefix(r.command, "-"):
		return "unrecognized arguments: " + r.command
	default:
		return "invalid choice: '" + r.command + "'"
	}
}

// run answers one command line and returns its exit code. It reads nothing but argv, and writes only to the two
// streams it is given.
func run(argv []string, stdout, stderr io.Writer) int {
	r := scan(argv)
	switch r.option {
	case "version":
		_, err := io.WriteString(stdout, "visum "+version+"\n")
		return outcome(exitOK, err)
	case "help":
		_, err := io.WriteString(stdout, helpText)
		return outcome(exitOK, err)
	}
	reason := usageReason(r)
	if wantsJSON(argv) {
		// As in Python: with --json, the failure of a call is an envelope on stdout, and nothing on stderr.
		enc := json.NewEncoder(stdout)
		enc.SetEscapeHTML(false) // the < and > of the fix stay as written
		enc.SetIndent("", " ")   // json.dumps(..., indent=1): one space per level
		return outcome(exitUsage, enc.Encode(usageEnvelope(reason)))
	}
	_, err := io.WriteString(stderr, "visum: error: "+reason+"\n  fix: "+usageFix+"\n")
	return outcome(exitUsage, err)
}

// outcome is the exit code of the call: the one it earned, unless its message could not be written.
func outcome(code int, err error) int {
	if err != nil {
		return exitCrash
	}
	return code
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}
