package main

import (
	"context"
	"errors"
	"io"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

func checkpointListLeaf() verbDecl {
	return verbDecl{
		internal: "point lister", //nolint:misspell // internal command name, translated at the boundary
		decl:     commandDecl{},
		native:   checkpointListVerb,
	}
}

func checkpointCloseLeaf() verbDecl {
	return verbDecl{
		internal: "point clore", //nolint:misspell // internal command name, translated at the boundary
		decl:     checkpointCloseDecl(),
		native:   checkpointCloseVerb,
	}
}

func checkpointCloseDecl() commandDecl {
	return commandDecl{
		options: []optDecl{
			{flag: "--checkpoint", dest: "point", kind: optText, help: "arg.checkpoint close.checkpoint", metavar: "HH:MM|current"},
			{flag: "--read-at", dest: "read_at", kind: optText, help: "arg.checkpoint close.read-at", metavar: "ISO"},
		},
	}
}

func checkpointListVerb(native nativeRead, _ *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	table, err := core.ReadScheduleTable(native.conf)
	if err != nil {
		return writeFailure(internal, &core.AppError{Code: "config_invalide", Reason: err.Error()},
			native.now, native.rt.loc, native.rt.tr, wantJSON, stdout, stderr)
	}
	scopes := table.Scopes()
	if reach := native.db.Reach(); reach != nil {
		spaces, err := native.db.ReachSpaceSlugs(context.Background())
		if err != nil {
			return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
		}
		scopes = core.ScopesInReach(scopes, spaces, reach.AccountSlugs)
	}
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
	data := objectOf(fld("horaires", core.ListValue(values)))
	return succeed(native, internal, data, nil, wantJSON, stdout, stderr)
}

func checkpointCloseVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	table, err := core.ReadScheduleTable(native.conf)
	if err != nil {
		return writeFailure(internal, &core.AppError{Code: "config_invalide", Reason: err.Error()},
			native.now, native.rt.loc, native.rt.tr, wantJSON, stdout, stderr)
	}
	if err := refuseSharedCursor(native); err != nil {
		return writeFailure(internal, nativeFailure(err), native.now, native.rt.loc, native.rt.tr, wantJSON,
			stdout, stderr)
	}
	if table, err = scheduleInReach(native, table); err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	rawPoint := v.text("point")
	point, ok := core.ResolveCheckpointArg(table, rawPoint, native.now, native.rt.loc)
	if !ok {
		times := make([]string, 0)
		for _, tod := range table.AllCheckpointTimes() {
			times = append(times, core.FormatCheckpointTime(tod))
		}
		return failUsage(native, internal, native.rt.tr.T("msg.points.unknown_checkpoint",
			core.StringParam("valeur", rawPoint), core.StringParam("heures", strings.Join(times, ", "))),
			wantJSON, stdout, stderr)
	}
	at := native.now
	if table.AcceptCheckpoint(rawPoint) != "courant" {
		at = core.NamedCheckpointMoment(point, native.now, native.rt.loc)
	}
	if emptyReadAt(v) {
		return failUsage(native, internal, readAtReason(native, v.text("read_at"), core.ErrReadAtInvalid), wantJSON, stdout, stderr)
	}
	res, err := native.db.CloseCheckpointRead(context.Background(), point, at, native.now, native.rt.loc, v.text("read_at"))
	if err != nil {
		return failUsage(native, internal, readAtReason(native, v.text("read_at"), err), wantJSON, stdout, stderr)
	}
	return succeed(native, internal, closeCheckpointObject(res, native.rt.loc, native.rt.tr),
		checkpointCloseWarnings(res, native.rt.tr), wantJSON, stdout, stderr)
}

func checkpointCloseWarnings(res store.CloseCheckpointResult, tr *core.Translator) []string {
	if res.UsedCurrentTime && !res.AlreadyClosed {
		return []string{tr.M("msg.points.close_used_current_time")}
	}
	return nil
}

func emptyReadAt(v *leafValues) bool {
	return v.has("read_at") && strings.TrimSpace(v.text("read_at")) == ""
}

func readAtReason(native nativeRead, raw string, err error) string {
	key := ""
	switch {
	case errors.Is(err, core.ErrReadAtInvalid):
		key = "msg.points.read_at_invalid"
	case errors.Is(err, core.ErrReadAtFuture):
		key = "msg.points.read_at_future"
	case errors.Is(err, core.ErrReadAtBeforePrevious):
		key = "msg.points.read_at_before_previous"
	default:
		return err.Error()
	}
	return native.rt.tr.T(key, core.StringParam("valeur", raw))
}

// refuseSharedCursor keeps a key with a reach (visum#912), or a reader (#911), to a cursor of its own: the shared one
// is the installation's, so without a subscription the command stays closed to it.
func refuseSharedCursor(native nativeRead) error {
	if native.db.Reach() == nil && !readerKey(native) {
		return nil
	}
	holds, err := native.db.HoldsCheckpointCursor(context.Background())
	if err != nil || holds {
		return err
	}
	if native.db.Reach() == nil {
		return requireClass(native.rt, native.clientKey, "checkpoint close (shared)", core.ClassDraft)
	}
	refusal := core.OutsideReachError(native.rt.tr.T("msg.client_key.checkpoint_own_only"))
	if native.clientKey != nil {
		refusal.Fix = native.rt.tr.T("msg.client_key.checkpoint_subscribe_fix",
			core.IntParam("id", native.clientKey.ID), core.StringParam("prog", native.rt.prog))
	}
	return refusal
}

// A key with a reach sees the schedules of its reach only.
func scheduleInReach(native nativeRead, table *core.ScheduleTable) (*core.ScheduleTable, error) {
	reach := native.db.Reach()
	if reach == nil {
		return table, nil
	}
	spaces, err := native.db.ReachSpaceSlugs(context.Background())
	if err != nil {
		return nil, err
	}
	return table.InReach(spaces, reach.AccountSlugs), nil
}

func closeCheckpointObject(res store.CloseCheckpointResult, loc *time.Location, tr *core.Translator) core.Value {
	if res.AlreadyClosed {
		note := tr.M("msg.services_etat.checkpoint_already_closed")
		if res.SupersededBy != "" {
			note = tr.M("msg.services_etat.checkpoint_superseded", core.StringParam("last", res.SupersededBy))
		}
		return objectOf(
			fld("point", core.StringValue(res.Point)),
			fld("cle", core.StringValue(res.Key)),                      //nolint:misspell // internal key, translated at the boundary
			fld("deja_clos", core.BoolValue(true)),                     //nolint:misspell // internal key, translated at the boundary
			fld("envois_rapportes", int64ListValue(res.ReportedSends)), //nolint:misspell // internal key, translated at the boundary
			fld("note", core.StringValue(note)),
		)
	}
	return objectOf(
		fld("point", core.StringValue(res.Point)),
		fld("cle", core.StringValue(res.Key)),                             //nolint:misspell // internal key, translated at the boundary
		fld("deja_clos", core.BoolValue(false)),                           //nolint:misspell // internal key, translated at the boundary
		fld("curseur_avant_paris", localTextValue(res.CursorBefore, loc)), //nolint:misspell // internal key, translated at the boundary
		fld("curseur_apres_paris", localTextValue(&res.CursorAfter, loc)), //nolint:misspell // internal key, translated at the boundary
		fld("envois_rapportes", int64ListValue(res.ReportedSends)),        //nolint:misspell // internal key, translated at the boundary
		fld("total_envois", core.IntValue(int64(len(res.ReportedSends)))), //nolint:misspell // internal key, translated at the boundary
	)
}
