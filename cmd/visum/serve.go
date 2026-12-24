// `visum serve` (#679) runs each request of the Unix socket in a child process, so that the agent's OS
// user never needs read access to the database or the tokens.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/ipc"
)

const systemdFirstFD = 3

type serveArgs struct {
	socket  string
	help    bool
	missing bool // --socket stood with no value
	unknown []string
}

func parseServeArgs(tokens []string) serveArgs {
	var parsed serveArgs
	for i := 0; i < len(tokens); i++ {
		token := tokens[i]
		switch {
		case token == "-h" || token == "--help":
			parsed.help = true
			return parsed
		case token == "--json":
		case token == "--socket":
			if i+1 >= len(tokens) {
				parsed.missing = true
				return parsed
			}
			parsed.socket = tokens[i+1]
			i++
		case strings.HasPrefix(token, "--socket="):
			parsed.socket = strings.TrimPrefix(token, "--socket=")
		default:
			parsed.unknown = append(parsed.unknown, token)
		}
	}
	return parsed
}

func systemdSocketPassed(getenv func(string) string, pid int) bool {
	return getenv("LISTEN_PID") == strconv.Itoa(pid) && getenv("LISTEN_FDS") == "1"
}

// Descriptor 3 is closed: the listener holds a close-on-exec copy, so no child inherits the socket.
func listenerFromSystemd() (net.Listener, error) {
	file := os.NewFile(systemdFirstFD, "systemd-socket")
	if file == nil {
		return nil, errors.New("descriptor 3 is not open")
	}
	defer func() { _ = file.Close() }()
	listener, err := net.FileListener(file)
	if err != nil {
		return nil, fmt.Errorf("use the socket passed by systemd: %w", err)
	}
	return listener, nil
}

func openServeListener(path string) (net.Listener, error) {
	if systemdSocketPassed(os.Getenv, os.Getpid()) {
		return listenerFromSystemd()
	}
	return ipc.Listen(path)
}

func runServe(argv []string, req request, prog0 string, stdout, stderr io.Writer) int {
	tr := bootstrapTranslator(os.Getenv, prog0)
	parsed := parseServeArgs(argv[req.index+1:])
	switch {
	case parsed.help:
		return writeHelp(argv, "serve", stdout, stderr)
	case parsed.missing:
		return writeUsage(argv, stringPointer("serve"), "argument --socket: expected one argument", stdout, stderr)
	case len(parsed.unknown) > 0:
		return writeUsage(argv, nil, unrecognizedReason(parsed.unknown), stdout, stderr)
	}
	if before, _ := parseBeforeGlobals(argv, req.index); before.db != "" {
		return writeBlockFailure(argv, "usage", tr.T("msg.serve.no_db"), stdout, stderr)
	}
	if parsed.socket == "" && !systemdSocketPassed(os.Getenv, os.Getpid()) {
		return writeBlockFailure(argv, "usage", tr.T("msg.serve.socket_missing"), stdout, stderr)
	}
	exe, err := os.Executable()
	if err != nil {
		return writeBlockFailure(argv, "external", tr.T("msg.serve.failed", core.StringParam("detail", err.Error())), stdout, stderr)
	}
	listener, err := openServeListener(parsed.socket)
	if err != nil {
		code := "external"
		var refusal *ipc.SocketError
		if errors.As(err, &refusal) {
			code = "usage"
		}
		return writeBlockFailure(argv, code, tr.T("msg.serve.failed", core.StringParam("detail", err.Error())), stdout, stderr)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	runner := childRunner{exe: exe, environ: os.Environ(), log: stderr}
	if err := ipc.Serve(ctx, listener, runner.run); err != nil {
		return writeBlockFailure(argv, "external", tr.T("msg.serve.failed", core.StringParam("detail", err.Error())), stdout, stderr)
	}
	return exitOK
}

func serveCommandDecl() commandDecl {
	return commandDecl{options: []optDecl{{flag: "--socket", dest: "socket", kind: optText, help: "arg.serve.socket", metavar: "PATH"}}}
}
