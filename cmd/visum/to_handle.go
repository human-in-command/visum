// The native `visum to-handle` command (from `a_traiter` in `services_etat.py`): the
// conversations that need the owner, one line each, in sections — or one line per message
// with `--messages`, the explained state with `--why`, the awaiting-reply view, and the
// checkpoint summary with `--checkpoint`. Strictly read-only in every form: nothing is
// marked or advanced by reading. Every checkpoint runs natively, the first of the day
// included: its agenda block (`agenda_8h`) is wired from the agenda morning point.
package main

import (
	"context"
	"io"
	"strconv"
	"strings"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// ptrIntValue is an integer value, or null when the pointer is nil.
func ptrIntValue(id *int64) core.Value {
	if id == nil {
		return core.NullValue()
	}
	return core.IntValue(*id)
}

// strListValue is a list of string values.
func strListValue(items []string) core.Value {
	values := make([]core.Value, len(items))
	for i, item := range items {
		values[i] = core.StringValue(item)
	}
	return core.ListValue(values)
}

// confIntValue reads an integer setting of a configuration section, with its default.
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

// learningOptionsOf carries the learning configuration of one call into the store options.
func learningOptionsOf(native nativeRead, opts *store.ToHandleOptions) {
	opts.LearningWindowDays = confIntValue(native.conf, "apprentissage", "fenetre_jours", core.LearningWindowDays)
	opts.LearningCap = confIntValue(native.conf, "apprentissage", "plafond", core.LearningDefaultCap)
	opts.LearningIntervalDays = confIntValue(native.conf, "apprentissage", "intervalle_jours", core.LearningMaintenanceIntervalDays)
	opts.EmbeddingModel = strings.TrimSpace(native.conf.Opt("recherche", "modele"))
	if opts.EmbeddingModel == "" {
		opts.EmbeddingModel = "multilingual-e5-small"
	}
}

// runToHandle answers `to-handle` natively in its four views.
func runToHandle(argv []string, req request, prog0 string, stdout, stderr io.Writer) int {
	before, invalidBefore := parseBeforeGlobals(argv, req.index)
	if invalidBefore != "" {
		return writeUsage(argv, nil, invalidActorReason(invalidBefore), stdout, stderr)
	}
	const internal = "a-traiter" //nolint:misspell // internal command name, translated at the boundary
	const public = "to-handle"
	spec := leafSpec{allowAll: true, allowLimit: true, allowCheckpoint: true,
		allowWhy: true, allowMessages: true, allowAwaiting: true, allowSince: true, allowSpace: true}
	parsed := parseLeaf(argv[req.index+1:], before, spec)
	if parsed.help {
		return writeHelp(argv, "to-handle", stdout, stderr)
	}
	if parsed.missingOpt != "" {
		return writeUsage(argv, stringPointer(public),
			"argument "+parsed.missingOpt+": expected one argument", stdout, stderr)
	}
	if parsed.invalidAs != "" {
		return writeUsage(argv, stringPointer(public), invalidActorReason(parsed.invalidAs), stdout, stderr)
	}
	if parsed.whyMissing {
		return writeUsage(argv, stringPointer(public),
			"argument --why: expected at least one argument", stdout, stderr)
	}
	if unrecognized := append(append([]string{}, parsed.unknown...), parsed.positionals...); len(unrecognized) > 0 {
		return writeUsage(argv, nil, unrecognizedReason(unrecognized), stdout, stderr)
	}
	whyIDs := make([]int64, 0, len(parsed.why))
	for _, token := range parsed.why {
		id, err := strconv.ParseInt(strings.TrimSpace(token), 10, 64)
		if err != nil {
			return writeUsage(argv, stringPointer(public),
				"argument --why: invalid int value: "+core.PythonRepr(token), stdout, stderr)
		}
		whyIDs = append(whyIDs, id)
	}
	limit := 50
	if parsed.limitSet {
		n, err := strconv.Atoi(strings.TrimSpace(parsed.limit))
		if err != nil {
			return writeUsage(argv, stringPointer(public),
				"argument --limit: invalid int value: "+core.PythonRepr(parsed.limit), stdout, stderr)
		}
		if n != 0 {
			limit = n
		}
	}
	wantJSON := parsed.globals.json
	native, code, ok := openNativeRead(prog0, internal, argv, parsed.globals, wantJSON, stdout, stderr)
	if !ok {
		return code
	}
	defer func() { _ = native.db.Close() }()
	if err := seeWakeups(context.Background(), native, parsed.globals); err != nil {
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	fail := func(reason string) int {
		return failUsage(native, internal, reason, wantJSON, stdout, stderr)
	}
	ctx := context.Background()
	tr := native.rt.tr
	opts := store.ToHandleOptions{
		NowISO: core.ToUTCISO(native.now), Location: native.rt.loc, Translator: tr,
		Limit: limit, All: parsed.all, DefaultMark: native.rt.conf.Opt("general", "marque_defaut"),
	}
	learningOptionsOf(native, &opts)
	// --why names its messages: --space cuts the lists only
	scope, code, done := spaceScopeOf(native, parsed.spaceSet, parsed.space, internal, wantJSON, stdout, stderr)
	if done {
		return code
	}
	opts.Space = scope
	label := ""
	if parsed.checkpointSet {
		table, err := core.ReadScheduleTable(native.conf)
		if err != nil {
			return writeFailure(internal, &core.AppError{Code: "config_invalide", Reason: err.Error()},
				native.now, native.rt.loc, tr, wantJSON, stdout, stderr)
		}
		if table, err = scheduleInReach(native, table); err != nil {
			return fail(err.Error())
		}
		accepted := table.AcceptCheckpoint(parsed.checkpoint)
		if accepted == "" {
			times := make([]string, 0)
			for _, tod := range table.AllCheckpointTimes() {
				times = append(times, core.FormatCheckpointTime(tod))
			}
			return fail(tr.T("msg.points.unknown_checkpoint",
				core.StringParam("valeur", parsed.checkpoint), core.StringParam("heures", strings.Join(times, ", "))))
		}
		opts.Schedule = table
		if accepted == "courant" {
			label = table.CurrentCheckpointLabel(native.now, native.rt.loc)
		} else {
			label = accepted
		}
	}
	if len(parsed.why) > 0 {
		return toHandleWhy(native, ctx, whyIDs, opts, wantJSON, stdout, stderr)
	}
	if parsed.awaiting {
		return toHandleAwaiting(native, ctx, parsed, opts, wantJSON, stdout, stderr)
	}
	if parsed.messages {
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
		data := toHandleMessagesData(result, native)
		return writeToHandle(native, data, nil, result.OnboardingWarn, wantJSON, stdout, stderr)
	}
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
			return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
		}
		for i := range result.Checkpoint.AutoReports {
			result.Checkpoint.AutoReports[i].Simulated = result.Checkpoint.AutoReports[i].Simulated || trial
		}
	}
	data := toHandleData(result, native)
	if wantJSON {
		return writeToHandle(native, data, nil, result.OnboardingWarn, wantJSON, stdout, stderr)
	}
	lines := toHandleScreen(result, native)
	if result.Checkpoint != nil { // what the checkpoint asks comes first: closing it marks the sends as reported
		lines = append(checkpointScreen(result.Checkpoint, native), lines...)
	}
	return writeScreenLines(native, lines, result.OnboardingWarn, stdout, stderr)
}

