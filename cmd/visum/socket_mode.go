// Client mode (#679): the call is forwarded to `visum serve`. The client reads neither the database, nor
// the configuration, nor any token.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/ipc"
)

const envSocket = "VISUM_SOCKET"

// The codes of the socket mode, declared in locales/errors.json.
const (
	codeSocketUnavailable = "socket_unavailable"
	codeSocketPathOption  = "socket_path_option"
)

// rest drops the --socket pair, which the server must never see.
func socketSelection(argv []string, r request, fromEnv string) (string, []string) {
	path := fromEnv
	rest := make([]string, 0, len(argv))
	for i := 0; i < len(argv); i++ {
		if i >= r.index {
			rest = append(rest, argv[i:]...)
			break
		}
		arg := argv[i]
		switch {
		case arg == "--socket" && i+1 < r.index:
			path = argv[i+1]
			i++
		case strings.HasPrefix(arg, "--socket="):
			path = strings.TrimPrefix(arg, "--socket=")
		case (arg == "--db" || arg == "--as" || arg == "--client-key") && i+1 < r.index:
			rest = append(rest, arg, argv[i+1]) // its value is never the --socket option
			i++
		default:
			rest = append(rest, arg)
		}
	}
	return path, rest
}

func stdinShouldRead(mode fs.FileMode) bool {
	return mode.IsRegular() || mode&(fs.ModeNamedPipe|fs.ModeSocket) != 0
}

// Only these read standard input (connector settings, pasted sign-in address): a new reader of
// os.Stdin must be listed here.
var stdinCommands = []string{"connection"}

// An agent harness often leaves a pipe open that never closes: reading it would block the client.
func clientReadsStdin(args []string) bool {
	return slices.Contains(stdinCommands, scan(args).command)
}

var errStdinTooLarge = errors.New("standard input too large")

func readClientStdin(stdin *os.File) ([]byte, error) {
	if stdin == nil {
		return nil, nil
	}
	info, err := stdin.Stat()
	if err != nil {
		return nil, fmt.Errorf("inspect standard input: %w", err)
	}
	if !stdinShouldRead(info.Mode()) {
		return nil, nil
	}
	data, err := io.ReadAll(io.LimitReader(stdin, ipc.MaxStdin+1))
	if err != nil {
		return nil, fmt.Errorf("read standard input: %w", err)
	}
	if len(data) > ipc.MaxStdin {
		return nil, errStdinTooLarge
	}
	return data, nil
}

func bootstrapTranslator(getenv func(string) string, prog0 string) *core.Translator {
	tr, _ := core.NewTranslator(core.DefaultLanguage)
	if lang, err := core.ResolveLanguage(getenv(core.EnvVisumLang), getenv(core.EnvAssistantLang), ""); err == nil {
		if created, cerr := core.NewTranslator(lang); cerr == nil {
			tr = created
		}
	}
	tr.Prog = core.ProgramName(prog0)
	return tr
}

func writeBlockFailure(argv []string, code, reason string, stdout, stderr io.Writer) int {
	block := core.NewErrorBlock(code, reason, nil, nil)
	if wantsJSON(argv) {
		enc := json.NewEncoder(stdout)
		enc.SetEscapeHTML(false)
		enc.SetIndent("", " ")
		return outcome(block.Exit, enc.Encode(envelope{OK: false, Error: block}))
	}
	fix := ""
	if block.Fix != nil {
		fix = *block.Fix
	}
	_, err := io.WriteString(stderr, "visum: error: "+reason+"\n  fix: "+fix+"\n")
	return outcome(block.Exit, err)
}

func clientFailureReason(tr *core.Translator, path string, err error) string {
	if errors.Is(err, ipc.ErrServer) {
		return tr.T("msg.socket.refused", core.StringParam("detail", err.Error()))
	}
	return tr.T("msg.socket.unavailable", core.StringParam("socket", path), core.StringParam("detail", err.Error()))
}

func runClient(path string, args []string, prog0 string, stdin *os.File, stdout, stderr io.Writer) int {
	tr := bootstrapTranslator(os.Getenv, prog0)
	if scan(args).command == "serve" {
		return writeBlockFailure(args, "usage", tr.T("msg.serve.client_mode"), stdout, stderr)
	}
	if scan(args).command == "mcp" {
		return writeBlockFailure(args, "usage",
			tr.TOr("msg.mcp.client_mode", "mcp cannot run while --socket or VISUM_SOCKET asks for client mode: unset it to start the server"),
			stdout, stderr)
	}
	if scan(args).command == "demo" {
		return writeBlockFailure(args, "usage", tr.T("msg.demo.client_mode"), stdout, stderr)
	}
	var input []byte
	var err error
	if clientReadsStdin(args) {
		input, err = readClientStdin(stdin)
	}
	if err != nil {
		reason := tr.T("msg.socket.stdin_read", core.StringParam("detail", err.Error()))
		if errors.Is(err, errStdinTooLarge) {
			reason = tr.T("msg.socket.stdin_too_large", core.StringParam("limit", fmt.Sprint(ipc.MaxStdin)))
		}
		return writeBlockFailure(args, "usage", reason, stdout, stderr)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	req := ipc.Request{Args: args, Stdin: input, Env: ipc.FilterEnv(os.Environ())}
	code, err := ipc.Forward(ctx, path, req, stdout, stderr)
	if err != nil {
		return writeBlockFailure(args, codeSocketUnavailable, clientFailureReason(tr, path, err), stdout, stderr)
	}
	return code
}
