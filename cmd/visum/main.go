// Command visum is the Go entry point of the Visum CLI.
//
// Strangler Fig pre-router (ADR 0002): the global options --version and --help are answered here, the
// commands setting, demo, state, wakeup list, checkpoint list, to-handle, welcome, rule/follow,
// style/learning, person/topic/case/group reads, the governance reads (approval, mode, mandate,
// auto, phase, preflight, proposal, register, candidates, delivery, report), the message/context/
// channel/exchanges reads, the message confirm and sender writes, the attachment list and read
// writes, the reading seen write, search, the local agenda reads, the brief views and the
// routing/repo reads run natively in Go, and every
// other command line is handed unchanged to the Python
// implementation (exec on Unix, a subprocess on Windows). VISUM_FORCE_PYTHON=1 hands even the
// native commands to Python. A collection pass holds the shared update locks before anything runs.
package main

import (
	"encoding/json"
	"io"
	"os"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

// version is the one of the Python package, which this binary is released with (pyproject.toml),
// or injected at build time via -ldflags "-X main.version=...".
var version = "0.22.0rc1"

// The exit codes of the CLI contract, and the one of a message that could not be written.
const (
	exitOK       = 0
	exitCrash    = 1
	exitUsage    = 2
	exitExternal = 4
)

const helpText = `usage: visum [--json] <object> <verb> [options]

Personal assistant CLI for the owner (agent interface).

Global options, read before the command:
  --version    print the version and exit
  -h, --help   show this help and exit
  --json       answer in JSON: a failed call then writes its error envelope to stdout
  --db PATH    path to the SQLite database
  --as WHO     actor for the audit history

This binary answers --version and --help itself, runs the setting, demo, state, connection, wakeup list,
checkpoint list, to-handle, welcome, rule/follow, style/learning, person/topic/case/group reads,
the governance reads (approval list, mode show/matrix, mandate list/suggestions, auto state, phase
show, preflight list/show, proposal list/show, register show/summary, candidates, delivery
uncertain, report deliveries --reading), the message/context/channel/exchanges reads, the message
confirm and sender writes, the attachment list and read writes, the reading seen write, search,
the local agenda reads, the brief views (--today, --meeting), the routing/repo reads and the react guards and dry-run
natively, and hands every other command to the Python implementation.
`

// envelope is the JSON answer of a failed call that ran no command. The field order is the one the Python
// implementation prints.
type envelope struct {
	OK      bool            `json:"ok"`
	Command *string         `json:"command"` // null: a failed call ran no command
	Error   core.ErrorBlock `json:"error"`
}

// delegateFunc hands one whole command line to the Python implementation and answers its exit code.
type delegateFunc func(argv []string, stdout, stderr io.Writer) int

// pythonDelegate is the hand-over of an unported command (tests replace it with a stand-in).
var pythonDelegate delegateFunc = delegateToPython

// request is what a command line asks for, read the way the Python parser reads it up to the command word.
type request struct {
	option  string // "help" or "version": a global option that answers by itself ends the reading
	command string // the first word that is neither a global option nor the value of one; "" when there is none
	index   int    // index of command in argv, len(argv) when there is none
	missing string // "--db" or "--as" whose value is absent, before any command
}

// scan reads argv, without the program name, up to the command word. Pure.
func scan(argv []string) request {
	r := request{index: len(argv)}
	for i := 0; i < len(argv); i++ {
		arg := argv[i]
		if arg == "--json" {
			continue // wantsJSON reads it on the whole command line, after the command too
		}
		switch arg {
		case "--help", "-h":
			r.option = "help"
			r.index = i
			return r
		case "--version":
			r.option = "version"
			r.index = i
			return r
		case "--db", "--as":
			if i+1 >= len(argv) {
				r.missing = arg
				r.index = len(argv)
				return r
			}
			i++ // the value of the option is never the command
		case "--":
			// Everything after -- is positional: the next word is the command, whatever it looks like.
			if i+1 < len(argv) {
				r.command = argv[i+1]
				r.index = i + 1
			}
			return r
		default:
			if strings.HasPrefix(arg, "--db=") || strings.HasPrefix(arg, "--as=") {
				continue
			}
			r.command = arg
			r.index = i
			return r
		}
	}
	return r
}

// wantsJSON reports whether --json stands before any --, wherever it stands, as json_demande does in Python.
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

// usageReason says what is wrong with a call that ran no command, in the vocabulary of the Python parser.
func usageReason(r request) string {
	switch {
	case r.missing != "":
		return "argument " + r.missing + ": expected one argument"
	case r.command == "":
		return "missing command"
	case strings.HasPrefix(r.command, "-"):
		return "unrecognized arguments: " + r.command
	default:
		return "invalid choice: '" + r.command + "'"
	}
}

// writeUsage writes a usage failure: the JSON envelope on stdout with --json, the two-line form on stderr
// without. command is the public command name, or nil when no command ran.
func writeUsage(argv []string, command *string, reason string, stdout, stderr io.Writer) int {
	block := core.NewErrorBlock("usage", reason, nil, nil)
	if wantsJSON(argv) {
		enc := json.NewEncoder(stdout)
		enc.SetEscapeHTML(false)
		enc.SetIndent("", " ")
		return outcome(exitUsage, enc.Encode(envelope{OK: false, Command: command, Error: block}))
	}
	fix := ""
	if block.Fix != nil {
		fix = *block.Fix
	}
	_, err := io.WriteString(stderr, "visum: error: "+reason+"\n  fix: "+fix+"\n")
	return outcome(exitUsage, err)
}

// stringPointer is the command of a usage envelope.
func stringPointer(s string) *string { return &s }

// run answers one command line and returns its exit code.
func run(argv []string, stdout, stderr io.Writer) int {
	return runArgs(argv, "visum", stdout, stderr)
}

// runArgs is run with the program name as invoked, for the {prog} of the texts.
func runArgs(argv []string, prog0 string, stdout, stderr io.Writer) int {
	if os.Getenv("VISUM_FORCE_PYTHON") == "1" {
		return pythonDelegate(argv, stdout, stderr)
	}
	r := scan(argv)
	switch r.option {
	case "version":
		_, err := io.WriteString(stdout, "visum "+version+"\n")
		return outcome(exitOK, err)
	case "help":
		_, err := io.WriteString(stdout, helpText)
		return outcome(exitOK, err)
	}
	if r.missing != "" {
		return writeUsage(argv, nil, usageReason(r), stdout, stderr)
	}
	if r.command == "" || !strings.HasPrefix(r.command, "-") {
		switch r.command {
		case "setting":
			return runSetting(argv, r, prog0, stdout, stderr)
		case "demo":
			return runDemo(argv, r, prog0, stdout, stderr)
		case "state":
			return runState(argv, r, prog0, stdout, stderr)
		case "wakeup":
			return runWakeup(argv, r, prog0, stdout, stderr)
		case "checkpoint":
			return runCheckpoint(argv, r, prog0, stdout, stderr)
		case "to-handle":
			return runToHandle(argv, r, prog0, stdout, stderr)
		case "welcome":
			return runWelcome(argv, r, prog0, stdout, stderr)
		case "rule":
			return runRule(argv, r, prog0, stdout, stderr)
		case "follow":
			return runFollow(argv, r, prog0, stdout, stderr)
		case "style":
			return runStyle(argv, r, prog0, stdout, stderr)
		case "learning":
			return runLearning(argv, r, prog0, stdout, stderr)
		case "person":
			return runPerson(argv, r, prog0, stdout, stderr)
		case "note":
			return runNote(argv, r, prog0, stdout, stderr)
		case "log":
			return runLog(argv, r, prog0, stdout, stderr)
		case "link":
			return runLink(argv, r, prog0, stdout, stderr)
		case "topic":
			return runTopic(argv, r, prog0, stdout, stderr)
		case "case":
			return runCase(argv, r, prog0, stdout, stderr)
		case "group":
			return runGroupAnswers(argv, r, prog0, stdout, stderr)
		case "approval":
			return runApproval(argv, r, prog0, stdout, stderr)
		case "mode":
			return runMode(argv, r, prog0, stdout, stderr)
		case "mandate":
			return runMandate(argv, r, prog0, stdout, stderr)
		case "auto":
			return runAuto(argv, r, prog0, stdout, stderr)
		case "phase":
			return runPhase(argv, r, prog0, stdout, stderr)
		case "preflight":
			return runPreflight(argv, r, prog0, stdout, stderr)
		case "proposal":
			return runProposal(argv, r, prog0, stdout, stderr)
		case "propose":
			return runBare(argv, r, prog0, stdout, stderr, proposeDecl())
		case "react":
			return runBare(argv, r, prog0, stdout, stderr, reactDecl())
		case "send":
			return runBare(argv, r, prog0, stdout, stderr, sendDecl())
		case "register":
			return runRegister(argv, r, prog0, stdout, stderr)
		case "candidates":
			return runCandidates(argv, r, prog0, stdout, stderr)
		case "delivery":
			return runDelivery(argv, r, prog0, stdout, stderr)
		case "report":
			return runReport(argv, r, prog0, stdout, stderr)
		case "message":
			return runMessage(argv, r, prog0, stdout, stderr)
		case "attachment":
			return runAttachment(argv, r, prog0, stdout, stderr)
		case "reading":
			return runReading(argv, r, prog0, stdout, stderr)
		case "context":
			return runContext(argv, r, prog0, stdout, stderr)
		case "channel":
			return runChannel(argv, r, prog0, stdout, stderr)
		case "exchanges":
			return runExchanges(argv, r, prog0, stdout, stderr)
		case "mail":
			return runMail(argv, r, prog0, stdout, stderr)
		case "search":
			return runSearch(argv, r, prog0, stdout, stderr)
		case "agenda":
			return runAgenda(argv, r, prog0, stdout, stderr)
		case "brief":
			return runBrief(argv, r, prog0, stdout, stderr)
		case "route":
			return runRoute(argv, r, prog0, stdout, stderr)
		case "routing":
			return runRouting(argv, r, prog0, stdout, stderr)
		case "repo":
			return runRepo(argv, r, prog0, stdout, stderr)
		case "backup":
			return runBackup(argv, r, prog0, stdout, stderr)
		case "connection":
			return runConnection(argv, r, prog0, stdout, stderr)
		case "collect":
			return runCollect(argv, r, prog0, stdout, stderr)
		case "collection":
			return runCollection(argv, r, prog0, stdout, stderr)
		case "watch":
			return runWatch(argv, r, prog0, stdout, stderr)
		}
		// No command, or a command this binary does not port: Python answers, unchanged.
		return pythonDelegate(argv, stdout, stderr)
	}
	return writeUsage(argv, nil, usageReason(r), stdout, stderr)
}

// outcome is the exit code of the call: the one it earned, unless its message could not be written.
func outcome(code int, err error) int {
	if err != nil {
		return exitCrash
	}
	return code
}

func main() {
	held := holdUpdateLock(os.Args[1:])
	code := runArgs(os.Args[1:], os.Args[0], os.Stdout, os.Stderr)
	releaseUpdateLock(held)
	os.Exit(code)
}
