// Command visum is the Go entry point of the Visum CLI.
// A collection pass holds the shared update locks before anything runs.
package main

import (
	"encoding/json"
	"io"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// The release build injects the tag with -ldflags "-X main.version=..."; a source build keeps this fallback.
var version = "0.0.0-dev"

// The exit codes of the CLI contract, and the one of a message that could not be written.
const (
	exitOK    = 0
	exitCrash = 1
	exitUsage = 2
)

// The field order is the one the CLI prints.
type envelope struct {
	OK      bool            `json:"ok"`
	Command *string         `json:"command"` // null: a failed call ran no command
	Error   core.ErrorBlock `json:"error"`
}

type request struct {
	option  string
	command string
	index   int // index of command in argv, len(argv) when there is none
	missing string
}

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

func commandList() string {
	return strings.Join(slices.Sorted(maps.Keys(commands)), ", ")
}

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

func writeUsage(argv []string, command *string, reason string, stdout, stderr io.Writer) int {
	return writeUsageWithFix(argv, command, reason, "", stdout, stderr)
}

// writeUsageWithFix writes a usage error whose fix line is the caller's, for the
// unknown verbs that have a known better command (#1326).
func writeUsageWithFix(argv []string, command *string, reason, fix string, stdout, stderr io.Writer) int {
	block := core.NewErrorBlock("usage", reason, nil, nil)
	if fix != "" {
		block.Fix = stringPointer(fix)
	}
	if wantsJSON(argv) {
		enc := json.NewEncoder(stdout)
		enc.SetEscapeHTML(false)
		enc.SetIndent("", " ")
		return outcome(exitUsage, enc.Encode(envelope{OK: false, Command: command, Error: block}))
	}
	shown := ""
	if block.Fix != nil {
		shown = *block.Fix
	}
	err := writeScreenText(stderr, "visum: error: "+reason+"\n  fix: "+shown+"\n")
	return outcome(exitUsage, err)
}

func stringPointer(s string) *string { return &s }

func run(argv []string, stdout, stderr io.Writer) int {
	return runArgs(argv, "visum", stdout, stderr)
}

func runArgs(argv []string, prog0 string, stdout, stderr io.Writer) int {
	r := scan(argv)
	switch r.option {
	case "version":
		_, err := io.WriteString(stdout, "visum "+version+"\n")
		return outcome(exitOK, err)
	case "help":
		_, err := io.WriteString(stdout, mainHelp(helpTranslator()))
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

type commandFunc func(argv []string, req request, prog0 string, stdout, stderr io.Writer) int

func bare(decl func() verbDecl) commandFunc {
	return func(argv []string, req request, prog0 string, stdout, stderr io.Writer) int {
		return runBare(argv, req, prog0, stdout, stderr, decl())
	}
}

// Filled at init time: some handlers reach the usage failure, which lists this map.
var commands map[string]commandFunc

func init() { commands = commandsFrom(commandTable()) }

func outcome(code int, err error) int {
	if err != nil {
		return exitCrash
	}
	return code
}

func main() {
	argv := os.Args[1:]
	if os.Getenv(core.DevBuildOpenEnv) != "1" {
		store.GuardDevBuild(version)
	}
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
