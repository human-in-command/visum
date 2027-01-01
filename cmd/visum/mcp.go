// every MCP tool call runs as a child of this binary, so each guardrail, pre-flight, approval and mandate
// applies as on the CLI. Zero ports.

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/mcp"
	"github.com/human-in-command/visum/internal/store"
)

type mcpArgs struct {
	db         string
	actor      string
	invalidAs  string
	socketSet  bool
	help       bool
	allTools   bool
	missingOpt string
	unknown    []string
}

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

// only feeds the help: parseMCPArgs is what reads the command line
func mcpCommandDecl() commandDecl {
	return commandDecl{options: []optDecl{{flag: "--all-tools", dest: "tous_outils", kind: optFlag, help: "arg.mcp.all-tools"}}} //nolint:misspell // internal dest name
}

type answeredFailure int

func (answeredFailure) Error() string { return "the refusal is already written" }

// the gate is asked as for any command, with the server's key (#800): open mode filters nothing; in protected
// mode the role filters, and keyRefusal says why a missing or invalid key lists nothing
func readMCPListing(ctx context.Context, argv []string, prog0, dbPath, presented string,
	stdout, stderr io.Writer) (listing mcpListing, keyRefusal, err error) {
	rt, code, ok := loadRuntime(prog0, "mcp", argv, wantsJSON(argv), stdout, stderr)
	if !ok {
		return mcpListing{}, nil, answeredFailure(code)
	}
	resolvedDB, err := resolveDBPath(rt.conf, globalOpts{db: dbPath}, rt.tr)
	if err != nil {
		return mcpListing{}, nil, err
	}
	db, err := store.OpenDepot(ctx, resolvedDB)
	if err != nil {
		return mcpListing{}, nil, err
	}
	defer func() { _ = db.Close() }()
	servedBySocket, _ := servedIdentity(os.Getenv)
	rec, gerr := enforceClientKeyGate(ctx, db, rt.conf, "mcp", presented, servedBySocket, rt.tr)
	switch {
	case gerr != nil:
		var refused core.Failure
		if !errors.As(gerr, &refused) {
			return mcpListing{}, nil, gerr
		}
		return mcpListing{gated: true}, gerr, nil
	case rec != nil:
		return mcpListing{gated: true, role: rec.Role}, nil, nil
	}
	return mcpListing{}, nil, nil
}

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
	runner.env = mcpChildEnv(os.Environ(), before.clientKey)
	listing, keyRefusal, err := readMCPListing(context.Background(), argv, prog0, dbPath,
		resolvePresentedClientKey(before.clientKey, os.Getenv), stdout, stderr)
	var answered answeredFailure
	if errors.As(err, &answered) {
		return int(answered)
	}
	if err != nil {
		var failure core.Failure
		if errors.As(err, &failure) {
			return writeFailure("mcp", failure, time.Now(), time.Local, tr, wantsJSON(argv), stdout, stderr)
		}
		return writeBlockFailure(argv, core.CodeExternal,
			tr.TOr("msg.mcp.failed", "visum mcp stopped: {detail}", core.StringParam("detail", err.Error())),
			stdout, stderr)
	}
	if keyRefusal != nil {
		// stdout carries the protocol: the reason the list is empty goes to stderr
		_ = writeScreenText(stderr, fmt.Sprintf("visum mcp: no tool is listed: %v\n", keyRefusal))
	}
	listing.all = parsed.allTools
	runner.listing = listing
	reg, err := buildMCPRegistry(runner)
	if err != nil {
		return writeBlockFailure(argv, core.CodeExternal,
			tr.TOr("msg.mcp.failed", "visum mcp stopped: {detail}", core.StringParam("detail", err.Error())),
			stdout, stderr)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	srv := mcp.NewServer(reg, os.Stdin, stdout, mcp.ServerOptions{
		Info:         mcp.ServerInfo{Name: "visum", Version: version},
		Instructions: tr.T(externalTextKey),
	})
	if err := srv.Serve(ctx); err != nil && ctx.Err() == nil {
		_ = writeScreenText(stderr, fmt.Sprintf("visum mcp: %v\n", err))
		return exitCrash
	}
	return exitOK
}
