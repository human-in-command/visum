// What `visum serve` does with one request (#679): refuse the options that name a file of this machine, log who
// calls, run the call in a child process of its own binary, and answer the child's output and exit code.
package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os/exec"
	"slices"
	"strings"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/ipc"
)

// servedPathOptions are the options a served call may not carry, because their value names a file of the
// machine that the server would open with its own rights (a confused deputy): the global --db and --socket,
// --file (message, proposal, note and style files), --attach and --inline NAME=PATH (attachments), and --dir
// (backup folder, demo folder). `repo qualify --path` is not listed: its value is only stored, never opened.
// TestServedPathOptionsCoverTheCatalogue keeps this list in step with the declared options.
var servedPathOptions = []string{"--db", "--socket", "--file", "--attach", "--inline", "--dir"}

// servedPathOption answers the first refused option standing in args (before any --), in the forms
// `--option value` and `--option=value`. Pure.
func servedPathOption(args []string) (string, bool) {
	for _, arg := range args {
		if arg == "--" {
			return "", false
		}
		name, _, _ := strings.Cut(arg, "=")
		if slices.Contains(servedPathOptions, name) {
			return name, true
		}
	}
	return "", false
}

// childEnvDropped are the variables of the server that a child never sees: VISUM_SOCKET would make it forward
// the call to a server, the systemd socket-activation variables describe the server's own descriptors, and the
// two served markers are the server's alone to set (#673) — a child tells who called it from them, so neither
// the server's own environment nor an allow-listed client variable may pre-set them.
var childEnvDropped = []string{
	envSocket, "LISTEN_PID", "LISTEN_FDS", "LISTEN_FDNAMES", envServedBySocket, envServedPeerUID,
}

// childEnv is the environment of a child: the server's own, which holds the Visum user's paths, without the
// dropped variables, with the request's allow-listed variables laid over it. Pure.
func childEnv(server []string, overlay map[string]string) []string {
	out := make([]string, 0, len(server)+len(overlay))
	for _, entry := range server {
		key, _, _ := strings.Cut(entry, "=")
		if _, replaced := overlay[key]; replaced || slices.Contains(childEnvDropped, key) {
			continue
		}
		out = append(out, entry)
	}
	for _, key := range slices.Sorted(maps.Keys(overlay)) {
		out = append(out, key+"="+overlay[key])
	}
	return out
}

// servedChildEnv is the environment of a served call: the request's allow-listed variables, plus the
// served mark and the calling peer's uid, which only the server writes — over anything an overlay
// entry could say, though `ipc.FilterEnv` refuses those names on the wire already. Pure.
func servedChildEnv(server []string, overlay map[string]string, peer ipc.Peer) []string {
	withServed := make(map[string]string, len(overlay)+2)
	maps.Copy(withServed, overlay)
	withServed[envServedBySocket] = "1"
	if peer.Known {
		withServed[envServedPeerUID] = fmt.Sprintf("%d", peer.UID)
	}
	return childEnv(server, withServed)
}

// peerLabel names the caller as the kernel told the server; it says `uid ?` where the system does not tell.
func peerLabel(peer ipc.Peer) string {
	if !peer.Known {
		return "uid ?"
	}
	return fmt.Sprintf("uid %d pid %d", peer.UID, peer.PID)
}

// commandLabel is `<object> <verb>` of a call, from names the CLI declares only: never a value, an option or a
// word the caller chose. "-" when there is no command, "?" when the command is unknown.
func commandLabel(args []string) string {
	r := scan(args)
	if r.command == "" {
		return "-"
	}
	if _, known := commands[r.command]; !known {
		return "?"
	}
	if r.index+1 < len(args) {
		if _, isVerb := catalogueEntryFor(r.command + " " + args[r.index+1]); isVerb {
			return r.command + " " + args[r.index+1]
		}
	}
	return r.command
}

// auditLine is the line the server logs for a request: `uid N pid P: <object> <verb>`.
func auditLine(req ipc.Request) string {
	return peerLabel(req.Peer) + ": " + commandLabel(req.Args)
}

// childRunner runs requests as child processes of the server's own binary, so that each call has its own
// environment, standard input and exit code, and no state is shared between concurrent calls.
type childRunner struct {
	exe     string   // the binary to run: the server's own
	environ []string // the server's environment
	log     io.Writer
}

// run is the ipc.Runner of the server.
func (c childRunner) run(_ context.Context, req ipc.Request, stdout, stderr io.Writer) int {
	_, _ = fmt.Fprintf(c.log, "visum serve: %s\n", auditLine(req))
	tr := bootstrapTranslator(func(key string) string {
		if value, ok := req.Env[key]; ok {
			return value
		}
		return envLookup(c.environ, key)
	}, c.exe)
	if option, refused := servedPathOption(req.Args); refused {
		return writeBlockFailure(req.Args, codeSocketPathOption,
			tr.T("msg.socket.path_option", core.StringParam("option", option)), stdout, stderr)
	}
	if scan(req.Args).command == "serve" {
		return writeBlockFailure(req.Args, "usage", tr.T("msg.serve.served"), stdout, stderr)
	}
	if scan(req.Args).command == "mcp" {
		return writeBlockFailure(req.Args, "usage",
			tr.TOr("msg.mcp.served", "mcp cannot be called through the Visum socket"), stdout, stderr)
	}
	if scan(req.Args).command == "client-key" {
		// Owner-side management: the keys gate the socket, a socket client never manages them (#673).
		return writeBlockFailure(req.Args, "usage", tr.T("msg.client_key.served"), stdout, stderr)
	}
	// No context: a call under way finishes when the server is asked to stop, instead of being cut in half.
	cmd := exec.Command(c.exe, req.Args...) //nolint:gosec // the binary is the server's own, the arguments are checked above
	cmd.Env = servedChildEnv(c.environ, req.Env, req.Peer)
	cmd.Stdin = bytes.NewReader(req.Stdin)
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	err := cmd.Run()
	var exit *exec.ExitError
	switch {
	case err == nil:
		return exitOK
	case errors.As(err, &exit) && exit.ExitCode() >= 0:
		return exit.ExitCode()
	default:
		_, _ = io.WriteString(stderr, "visum: the server could not run the call\n")
		return exitCrash
	}
}

// envLookup is the value of a variable in an os.Environ-style list, "" when absent.
func envLookup(environ []string, key string) string {
	for _, entry := range environ {
		if name, value, found := strings.Cut(entry, "="); found && name == key {
			return value
		}
	}
	return ""
}