// writeScreenLines writes a custom text screen, then the warnings on stderr.
func writeScreenLines(native nativeRead, lines []string, warning string, stdout, stderr io.Writer) int {
	if err := writeTextErr(stdout, strings.Join(lines, "\n")+"\n"); err != nil {
		return exitCrash
	}
	if warning != "" {
		if _, err := io.WriteString(stderr, "! "+warning+"\n"); err != nil {
			return exitCrash
		}
	}
	return exitOK
}

// writeToHandle writes one to-handle answer: the envelope with --json, the generic rendering
// without (the conversations screen is rendered by the caller).
func writeToHandle(native nativeRead, data core.Value, _ []string, warning string, wantJSON bool, stdout, stderr io.Writer) int {
	warnings := []string{}
	if warning != "" {
		warnings = append(warnings, warning)
	}
	return writeSuccess("a-traiter", core.Translate(data, native.rt.tr), warnings, native.now, //nolint:misspell // internal command name, translated at the boundary
		native.rt.loc, native.rt.tr, native.rt.lang, wantJSON, stdout, stderr)
}

// toHandleWhy answers `to-handle --why ID…`.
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
	return writeToHandle(native, data, nil, "", wantJSON, stdout, stderr)
}

// whyValue is one explained state (`pourquoi`): the state fields, then id and status; a
// missing message keeps the reference order of its literal.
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

// mailWhyValue says how the rules read the mail fields: the DMARC verdict, and the fields ignored for lack of
// a pass. What a rule matched is in `matched`.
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

// ruleLabelValue is one follow-rule label (`libelle_regle`).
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

// toHandleAwaiting answers `to-handle --awaiting-reply [--since DATE]`.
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
		return writeToHandle(native, data, nil, "", wantJSON, stdout, stderr)
	}
	return writeScreenLines(native, awaitingScreen(result, native), "", stdout, stderr)
}

// awaitingEntryValue is one awaiting-reply entry (`awaited_reply`).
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

// waitingCaseValue is one waiting case without reasons (`_dossier_public`).
func waitingCaseValue(entry core.WaitingCase, native nativeRead) core.Value {
	return core.ObjectValue(core.NewOrderedObject(
		core.Field{Key: "dossier", Value: core.IntValue(entry.CaseID)},                          //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "titre", Value: core.StringValue(entry.Title)},                          //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "dossier_etat", Value: core.StringValue(entry.CaseState)},               //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "echeance_paris", Value: localTextValue(entry.Deadline, native.rt.loc)}, //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "jours_ouvres", Value: intPtrValue(entry.WorkingDays)},                  //nolint:misspell // internal key, translated at the boundary
	))
}

// intPtrValue is an integer value, or null when the pointer is nil.
func intPtrValue(value *int) core.Value {
	if value == nil {
		return core.NullValue()
	}
	return core.IntValue(int64(*value))
}

// toHandleCommandDecl declares the options `runToHandle` reads through parseLeaf.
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
