// Command visum is the Go entry point of the Visum CLI.
//
// The global options --version and --help are answered here, then the command word chooses its
// native implementation; a missing or unknown command is a usage failure. A collection pass holds
// the shared update locks before anything runs.
package main

import (
	"encoding/json"
	"io"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

// version carries no release number in the source: the release build injects the tag's own
// with -ldflags "-X main.version=...", and a plain source build falls back to a development
// value so --version still answers something.
var version = "0.0.0-dev"

// The exit codes of the CLI contract, and the one of a message that could not be written.
const (
	exitOK    = 0
	exitCrash = 1
	exitUsage = 2
)

const helpText = `usage: visum [--json] <object> <verb> [options]

Personal assistant CLI for the owner (agent interface).

Global options, read before the command:
  --version    print the version and exit
  -h, --help   show this help and exit
  --json       answer in JSON: a failed call then writes its error envelope to stdout
  --db PATH    path to the SQLite database
  --as WHO     actor for the audit history
  --client-key KEY  client key required when access_mode is protected (or set VISUM_CLIENT_KEY)
  --socket PATH  forward the call to a Visum server on this local socket (or set VISUM_SOCKET)

Help of one command: visum <object> --help, visum <object> <verb> --help
`

// envelope is the JSON answer of a failed call that ran no command. The field order is the one the CLI
// prints.
type envelope struct {
	OK      bool            `json:"ok"`
	Command *string         `json:"command"` // null: a failed call ran no command
	Error   core.ErrorBlock `json:"error"`
}

// request is what a command line asks for, read the way the Python parser reads it up to the command word.
type request struct {
	option  string // "help" or "version": a global option that answers by itself ends the reading
	command string // the first word that is neither a global option nor the value of one; "" when there is none
	index   int    // index of command in argv, len(argv) when there is none
	missing string // "--db", "--as", "--client-key" or "--socket" whose value is absent, before any command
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
		case "--db", "--as", "--client-key", "--socket":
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
			if strings.HasPrefix(arg, "--db=") || strings.HasPrefix(arg, "--as=") ||
				strings.HasPrefix(arg, "--client-key=") || strings.HasPrefix(arg, "--socket=") {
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

// commandList is every command word, in alphabetical order.
func commandList() string {
	return strings.Join(slices.Sorted(maps.Keys(commands)), ", ")
}

// usageReason says what is wrong with a call that ran no command, in the vocabulary of the Python parser.
func usageReason(r request) string {
	switch {
	case r.missing != "":
		return "argument " + r.missing + ": expected one argument"
	case r.command == "":
		return "the following arguments are required: <object> [verb]"
	case strings.HasPrefix(r.command, "-"):
		return "unrecognized arguments: " + r.command
	default:
		return "argument <object> [verb]: invalid choice: '" + r.command + "' (choose from " +
			strings.Join(slices.Sorted(maps.Keys(commands)), ", ") + ")"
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
	r := scan(argv)
	switch r.option {
	case "version":
		_, err := io.WriteString(stdout, "visum "+version+"\n")
		return outcome(exitOK, err)
	case "help":
		_, err := io.WriteString(stdout, helpText+"\nObjects:\n  "+wrapText(commandList(), "  ", helpWidth-2)+"\n")
		return outcome(exitOK, err)
	}
	if r.missing != "" {
		return writeUsage(argv, nil, usageReason(r), stdout, stderr)
	}
	if handler, known := commands[r.command]; known {
		return handler(argv, r, prog0, stdout, stderr)
	}
	return writeUsage(argv, nil, usageReason(r), stdout, stderr)
}

// commandFunc answers one command word.
type commandFunc func(argv []string, req request, prog0 string, stdout, stderr io.Writer) int

// bare is the handler of a command with no verb.
func bare(decl func() verbDecl) commandFunc {
	return func(argv []string, req request, prog0 string, stdout, stderr io.Writer) int {
		return runBare(argv, req, prog0, stdout, stderr, decl())
	}
}

// commands is every command word of the CLI. It is filled at init time: some handlers reach the
// usage failure, which lists this table.
var commands map[string]commandFunc

func init() {
	commands = map[string]commandFunc{
		"setting":    runSetting,
		"space":      runSpace,
		"demo":       runDemo,
		"state":      runState,
		"wakeup":     runWakeup,
		"checkpoint": runCheckpoint,
		"to-handle":  runToHandle,
		"welcome":    runWelcome,
		"health":     runHealth,
		"help":       runHelp,
		"rule":       runRule,
		"follow":     runFollow,
		"style":      runStyle,
		"learning":   runLearning,
		"person":     runPerson,
		"note":       runNote,
		"log":        runLog,
		"link":       runLink,
		"topic":      runTopic,
		"case":       runCase,
		"group":      runGroupAnswers,
		"approval":   runApproval,
		"mode":       runMode,
		"mandate":    runMandate,
		"auto":       runAuto,
		"phase":      runPhase,
		"preflight":  runPreflight,
		"proposal":   runProposal,
		"propose":    bare(proposeDecl),
		"react":      bare(reactDecl),
		"send":       bare(sendDecl),
		"register":   runRegister,
		"candidates": runCandidates,
		"delivery":   runDelivery,
		"report":     runReport,
		"message":    runMessage,
		"attachment": runAttachment,
		"reading":    runReading,
		"context":    runContext,
		"channel":    runChannel,
		"exchanges":  runExchanges,
		"mail":       runMail,
		"search":     runSearch,
		"agenda":     runAgenda,
		"brief":      runBrief,
		"route":      runRoute,
		"routing":    runRouting,
		"repo":       runRepo,
		"backup":     runBackup,
		"connection": runConnection,
		"collect":    runCollect,
		"collection": runCollection,
		"watch":      runWatch,
		"serve":      runServe,
		"mcp":        runMCP,
		"client-key": runClientKey,
	}
}

// outcome is the exit code of the call: the one it earned, unless its message could not be written.
func outcome(code int, err error) int {
	if err != nil {
		return exitCrash
	}
	return code
}

func main() {
	argv := os.Args[1:]
	if r := scan(argv); r.option == "" && r.missing == "" {
		if socket, rest := socketSelection(argv, r, os.Getenv(envSocket)); socket != "" {
			os.Exit(runClient(socket, rest, os.Args[0], os.Stdin, os.Stdout, os.Stderr))
		}
	}
	held := holdUpdateLock(os.Args[1:])
	code := runArgs(os.Args[1:], os.Args[0], os.Stdout, os.Stderr)
	releaseUpdateLock(held)
	os.Exit(code)
}
