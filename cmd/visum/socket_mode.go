// Client mode of the CLI (#679): with --socket PATH before the command word, or VISUM_SOCKET, a call is not run
// here but forwarded to a `visum serve` on a local Unix socket, which answers with the output and the exit code
// of its own run. The client reads neither the database, nor the configuration, nor any token.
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

// envSocket is the environment variable that selects client mode, as --socket does.
const envSocket = "VISUM_SOCKET"

// The codes of the socket mode, declared in locales/errors.json.
const (
	codeSocketUnavailable = "socket_unavailable"
	codeSocketPathOption  = "socket_path_option"
)

// socketSelection reads the client socket of a call: the global --socket before the command word wins over
// VISUM_SOCKET (fromEnv). rest is argv without the --socket pair, which the server must never see. Pure.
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

// stdinShouldRead decides from the mode of standard input whether the client sends it: a pipe, a file or a
// socket carry data; a terminal or /dev/null (character devices) do not. Pure.
func stdinShouldRead(mode fs.FileMode) bool {
	return mode.IsRegular() || mode&(fs.ModeNamedPipe|fs.ModeSocket) != 0
}

// stdinCommands are the commands that read standard input: `connection` takes the connector settings and the
// pasted sign-in address from it. No other command reads os.Stdin, and none takes `-` as "standard input".
var stdinCommands = []string{"connection"}

// clientReadsStdin decides whether a call sends its standard input: only the commands that consume it do. An
// agent harness often leaves a pipe open that never closes, and reading it would block the client. Pure.
func clientReadsStdin(args []string) bool {
	return slices.Contains(stdinCommands, scan(args).command)
}

// errStdinTooLarge is a standard input above what a request may carry.
var errStdinTooLarge = errors.New("standard input too large")

// readClientStdin reads standard input unless it is a terminal, up to ipc.MaxStdin bytes.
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

// bootstrapTranslator is the translator of a failure that happens before any configuration is read: the
// language of VISUM_LANG or ASSISTANT_LANG (through getenv), English otherwise.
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

// writeBlockFailure writes a failure that ran no command, under any code of the catalogue: the JSON envelope
// on stdout with --json, the two-line form on stderr without. It answers the exit code of the code.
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

// clientFailureReason words a failure of the transport, or a refusal by the server.
func clientFailureReason(tr *core.Translator, path string, err error) string {
	if errors.Is(err, ipc.ErrServer) {
		return tr.T("msg.socket.refused", core.StringParam("detail", err.Error()))
	}
	return tr.T("msg.socket.unavailable", core.StringParam("socket", path), core.StringParam("detail", err.Error()))
}

// runClient forwards one call to the server at path and answers the exit code it answers. args are the
// command line without the program name and without --socket.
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
	if scan(args).command == "client-key" {
		// Owner-side management: the keys gate the socket, a socket client never manages them (#673).
		return writeBlockFailure(args, "usage",
			tr.TOr("msg.client_key.client_mode",
				"client-key cannot run while --socket or VISUM_SOCKET asks for client mode: unset it to manage the keys"),
			stdout, stderr)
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
