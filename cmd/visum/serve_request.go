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
	"github.com/human-in-command/visum/internal/platform"
)

// A served call may not name a file of this machine: the server would open it with its own rights (confused deputy).
// `repo qualify --path` is not listed, its value is only stored, never opened.
// TestServedPathOptionsCoverTheCatalogue keeps this list in step with the declared options.
var servedPathOptions = []string{"--db", "--socket", "--file", "--attach", "--inline", "--dir"}

// A -- does not end the search: the readers of a command line each take their own, so what follows one may
// still be read as an option.
func servedPathOption(args []string) (string, bool) {
	for _, arg := range args {
		name, _, _ := strings.Cut(arg, "=")
		if slices.Contains(servedPathOptions, name) {
			return name, true
		}
	}
	return "", false
}

// Never seen by a child: VISUM_SOCKET would make it forward to a server, the systemd variables describe the server's
// descriptors, and the served markers are the server's alone to set (#673): a child tells who called from them,
// so neither the server's environment nor an allow-listed client variable may pre-set them.
var childEnvDropped = []string{
	envSocket, "LISTEN_PID", "LISTEN_FDS", "LISTEN_FDNAMES", envServedBySocket, envServedPeerUID,
}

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

// The served mark and the peer's uid are written by the server alone, over anything an overlay entry could say,
// though `ipc.FilterEnv` refuses those names on the wire already.
func servedChildEnv(server []string, overlay map[string]string, peer ipc.Peer) []string {
	withServed := make(map[string]string, len(overlay)+2)
	maps.Copy(withServed, overlay)
	withServed[envServedBySocket] = "1"
	if peer.Known {
		withServed[envServedPeerUID] = fmt.Sprintf("%d", peer.UID)
	}
	inherited := slices.DeleteFunc(slices.Clone(server), func(entry string) bool {
		key, _, _ := strings.Cut(entry, "=")
		return strings.EqualFold(key, envClientKey)
	})
	return childEnv(inherited, withServed)
}

// peerLabel names the caller as the kernel told the server; it says `uid ?` where the system does not tell.
func peerLabel(peer ipc.Peer) string {
	if !peer.Known {
		return "uid ?"
	}
	return fmt.Sprintf("uid %d pid %d", peer.UID, peer.PID)
}

// Only names the CLI declares, never a value, an option or a word the caller chose (it is logged).
// "-" when there is no command, "?" when the command is unknown.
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

func auditLine(req ipc.Request) string {
	return peerLabel(req.Peer) + ": " + commandLabel(req.Args)
}

// A child process per call: no environment, standard input or state is shared between concurrent calls.
type childRunner struct {
	exe     string
	environ []string
	log     io.Writer
}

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
	if scan(req.Args).command == "config" {
		return writeBlockFailure(req.Args, "usage", tr.T("msg.config.served"), stdout, stderr)
	}
	if scan(req.Args).command == "demo" {
		return writeBlockFailure(req.Args, "usage", tr.T("msg.demo.served"), stdout, stderr)
	}
	if _, err := platform.LoadConfig(); err != nil {
		_, _ = fmt.Fprintf(c.log, "visum serve: %v\n", err)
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
