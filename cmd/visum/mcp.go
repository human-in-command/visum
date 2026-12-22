// The `visum mcp` command (#677): serve Visum's read and guarded write commands over stdio JSON-RPC 2.0
// (MCP), running each tool call as a child process of this binary (`--json <object> <verb> ...`) so every
// guardrail, SHA-256 pre-flight, approval check, and mandate applies identically to the CLI. Zero ports.

package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/mcp"
)

// mcpArgs is the reading of tokens after `mcp`.
type mcpArgs struct {
	db         string
	actor      string // English actor name ("assistant", "owner", "code")
	invalidAs  string
	socketSet  bool
	help       bool
	allTools   bool
	missingOpt string
	unknown    []string
}

// parseMCPArgs reads the tokens after `mcp`. Pure.
func parseMCPArgs(tokens []string) mcpArgs {
	var parsed mcpArgs
	for i := 0; i < len(tokens); i++ {
		token := tokens[i]
		switch {
		case token == "-h" || token == "--help":
			parsed.help = true
			return parsed
		case token == "--json":
		case token == "--all-tools":
			parsed.allTools = true
		case token == "--db" || token == "--as" || token == "--socket":
			if i+1 >= len(tokens) {
				parsed.missingOpt = token
				return parsed
			}
			val := tokens[i+1]
			i++
			applyMCPOpt(&parsed, token, val)
		case strings.HasPrefix(token, "--db="):
			parsed.db = strings.TrimPrefix(token, "--db=")
		case strings.HasPrefix(token, "--as="):
			applyMCPOpt(&parsed, "--as", strings.TrimPrefix(token, "--as="))
		case strings.HasPrefix(token, "--socket="):
			parsed.socketSet = true
		default:
			parsed.unknown = append(parsed.unknown, token)
		}
	}
	return parsed
}

func applyMCPOpt(parsed *mcpArgs, flag, val string) {
	switch flag {
	case "--db":
		parsed.db = val
	case "--socket":
		parsed.socketSet = true
	case "--as":
		if _, ok := actorByEnglish[val]; !ok {
			parsed.invalidAs = val
			return
		}
		parsed.actor = val
	}
}

func englishActorOf(internal string) string {
	for english, mapped := range actorByEnglish {
		if mapped == internal {
			return english
		}
	}
	return ""
}

// mcpCommandDecl declares the option of `mcp` its own help lists; parseMCPArgs reads the command line.
func mcpCommandDecl() commandDecl {
	return commandDecl{options: []optDecl{{flag: "--all-tools", dest: "tous_outils", kind: optFlag, help: "arg.mcp.all-tools"}}} //nolint:misspell // internal dest name
}

// runMCP answers `visum mcp` by serving the MCP JSON-RPC 2.0 protocol over os.Stdin and stdout.
func runMCP(argv []string, req request, prog0 string, stdout, stderr io.Writer) int {
	tr := bootstrapTranslator(os.Getenv, prog0)
	before, invalidBefore := parseBeforeGlobals(argv, req.index)
	if invalidBefore != "" {
		return writeUsage(argv, nil, invalidActorReason(invalidBefore), stdout, stderr)
	}
	parsed := parseMCPArgs(argv[req.index+1:])
	switch {
	case parsed.help:
		return writeHelp(argv, "mcp", stdout, stderr)
	case parsed.missingOpt != "":
		return writeUsage(argv, stringPointer("mcp"), "argument "+parsed.missingOpt+": expected one argument", stdout, stderr)
	case parsed.invalidAs != "":
		return writeUsage(argv, stringPointer("mcp"), invalidActorReason(parsed.invalidAs), stdout, stderr)
	case len(parsed.unknown) > 0:
		return writeUsage(argv, nil, unrecognizedReason(parsed.unknown), stdout, stderr)
	}
	if parsed.socketSet || os.Getenv(envSocket) != "" {
		return writeBlockFailure(argv, "usage",
			tr.TOr("msg.mcp.client_mode", "mcp cannot run while --socket or VISUM_SOCKET asks for client mode: unset it to start the server"),
			stdout, stderr)
	}

	dbPath := before.db
	if parsed.db != "" {
		dbPath = parsed.db
	}
	actor := englishActorOf(before.actor)
	if parsed.actor != "" {
		actor = parsed.actor
	}

	exe, err := os.Executable()
	if err != nil {
		return writeBlockFailure(argv, core.CodeExternal,
			tr.TOr("msg.mcp.failed", "visum mcp stopped: {detail}", core.StringParam("detail", err.Error())),
			stdout, stderr)
	}
	runner := newMCPToolRunner(exe, os.Environ(), dbPath, actor)
	runner.all = parsed.allTools
	reg, err := buildMCPRegistry(runner)
	if err != nil {
		return writeBlockFailure(argv, core.CodeExternal,
			tr.TOr("msg.mcp.failed", "visum mcp stopped: {detail}", core.StringParam("detail", err.Error())),
			stdout, stderr)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	srv := mcp.NewServer(reg, os.Stdin, stdout, mcp.ServerOptions{
		Info: mcp.ServerInfo{Name: "visum", Version: version},
	})
	if err := srv.Serve(ctx); err != nil && ctx.Err() == nil {
		_, _ = fmt.Fprintf(stderr, "visum mcp: %v\n", err)
		return exitCrash
	}
	return exitOK
}
