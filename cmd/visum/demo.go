// The native `visum demo` command (from `assistant/services_demo.py` and `assistant/demo.py`): it
// creates the fictional trial database in its own folder and never opens the real one. The trial
// database is marked and isolated: no vault is linked, no workstation configuration is read into it,
// and an existing database is recreated only with --force, a non-trial file never at all.
package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/platform"
	"github.com/human-in-command/visum/internal/store"
)

// runDemo answers `demo [--dir FOLDER] [--force] [--two-spaces]` and `demo --receive ACCOUNT` natively.
func runDemo(argv []string, req request, prog0 string, stdout, stderr io.Writer) int {
	before, invalidBefore := parseBeforeGlobals(argv, req.index)
	if invalidBefore != "" {
		return writeUsage(argv, nil, invalidActorReason(invalidBefore), stdout, stderr)
	}
	spec := leafSpec{allowDir: true, allowForce: true, allowTwoSpaces: true, allowReceive: true}
	parsed := parseLeaf(argv[req.index+1:], before, spec)
	if parsed.help {
		return writeHelp(argv, "demo", stdout, stderr)
	}
	if parsed.missingOpt != "" {
		return writeUsage(argv, stringPointer("demo"),
			"argument "+parsed.missingOpt+": expected one argument", stdout, stderr)
	}
	if parsed.invalidAs != "" {
		return writeUsage(argv, stringPointer("demo"), invalidActorReason(parsed.invalidAs), stdout, stderr)
	}
	unrecognized := append(append([]string{}, parsed.unknown...), parsed.positionals...)
	if len(unrecognized) > 0 {
		return writeUsage(argv, nil, unrecognizedReason(unrecognized), stdout, stderr)
	}

	wantJSON := parsed.globals.json
	rt, code, ok := loadRuntime(prog0, "demo", argv, wantJSON, stdout, stderr)
	if !ok {
		return code
	}
	sayConfWarnings("demo", rt.confWarnings, stderr)
	now := time.Now()
	var data core.Value
	var failure core.Failure
	if parsed.receive != "" {
		data, failure = receiveDemo(rt, parsed.dir, parsed.receive, parsed.text)
	} else {
		data, failure = createDemo(rt, parsed.dir, parsed.force, parsed.twoSpaces)
	}
	if failure != nil {
		return writeFailure("demo", failure, now, rt.loc, rt.tr, wantJSON, stdout, stderr)
	}
	return writeSuccess("demo", data, nil, now, rt.loc, rt.tr, rt.lang, wantJSON, stdout, stderr)
}

