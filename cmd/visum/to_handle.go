// Read-only except `--checkpoint`, which notes the read instant for `checkpoint close` and `wakeup close`.
package main

import (
	"context"
	"io"
	"strconv"
	"strings"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

func ptrIntValue(id *int64) core.Value {
	if id == nil {
		return core.NullValue()
	}
	return core.IntValue(*id)
}

func strListValue(items []string) core.Value {
	values := make([]core.Value, len(items))
	for i, item := range items {
		values[i] = core.StringValue(item)
	}
	return core.ListValue(values)
}

func confIntValue(conf *core.INIFile, section, key string, fallback int) int {
	text := strings.TrimSpace(conf.Opt(section, key))
	if text == "" {
		return fallback
	}
	value, err := strconv.ParseInt(text, 10, 32)
	if err != nil {
		return fallback
	}
	return int(value)
}

func learningOptionsOf(native nativeRead, opts *store.ToHandleOptions) {
	opts.LearningWindowDays = confIntValue(native.conf, core.SectionLearning, core.KeyWindowDays, core.LearningWindowDays)
	opts.LearningCap = confIntValue(native.conf, core.SectionLearning, core.KeyCap, core.LearningDefaultCap)
	opts.LearningIntervalDays = confIntValue(native.conf, core.SectionLearning, core.KeyIntervalDays, core.LearningMaintenanceIntervalDays)
	opts.EmbeddingModel = strings.TrimSpace(native.conf.Opt(core.SectionSearch, core.KeyModel))
	if opts.EmbeddingModel == "" {
		opts.EmbeddingModel = "multilingual-e5-small"
	}
}

const (
	toHandleInternal = "a-traiter" //nolint:misspell // internal command name, translated at the boundary
	toHandlePublic   = "to-handle"
)

type toHandleArgs struct {
	parsed leafParse
	whyIDs []int64
	limit  int
}

func runToHandle(argv []string, req request, prog0 string, stdout, stderr io.Writer) int {
	args, code, done := parseToHandleArgs(argv, req, stdout, stderr)
	if done {
		return code
	}
	parsed := args.parsed
	wantJSON := parsed.globals.json
	native, code, ok := openNativeRead(prog0, toHandleInternal, argv, parsed.globals, wantJSON, stdout, stderr)
	if !ok {
		return code
	}
	defer func() { _ = native.db.Close() }()
	if err := seeWakeups(context.Background(), native, parsed.globals); err != nil {
		return writeAppFailure(native, toHandleInternal, err, wantJSON, stdout, stderr)
	}
	fail := func(reason string) int {
		return failUsage(native, toHandleInternal, reason, wantJSON, stdout, stderr)
	}
	ctx := context.Background()
	tr := native.rt.tr
	opts := store.ToHandleOptions{
		NowISO: core.ToUTCISO(native.now), Location: native.rt.loc, Translator: tr,
		Limit: args.limit, All: parsed.all, DefaultMark: native.rt.conf.Opt("general", core.KeyDefaultMark),
	}
	learningOptionsOf(native, &opts)
	// --why names its messages: --space cuts the lists only
	scope, code, done := spaceScopeOf(native, parsed.spaceSet, parsed.space, toHandleInternal, wantJSON, stdout, stderr)
	if done {
		return code
	}
	opts.Space = scope
	label, code, done := toHandleCheckpointLabel(native, parsed, &opts, fail, wantJSON, stdout, stderr)
	if done {
		return code
	}
	if len(parsed.why) > 0 {
		return toHandleWhy(native, ctx, args.whyIDs, opts, wantJSON, stdout, stderr)
	}
	if parsed.awaiting {
		return toHandleAwaiting(native, ctx, parsed, opts, wantJSON, stdout, stderr)
	}
	if parsed.messages {
		return toHandleMessagesList(native, ctx, parsed, opts, label, fail, wantJSON, stdout, stderr)
	}
	return toHandleList(native, ctx, parsed, opts, label, fail, wantJSON, stdout, stderr)
}

func parseToHandleArgs(argv []string, req request, stdout, stderr io.Writer) (toHandleArgs, int, bool) {
	before, invalidBefore := parseBeforeGlobals(argv, req.index)
	if invalidBefore != "" {
		return toHandleArgs{}, writeUsage(argv, nil, invalidActorReason(invalidBefore), stdout, stderr), true
	}
	spec := leafSpec{allowAll: true, allowLimit: true, allowCheckpoint: true,
		allowWhy: true, allowMessages: true, allowAwaiting: true, allowSince: true, allowSpace: true}
	parsed := parseLeaf(argv[req.index+1:], before, spec)
	if parsed.help {
		return toHandleArgs{}, writeHelp(argv, toHandlePublic, stdout, stderr), true
	}
	if parsed.missingOpt != "" {
		return toHandleArgs{}, writeUsage(argv, stringPointer(toHandlePublic),
			"argument "+parsed.missingOpt+": expected one argument", stdout, stderr), true
	}
	if parsed.invalidAs != "" {
		return toHandleArgs{}, writeUsage(argv, stringPointer(toHandlePublic), invalidActorReason(parsed.invalidAs), stdout, stderr), true
	}
	if parsed.whyMissing {
		return toHandleArgs{}, writeUsage(argv, stringPointer(toHandlePublic),
			"argument --why: expected at least one argument", stdout, stderr), true
	}
	if unrecognized := append(append([]string{}, parsed.unknown...), parsed.positionals...); len(unrecognized) > 0 {
		return toHandleArgs{}, writeUsage(argv, nil, unrecognizedReason(unrecognized), stdout, stderr), true
	}
	whyIDs := make([]int64, 0, len(parsed.why))
	for _, token := range parsed.why {
		id, err := strconv.ParseInt(strings.TrimSpace(token), 10, 64)
		if err != nil {
			return toHandleArgs{}, writeUsage(argv, stringPointer(toHandlePublic),
				"argument --why: invalid int value: "+core.PythonRepr(token), stdout, stderr), true
		}
		whyIDs = append(whyIDs, id)
	}
	limit := 50
	if parsed.limitSet {
		n, err := strconv.Atoi(strings.TrimSpace(parsed.limit))
		if err != nil {
			return toHandleArgs{}, writeUsage(argv, stringPointer(toHandlePublic),
				"argument --limit: invalid int value: "+core.PythonRepr(parsed.limit), stdout, stderr), true
		}
		if n != 0 {
			limit = n
		}
	}
	return toHandleArgs{parsed: parsed, whyIDs: whyIDs, limit: limit}, exitOK, false
}

func toHandleCheckpointLabel(native nativeRead, parsed leafParse, opts *store.ToHandleOptions, fail func(string) int, wantJSON bool, stdout, stderr io.Writer) (string, int, bool) {
	tr := native.rt.tr
	label := ""
	if parsed.checkpointSet {
		table, err := core.ReadScheduleTable(native.conf)
		if err != nil {
			return "", writeFailure(toHandleInternal, &core.AppError{Code: "config_invalide", Reason: err.Error()},
				native.now, native.rt.loc, tr, wantJSON, stdout, stderr), true
		}
		if table, err = scheduleInReach(native, table); err != nil {
			return "", fail(err.Error()), true
		}
		accepted := table.AcceptCheckpoint(parsed.checkpoint)
		if accepted == "" {
			times := make([]string, 0)
			for _, tod := range table.AllCheckpointTimes() {
				times = append(times, core.FormatCheckpointTime(tod))
			}
			return "", fail(tr.T("msg.points.unknown_checkpoint",
				core.StringParam("valeur", parsed.checkpoint), core.StringParam("heures", strings.Join(times, ", ")))), true
		}
		opts.Schedule = table
		if accepted == "courant" {
			label = table.CurrentCheckpointLabel(native.now, native.rt.loc)
		} else {
			label = accepted
		}
	}
	return label, exitOK, false
}

func toHandleMessagesList(native nativeRead, ctx context.Context, parsed leafParse, opts store.ToHandleOptions, label string, fail func(string) int, wantJSON bool, stdout, stderr io.Writer) int {
	var result store.ToHandleMessagesResult
	var err error
	if label != "" {
		result, err = native.db.ToHandleMessagesCheckpoint(ctx, opts, label)
	} else {
		result, err = native.db.ToHandleMessages(ctx, opts)
	}
	if err != nil {
		return fail(err.Error())
	}
	var noteWarn string
	if result.Checkpoint != nil {
		result.Checkpoint.Note, noteWarn = noteCheckpointRead(ctx, native, opts.NowISO)
	}
	data := toHandleMessagesData(result, native)
	return writeToHandle(native, data, nonEmptyWarnings(result.OnboardingWarn, noteWarn), wantJSON, stdout, stderr)
}

func toHandleList(native nativeRead, ctx context.Context, parsed leafParse, opts store.ToHandleOptions, label string, fail func(string) int, wantJSON bool, stdout, stderr io.Writer) int {
	var result store.ToHandleResult
	var err error
	if label != "" {
		result, err = native.db.ToHandleCheckpoint(ctx, opts, label)
	} else {
		result, err = native.db.ToHandleConversations(ctx, opts)
	}
	if err != nil {
		return fail(err.Error())
	}
	// a trial database stores its sends as real ones; nothing left, as `send` answered (#956)
	if result.Checkpoint != nil {
		trial, err := trialDatabase(ctx, native)
		if err != nil {
			return writeAppFailure(native, toHandleInternal, err, wantJSON, stdout, stderr)
		}
		for i := range result.Checkpoint.AutoReports {
			result.Checkpoint.AutoReports[i].Simulated = result.Checkpoint.AutoReports[i].Simulated || trial
		}
	}
	var noteWarn string
	if result.Checkpoint != nil {
		result.Checkpoint.Note, noteWarn = noteCheckpointRead(ctx, native, opts.NowISO)
	}
	warnings := nonEmptyWarnings(result.OnboardingWarn, noteWarn)
	data := toHandleData(result, native)
	if wantJSON {
		return writeToHandle(native, data, warnings, wantJSON, stdout, stderr)
	}
	lines := toHandleScreen(result, native)
	if result.Checkpoint != nil { // what the checkpoint asks comes first: closing it marks the sends as reported
		lines = append(checkpointScreen(result.Checkpoint, native), lines...)
	}
	return writeScreenLinesWithWarnings(native, lines, warnings, stdout, stderr)
}

func nonEmptyWarnings(items ...string) []string {
	out := []string{}
	for _, item := range items {
		if item != "" {
			out = append(out, item)
		}
	}
	return out
}

func writeScreenLines(native nativeRead, lines []string, warning string, stdout, stderr io.Writer) int {
	return writeScreenLinesWithWarnings(native, lines, nonEmptyWarnings(warning), stdout, stderr)
}

func writeScreenLinesWithWarnings(native nativeRead, lines, warnings []string, stdout, stderr io.Writer) int {
	if err := writeScreenText(stdout, strings.Join(lines, "\n")+"\n"); err != nil {
		return exitCrash
	}
	for _, warning := range withGateWarnings(native, warnings) {
		if warning == "" {
			continue
		}
		if err := writeScreenText(stderr, "! "+warning+"\n"); err != nil {
			return exitCrash
		}
	}
	return exitOK
}

func writeToHandle(native nativeRead, data core.Value, warnings []string, wantJSON bool, stdout, stderr io.Writer) int {
	if warnings == nil {
		warnings = []string{}
	}
	return writeSuccess("a-traiter", core.Translate(data, native.rt.tr), withGateWarnings(native, warnings), native.now, //nolint:misspell // internal command name, translated at the boundary
		native.rt.loc, native.rt.tr, native.rt.lang, wantJSON, stdout, stderr)
}

func toHandleWhy(native nativeRead, ctx context.Context, ids []int64, opts store.ToHandleOptions, wantJSON bool, stdout, stderr io.Writer) int {
	entries, err := native.db.TriageWhy(ctx, ids, store.TriageOptions{})
	if err != nil {
		return failUsage(native, "a-traiter", err.Error(), wantJSON, stdout, stderr) //nolint:misspell // internal command name, shared with Python
	}
	name, err := native.db.FollowRefNames(ctx)
	if err != nil {
		return failUsage(native, "a-traiter", err.Error(), wantJSON, stdout, stderr) //nolint:misspell // internal command name, shared with Python
	}
	values := make([]core.Value, len(entries))
	for i, entry := range entries {
		values[i] = whyValue(entry, native.rt.tr)
		if entry.Found && (entry.Follow.Winner != nil || len(entry.Follow.Excluded) > 0) {
			addFollowWhy(&values[i].Object, entry, name, native.rt.tr, wantJSON)
		}
	}
	data := core.ObjectValue(core.NewOrderedObject(
		core.Field{Key: "pourquoi", Value: core.ListValue(values)}, //nolint:misspell // internal key, translated at the boundary
	))
	return writeToHandle(native, data, nil, wantJSON, stdout, stderr)
}

// A missing message keeps the key order of the reference.
func whyValue(entry store.TriageWhyEntry, tr *core.Translator) core.Value {
	obj := core.NewOrderedObject()
	if !entry.Found {
		obj.Set("id", core.IntValue(entry.ID))
		obj.Set("state", core.NullValue())
		obj.Set("cause", core.StringValue(entry.Cause))
		obj.Set("covered_by", core.NullValue())
		return core.ObjectValue(obj)
	}
	obj.Set("state", nullableTextValue(entry.State))
	obj.Set("cause", core.StringValue(entry.Cause))
	obj.Set("covered_by", ptrIntValue(entry.CoveredBy))
	if entry.HasLevel {
		obj.Set("level", core.StringValue(entry.Level))
	}
	if entry.Rule != nil {
		obj.Set("rule", ruleLabelValue(*entry.Rule))
	}
	if entry.Mail != nil {
		obj.Set("mail_fields", mailWhyValue(*entry.Mail, tr))
	}
	obj.Set("id", core.IntValue(entry.ID))
	obj.Set("statut", core.StringValue(entry.Status)) //nolint:misspell // internal key, translated at the boundary
	return core.ObjectValue(obj)
}

// The mail fields the rules ignored for lack of a DMARC pass are said; what matched is in `matched`.
func mailWhyValue(why core.FollowMailWhy, tr *core.Translator) core.Value {
	obj := core.NewOrderedObject(core.Field{Key: "dmarc", Value: core.StringValue(why.DMARC)})
	if len(why.Ignored) > 0 {
		ignored := make([]string, len(why.Ignored))
		for i, fact := range why.Ignored {
			ignored[i] = string(fact)
		}
		obj.Set("ignored", stringListValue(ignored))
		obj.Set("note", core.StringValue(tr.T("msg.follow_rule.mail_ignored")))
	}
	return core.ObjectValue(obj)
}

func ruleLabelValue(label core.TriageRuleLabel) core.Value {
	obj := core.NewOrderedObject(
		core.Field{Key: "id", Value: ptrIntValue(label.ID)},
		core.Field{Key: "axe", Value: core.StringValue(label.Axis)}, //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "cible", Value: label.Target.Clone()},       //nolint:misspell // internal key, translated at the boundary
	)
	if label.Implicit != "" {
		obj.Set("implicite", core.StringValue(label.Implicit)) //nolint:misspell // internal key, translated at the boundary
	}
	return core.ObjectValue(obj)
}

func toHandleAwaiting(native nativeRead, ctx context.Context, parsed leafParse, opts store.ToHandleOptions, wantJSON bool, stdout, stderr io.Writer) int {
	tr := native.rt.tr
	sinceISO := core.ToUTCISO(native.now.AddDate(0, 0, -30))
	if parsed.sinceSet {
		at, err := core.ParseHuman(parsed.since, native.rt.loc)
		if err != nil {
			return failUsage(native, "a-traiter", tr.T("msg.services_etat.th_bad_since", //nolint:misspell // internal command name, shared with Python
				core.StringParam("valeur", parsed.since)), wantJSON, stdout, stderr)
		}
		sinceISO = core.ToUTCISO(at)
	}
	result, err := native.db.ToHandleAwaiting(ctx, sinceISO, opts)
	if err != nil {
		return failUsage(native, "a-traiter", err.Error(), wantJSON, stdout, stderr) //nolint:misspell // internal command name, shared with Python
	}
	entries := make([]core.Value, len(result.Entries))
	for i, entry := range result.Entries {
		entries[i] = awaitingEntryValue(entry, native)
	}
	cases := make([]core.Value, len(result.Cases))
	for i, entry := range result.Cases {
		cases[i] = waitingCaseValue(entry, native)
	}
	data := core.ObjectValue(core.NewOrderedObject(
		core.Field{Key: "depuis_paris", Value: core.StringValue(result.SinceLocal)}, //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "total", Value: core.IntValue(int64(result.Total))},
		core.Field{Key: "attente_reponse", Value: core.ListValue(entries)}, //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "dossiers", Value: core.ListValue(cases)},          //nolint:misspell // internal key, translated at the boundary
	))
	if wantJSON {
		return writeToHandle(native, data, nil, wantJSON, stdout, stderr)
	}
	return writeScreenLines(native, awaitingScreen(result, native), "", stdout, stderr)
}

func awaitingEntryValue(entry core.LastWordEntry, native nativeRead) core.Value {
	obj := core.NewOrderedObject(
		core.Field{Key: "conversation", Value: core.IntValue(entry.Conversation)},
		core.Field{Key: "titre", Value: nullableTextValue(entry.Title)},           //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "canal_type", Value: core.StringValue(entry.ChannelType)}, //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "dernier_mot", Value: core.StringValue(entry.LastWord)},   //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "mode", Value: nullableTextValue(entry.Mode)},
		core.Field{Key: "dernier_paris", Value: localTextValue(entry.LastAt, native.rt.loc)},        //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "depuis_jours", Value: intPtrValue(entry.SinceDays)},                        //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "dossier", Value: ptrIntValue(entry.CaseID)},                                //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "echeance_paris", Value: localTextValue(entry.CaseDeadline, native.rt.loc)}, //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "jours_ouvres", Value: intPtrValue(entry.WorkingDays)},                      //nolint:misspell // internal key, translated at the boundary
	)
	return core.ObjectValue(obj)
}

func waitingCaseValue(entry core.WaitingCase, native nativeRead) core.Value {
	return core.ObjectValue(core.NewOrderedObject(
		core.Field{Key: "dossier", Value: core.IntValue(entry.CaseID)},                          //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "titre", Value: core.StringValue(entry.Title)},                          //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "dossier_etat", Value: core.StringValue(entry.CaseState)},               //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "echeance_paris", Value: localTextValue(entry.Deadline, native.rt.loc)}, //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "jours_ouvres", Value: intPtrValue(entry.WorkingDays)},                  //nolint:misspell // internal key, translated at the boundary
	))
}

func intPtrValue(value *int) core.Value {
	if value == nil {
		return core.NullValue()
	}
	return core.IntValue(int64(*value))
}

func toHandleCommandDecl() commandDecl {
	return commandDecl{options: []optDecl{
		{flag: "--checkpoint", dest: "checkpoint", kind: optText, help: "arg.a-traiter.point", metavar: "HH:MM|current", optionalValue: true},
		{flag: "--limit", dest: "limit", kind: optInt, help: "arg.limite"},
		{flag: "--all", dest: "all", kind: optFlag, help: "arg.toutes"},
		{flag: "--why", dest: "why", kind: optVariadic, help: "arg.a-traiter.pourquoi", metavar: "ID"},
		{flag: "--messages", dest: "messages", kind: optFlag, help: "arg.a-traiter.messages"},
		{flag: "--awaiting-reply", dest: "awaiting", kind: optFlag, help: "arg.a-traiter.attente-reponse"}, //nolint:misspell // locale key
		{flag: "--since", dest: "since", kind: optText, help: "arg.a-traiter.depuis"},
		{flag: "--space", dest: "space", kind: optText, help: "arg.a-traiter.espace"},
	}}
}
