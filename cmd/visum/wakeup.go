// The native `visum wakeup list` command (from `reveil_lister` in `services_etat.py`): open
// wake-ups newest first, with their message counts and the true total, strictly read-only.
// `wakeup show` stays delegated to Python for now: the reference records the acknowledgement on
// the first read and enriches the answer with brief blocks (send mode, follow-up rule, knowledge,
// required actions) that are not ported yet (E2-5/E3-4a), so routing it natively would silently
// regress it. The read-only store query it will reuse is ready in `store.WakeupShow`. `wakeup
// close` is native since #449 (write_wakeup.go); leaf `--help` lines stay with Python. `wakeup
// incoming` is native since #408 (write_settings.go).
package main

import (
	"context"
	"io"
	"slices"
	"strconv"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

// runWakeup answers `wakeup list` and `wakeup close` natively and hands `wakeup show` to Python.
func runWakeup(argv []string, req request, prog0 string, stdout, stderr io.Writer) int {
	before, invalidBefore := parseBeforeGlobals(argv, req.index)
	if invalidBefore != "" {
		return writeUsage(argv, nil, invalidActorReason(invalidBefore), stdout, stderr)
	}
	group := readGroupVerb(argv[req.index+1:], before)
	if group.help {
		return pythonDelegate(argv, stdout, stderr)
	}
	if group.verb == "show" {
		return pythonDelegate(argv, stdout, stderr)
	}
	if group.verb == "close" {
		tokens := argv[req.index+1:]
		return runLeafVerb(argv, prog0, "wakeup close", tokens[group.at+1:], group.globals, group.unknown,
			wakeupCloseDecl(), stdout, stderr)
	}
	if group.missingOpt != "" {
		return writeUsage(argv, stringPointer("wakeup"),
			"argument "+group.missingOpt+": expected one argument", stdout, stderr)
	}
	if group.invalidAs != "" {
		return writeUsage(argv, stringPointer("wakeup"), invalidActorReason(group.invalidAs), stdout, stderr)
	}
	if group.verb == "pace" {
		return runWakeupPace(argv, req, prog0, group, stdout, stderr)
	}
	if group.verb == "incoming" {
		tokens := argv[req.index+1:]
		return runLeafVerb(argv, prog0, "wakeup incoming", tokens[group.at+1:], group.globals, group.unknown,
			wakeupIncomingDecl(), stdout, stderr)
	}
	if group.verb == "" {
		if len(group.unknown) > 0 {
			return writeUsage(argv, nil, unrecognizedReason(group.unknown), stdout, stderr)
		}
		return writeUsage(argv, stringPointer("wakeup"),
			"the following arguments are required: <verb>", stdout, stderr)
	}
	if !slices.Contains([]string{"list"}, group.verb) {
		return writeUsage(argv, stringPointer("wakeup"),
			"argument <verb>: invalid choice: '"+group.verb+"' (choose from close, incoming, list, pace, show)",
			stdout, stderr)
	}
	internal := "reveil lister" //nolint:misspell // internal command name, translated at the boundary
	public := "wakeup list"
	spec := leafSpec{allowAll: true, allowLimit: true}
	tokens := argv[req.index+1:]
	parsed := parseLeaf(tokens[group.at+1:], group.globals, spec)
	if parsed.help {
		return pythonDelegate(argv, stdout, stderr)
	}
	if parsed.missingOpt != "" {
		return writeUsage(argv, stringPointer(public),
			"argument "+parsed.missingOpt+": expected one argument", stdout, stderr)
	}
	if parsed.invalidAs != "" {
		return writeUsage(argv, stringPointer(public), invalidActorReason(parsed.invalidAs), stdout, stderr)
	}
	unrecognized := append(append(append([]string{}, group.unknown...), parsed.unknown...), parsed.positionals...)
	if len(unrecognized) > 0 {
		return writeUsage(argv, nil, unrecognizedReason(unrecognized), stdout, stderr)
	}
	limit := int64(30)
	if parsed.limitSet {
		n, err := strconv.Atoi(strings.TrimSpace(parsed.limit))
		if err != nil {
			return writeUsage(argv, stringPointer(public),
				"argument --limit: invalid int value: "+core.PythonRepr(parsed.limit), stdout, stderr)
		}
		if n <= 0 {
			limit = -1
		} else {
			limit = int64(n)
		}
	}
	wantJSON := parsed.globals.json
	native, code, ok := openNativeRead(prog0, internal, argv, parsed.globals, wantJSON, stdout, stderr)
	if !ok {
		return code
	}
	defer func() { _ = native.db.Close() }()
	return wakeupList(native, context.Background(), internal, parsed.all, limit, wantJSON, stdout, stderr)
}

// runWakeupPace answers `wakeup pace list` natively and hands the other pace verbs to Python.
func runWakeupPace(argv []string, req request, prog0 string, group groupVerb,
	stdout, stderr io.Writer) int {
	tokens := argv[req.index+1:]
	sub := readGroupVerb(tokens[group.at+1:], group.globals)
	if sub.help {
		return pythonDelegate(argv, stdout, stderr)
	}
	if sub.missingOpt != "" {
		return writeUsage(argv, stringPointer("wakeup pace"),
			"argument "+sub.missingOpt+": expected one argument", stdout, stderr)
	}
	if sub.invalidAs != "" {
		return writeUsage(argv, stringPointer("wakeup pace"), invalidActorReason(sub.invalidAs), stdout, stderr)
	}
	if sub.verb == "" {
		if len(sub.unknown) > 0 {
			return writeUsage(argv, nil, unrecognizedReason(sub.unknown), stdout, stderr)
		}
		return writeUsage(argv, stringPointer("wakeup pace"),
			"the following arguments are required: <verb>", stdout, stderr)
	}
	if sub.verb != "list" {
		return pythonDelegate(argv, stdout, stderr)
	}
	parsed := parseCommandArgs(tokens[group.at+1:][sub.at+1:], sub.globals, commandDecl{})
	if parsed.help {
		return pythonDelegate(argv, stdout, stderr)
	}
	if parsed.missingOpt != "" {
		return writeUsage(argv, stringPointer("wakeup pace list"),
			"argument "+parsed.missingOpt+": expected one argument", stdout, stderr)
	}
	if parsed.invalidAs != "" {
		return writeUsage(argv, stringPointer("wakeup pace list"), invalidActorReason(parsed.invalidAs), stdout, stderr)
	}
	if parsed.errReason != "" {
		return writeUsage(argv, stringPointer("wakeup pace list"), parsed.errReason, stdout, stderr)
	}
	unrecognized := append(append([]string{}, sub.unknown...), parsed.unknown...)
	if len(unrecognized) > 0 {
		return writeUsage(argv, nil, unrecognizedReason(unrecognized), stdout, stderr)
	}
	wantJSON := parsed.globals.json
	internal := "reveil rythme lister" //nolint:misspell // internal command name, translated at the boundary
	native, code, ok := openNativeRead(prog0, internal, argv, parsed.globals, wantJSON, stdout, stderr)
	if !ok {
		return code
	}
	defer func() { _ = native.db.Close() }()
	return paceListVerb(native, &parsed, internal, wantJSON, stdout, stderr)
}

// wakeupList answers `wakeup list` natively.
func wakeupList(native nativeRead, ctx context.Context, internal string, all bool, limit int64,
	wantJSON bool, stdout, stderr io.Writer) int {
	items, total, err := native.db.WakeupList(ctx, all, limit)
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	truncated := int64(len(items)) < total
	values := make([]core.Value, len(items))
	for i, item := range items {
		values[i] = core.ObjectValue(core.NewOrderedObject(
			core.Field{Key: "id", Value: core.IntValue(item.Wakeup.ID)},
			core.Field{Key: "le", Value: localTextValue(item.Wakeup.At, native.rt.loc)},
			core.Field{Key: "motif", Value: core.StringValue(item.Wakeup.Reason)},
			core.Field{Key: "detail", Value: nullableTextValue(item.Wakeup.Detail)},
			core.Field{Key: "pris_en_compte", Value: localTextValue(item.Wakeup.AcknowledgedAt, native.rt.loc)},
			core.Field{Key: "suite", Value: nullableTextValue(item.Wakeup.FollowUp)},
			core.Field{Key: "messages", Value: core.IntValue(item.Messages)},
		))
	}
	data := core.ObjectValue(core.NewOrderedObject(
		core.Field{Key: "reveils", Value: core.ListValue(values)},
		core.Field{Key: "total", Value: core.IntValue(total)},
		core.Field{Key: "tronque", Value: core.BoolValue(truncated)},
	))
	warnings := []string{}
	if truncated {
		warnings = append(warnings, native.rt.tr.T("msg.coupure.list_truncated",
			core.IntParam("shown", int64(len(items))), core.IntParam("total", total)))
	}
	return writeSuccess(internal, core.Translate(data, native.rt.tr), warnings, native.now,
		native.rt.loc, native.rt.tr, native.rt.lang, wantJSON, stdout, stderr)
}