// createDemo creates (or, with force, recreates) the trial database and answers its envelope data.
func createDemo(rt runtimeConfig, folder string, force, twoSpaces bool) (core.Value, core.Failure) {
	ctx := context.Background()
	target := demoDBPath(folder)
	if refusedRealDatabase(rt, target) {
		return core.Value{}, &core.AppError{Code: "usage",
			Reason: rt.tr.T("msg.demo.default_database", core.StringParam("chemin", target))}
	}
	if _, err := os.Stat(target); err == nil {
		isTrial, openErr := isTrialDatabase(ctx, target)
		// A file that cannot be opened as a Visum database is not a trial one either: it is refused
		// with the same sentence, and --force never overwrites it.
		if openErr != nil || !isTrial {
			return core.Value{}, &core.AppError{Code: "usage",
				Reason: rt.tr.T("msg.demo.not_a_demo", core.StringParam("chemin", target))}
		}
		if !force {
			return core.Value{}, &core.AppError{Code: "deja_existant", //nolint:misspell // catalogue internal code
				Reason: rt.tr.T("msg.demo.exists", core.StringParam("chemin", target))}
		}
		for _, suffix := range []string{"", "-wal", "-shm"} {
			if err := os.Remove(target + suffix); err != nil && !os.IsNotExist(err) {
				return core.Value{}, &core.AppError{Code: "usage", Reason: err.Error()}
			}
		}
	}

	db, err := store.OpenDepot(ctx, target)
	if err != nil {
		return core.Value{}, &core.AppError{Code: "usage", Reason: err.Error()}
	}
	defer func() { _ = db.Close() }()
	instant := time.Now().UTC()
	summary, err := fillDemo(ctx, db, instant)
	if err != nil {
		return core.Value{}, &core.AppError{Code: "usage", Reason: err.Error()}
	}
	proposalID, err := proposeDemo(ctx, db, instant, rt.tr, summary.chatDanielID)
	if err != nil {
		return core.Value{}, &core.AppError{Code: "usage", Reason: err.Error()}
	}

	if twoSpaces {
		if err := fillDemoHome(ctx, db, instant); err != nil {
			return core.Value{}, &core.AppError{Code: "usage", Reason: err.Error()}
		}
		summary.people += len(demoHomePeople)
		summary.messages += int64(len(demoHomeMessages))
		summary.topics += len(demoHomeTopics)
	}

	usage := rt.tr.T("msg.demo.usage",
		core.StringParam("prog", rt.prog), core.StringParam("db", target))
	tries := []string{
		fmt.Sprintf("%s --db %s to-handle", rt.prog, target),
		fmt.Sprintf("%s --db %s context message %d", rt.prog, target, demoRequestMessageID),
		fmt.Sprintf("%s --db %s proposal show %d", rt.prog, target, proposalID),
	}
	if twoSpaces {
		tries = append(tries, demoKeyCommands(rt.prog, target)...)
	}
	tryItems := make([]core.Value, len(tries))
	for i, line := range tries {
		tryItems[i] = core.StringValue(line)
	}
	data := core.ObjectValue(core.NewOrderedObject(
		core.Field{Key: "people", Value: core.IntValue(int64(summary.people))},
		core.Field{Key: "messages", Value: core.IntValue(summary.messages)},
		core.Field{Key: "topics", Value: core.IntValue(int64(summary.topics))},
		core.Field{Key: "request_message_id", Value: core.IntValue(demoRequestMessageID)},
		core.Field{Key: "approval_message_id", Value: core.IntValue(demoApprovalMessageID)},
		core.Field{Key: "proposal", Value: core.IntValue(proposalID)},
		core.Field{Key: "db", Value: core.StringValue(target)},
		core.Field{Key: "usage", Value: core.StringValue(usage)},
		core.Field{Key: "bridge_note", Value: core.StringValue(rt.tr.T("msg.demo.bridge_note"))},
		core.Field{Key: "try", Value: core.ListValue(tryItems)},
	))
	return data, nil
}

// demoDBPath is the trial database of a folder (the default folder visum-demo, beside the caller).
func demoDBPath(folder string) string {
	if folder == "" {
		folder = demoFolderDefault
	}
	return absolutePath(filepath.Join(folder, demoFileName))
}

// refusedRealDatabase reports whether target is the configured real database or the system default one.
func refusedRealDatabase(rt runtimeConfig, target string) bool {
	candidates := []string{absolutePath(core.DatabasePath(core.GoSystem(runtime.GOOS), environMap(), platform.HomeDir()))}
	if configured := rt.conf.Opt("base", "chemin"); strings.TrimSpace(configured) != "" {
		candidates = append(candidates, absolutePath(expandUser(configured)))
	}
	for _, candidate := range candidates {
		if candidate == target {
			return true
		}
	}
	return false
}

// isTrialDatabase opens an existing file the way the reference does (migrations applied), reads its
// trial mark, and closes it again. An error answers false with the error: the caller refuses the file
// as not a trial database, whatever kept it from opening as one.
func isTrialDatabase(ctx context.Context, path string) (bool, error) {
	db, err := store.OpenDepot(ctx, path)
	if err != nil {
		return false, err
	}
	defer func() { _ = db.Close() }()
	value, found, err := db.Setting(ctx, demoMarkerKey)
	if err != nil {
		return false, err
	}
	return found && value == "1", nil
}

// demoCommandDecl declares the options `runDemo` reads through parseLeaf.
func demoCommandDecl() commandDecl {
	return commandDecl{options: []optDecl{
		{flag: "--dir", dest: "dir", kind: optText, help: "arg.demo.dir"},
		{flag: "--force", dest: "force", kind: optFlag, help: "arg.demo.force"},
		{flag: "--two-spaces", dest: "two_spaces", kind: optFlag, help: "arg.demo.two_spaces"},
		{flag: "--receive", dest: "receive", kind: optText, help: "arg.demo.receive", metavar: "ACCOUNT"},
		{flag: "--text", dest: "text", kind: optText, help: "arg.demo.text"},
	}}
}
