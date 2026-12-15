// The native `visum checkpoint list` command (from `point_lister`): the effective checkpoint
// schedule per scope — default, spaces and accounts that override something — read from the
// configuration the database settings were laid over. `checkpoint close` writes and stays with
// Python, as do leaf `--help` lines.
package main

import (
	"io"
	"slices"

	"github.com/human-in-command/visum/internal/core"
)

// runCheckpoint answers `checkpoint list` natively and hands `checkpoint close` to Python.
func runCheckpoint(argv []string, req request, prog0 string, stdout, stderr io.Writer) int {
	before, invalidBefore := parseBeforeGlobals(argv, req.index)
	if invalidBefore != "" {
		return writeUsage(argv, nil, invalidActorReason(invalidBefore), stdout, stderr)
	}
	group := readGroupVerb(argv[req.index+1:], before)
	if group.help {
		return pythonDelegate(argv, stdout, stderr)
	}
	if group.verb == "close" {
		return pythonDelegate(argv, stdout, stderr)
	}
	if group.missingOpt != "" {
		return writeUsage(argv, stringPointer("checkpoint"),
			"argument "+group.missingOpt+": expected one argument", stdout, stderr)
	}
	if group.invalidAs != "" {
		return writeUsage(argv, stringPointer("checkpoint"), invalidActorReason(group.invalidAs), stdout, stderr)
	}
	if group.verb == "" {
		if len(group.unknown) > 0 {
			return writeUsage(argv, nil, unrecognizedReason(group.unknown), stdout, stderr)
		}
		return writeUsage(argv, stringPointer("checkpoint"),
			"the following arguments are required: <verb>", stdout, stderr)
	}
	if !slices.Contains([]string{"list"}, group.verb) {
		return writeUsage(argv, stringPointer("checkpoint"),
			"argument <verb>: invalid choice: "+core.PythonRepr(group.verb)+" (choose from list, close)",
			stdout, stderr)
	}
	parsed := parseLeaf(argv[req.index+1:][group.at+1:], group.globals, leafSpec{})
	if parsed.help {
		return pythonDelegate(argv, stdout, stderr)
	}
	if parsed.missingOpt != "" {
		return writeUsage(argv, stringPointer("checkpoint list"),
			"argument "+parsed.missingOpt+": expected one argument", stdout, stderr)
	}
	if parsed.invalidAs != "" {
		return writeUsage(argv, stringPointer("checkpoint list"), invalidActorReason(parsed.invalidAs), stdout, stderr)
	}
	if unrecognized := append(append(append([]string{}, group.unknown...), parsed.unknown...), parsed.positionals...); len(unrecognized) > 0 {
		return writeUsage(argv, nil, unrecognizedReason(unrecognized), stdout, stderr)
	}
	wantJSON := parsed.globals.json
	native, code, ok := openNativeRead(prog0, "point lister", argv, parsed.globals, wantJSON, stdout, stderr)
	if !ok {
		return code
	}
	defer func() { _ = native.db.Close() }()
	table, err := core.ReadScheduleTable(native.conf)
	if err != nil {
		return writeFailure("point lister", &core.AppError{Code: "config_invalide", Reason: err.Error()},
			native.now, native.rt.loc, native.rt.tr, wantJSON, stdout, stderr)
	}
	scopes := table.Scopes()
	values := make([]core.Value, len(scopes))
	for i, scope := range scopes {
		times := make([]core.Value, len(scope.Schedule.Times))
		for j, tod := range scope.Schedule.Times {
			times[j] = core.StringValue(core.FormatCheckpointTime(tod))
		}
		next := make([]core.Value, 0)
		for _, at := range core.NextCheckpoints(native.now, native.rt.loc, scope.Schedule, 3) {
			next = append(next, core.StringValue(at))
		}
		offSchedule := make([]core.Value, 0)
		for _, key := range core.WeeklyOutOfSchedule(scope.Schedule) {
			offSchedule = append(offSchedule, core.StringValue(key))
		}
		slug := core.NullValue()
		if scope.Slug != "" {
			slug = core.StringValue(scope.Slug)
		}
		values[i] = core.ObjectValue(core.NewOrderedObject(
			core.Field{Key: "perimetre", Value: core.StringValue(scope.Kind)}, //nolint:misspell // internal key, translated at the boundary
			core.Field{Key: "slug", Value: slug},
			core.Field{Key: "heures", Value: core.ListValue(times)},
			core.Field{Key: "jours", Value: core.StringValue(core.FormatCheckpointDays(scope.Schedule.Days))},
			core.Field{Key: "compte_rendu_hebdo", Value: core.StringValue(core.FormatWeeklyMoment(scope.Schedule.WeeklyReport))},
			core.Field{Key: "revue_hebdo", Value: core.StringValue(core.FormatWeeklyMoment(scope.Schedule.WeeklyReview))},
			core.Field{Key: "prochains", Value: core.ListValue(next)},
			core.Field{Key: "hebdo_hors_horaire", Value: core.ListValue(offSchedule)},
		))
	}
	data := core.ObjectValue(core.NewOrderedObject(
		core.Field{Key: "horaires", Value: core.ListValue(values)},
	))
	return writeSuccess("point lister", core.Translate(data, native.rt.tr), nil, native.now,
		native.rt.loc, native.rt.tr, native.rt.lang, wantJSON, stdout, stderr)
}
