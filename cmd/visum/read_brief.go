package main

import (
	"context"
	"io"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

func runBrief(argv []string, req request, prog0 string, stdout, stderr io.Writer) int {
	before, invalidBefore := parseBeforeGlobals(argv, req.index)
	if invalidBefore != "" {
		return writeUsage(argv, nil, invalidActorReason(invalidBefore), stdout, stderr)
	}
	const internal = "brief"
	const public = "brief"
	tokens := argv[req.index+1:]
	// Only what spots --help before the hand-over: the full rendering reads the catalogue.
	if parseCommandArgs(tokens, before, commandDecl{}).help {
		return writeHelp(argv, public, stdout, stderr)
	}
	decl := briefCommandDecl()
	parsed := parseCommandArgs(tokens, before, decl)
	if parsed.help {
		return writeHelp(argv, public, stdout, stderr)
	}
	if parsed.missingOpt != "" {
		expected := "expected one argument"
		if parsed.missingOpt == "--about" {
			expected = "expected at least one argument"
		}
		return writeUsage(argv, stringPointer(public), "argument "+parsed.missingOpt+": "+expected, stdout, stderr)
	}
	if parsed.invalidAs != "" {
		return writeUsage(argv, stringPointer(public), invalidActorReason(parsed.invalidAs), stdout, stderr)
	}
	if parsed.errReason != "" {
		return writeUsage(argv, stringPointer(public), parsed.errReason, stdout, stderr)
	}
	if len(parsed.unknown) > 0 {
		return writeUsage(argv, nil, unrecognizedReason(parsed.unknown), stdout, stderr)
	}
	wantJSON := parsed.globals.json
	native, code, ok := openNativeRead(prog0, internal, argv, parsed.globals, wantJSON, stdout, stderr)
	if !ok {
		return code
	}
	defer func() { _ = native.db.Close() }()
	ctx := context.Background()
	if parsed.has("propos") {
		return briefAboutVerb(native, &parsed, internal, wantJSON, stdout, stderr)
	}
	if parsed.flag("aujourdhui") { //nolint:misspell // internal dest name
		return briefDayVerb(ctx, native, &parsed, internal, wantJSON, stdout, stderr)
	}
	if parsed.has("reunion") { //nolint:misspell // internal dest name
		result, err := native.db.BriefMeeting(ctx, parsed.text("reunion"), nowISO(native), native.rt.loc, native.rt.tr) //nolint:misspell // internal dest name
		if err != nil {
			return agendaFailure(native, internal, err, wantJSON, stdout, stderr)
		}
		if wantJSON {
			return succeed(native, internal, briefMeetingValue(result), nil, wantJSON, stdout, stderr)
		}
		return writeScreenLines(native, briefMeetingScreen(result, native), "", stdout, stderr)
	}
	if briefFormsWanted(&parsed) {
		return briefFormVerb(native, &parsed, internal, wantJSON, stdout, stderr)
	}
	reason := native.rt.tr.T("msg.services_brief.about_what") //nolint:misspell // internal message key
	return failUsage(native, internal, reason, wantJSON, stdout, stderr)
}

func briefDayVerb(ctx context.Context, native nativeRead, parsed *leafValues, internal string,
	wantJSON bool, stdout, stderr io.Writer) int {
	scope, code, done := spaceScopeOf(native, parsed.has("espace"), parsed.text("espace"), internal, wantJSON, stdout, stderr) //nolint:misspell // internal dest name
	if done {
		return code
	}
	if err := seeWakeups(ctx, native, parsed.globals); err != nil {
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	result, err := native.db.BriefDayIn(ctx, nowISO(native), native.rt.loc, native.rt.tr, scope)
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	trial, err := trialDatabase(ctx, native)
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	for i := range result.SentToday {
		result.SentToday[i].Simulated = trial
	}
	said := ""
	if result.DeferredQualification != nil {
		said = native.rt.tr.AdviseCommands(result.DeferredQualification.NextCommands)
	}
	if wantJSON {
		return succeed(native, internal, briefDayValue(result, native), nonEmptyWarnings(said), wantJSON, stdout, stderr)
	}
	return writeScreenLines(native, briefDayScreen(result, native), said, stdout, stderr)
}

func briefDayValue(result store.BriefDayResult, native nativeRead) core.Value {
	obj := core.NewOrderedObject(
		fld("vue", core.StringValue(result.View)),             //nolint:misspell // internal key, translated at the boundary
		fld("consigne", core.StringValue(result.Instruction)), //nolint:misspell // internal key, translated at the boundary
	)
	if result.Onboarding != nil {
		obj.Set("mise_en_service", onboardingValue(*result.Onboarding, native)) //nolint:misspell // internal key, translated at the boundary
	}
	obj.Set("maintenant", nullableTextValue(result.NowLocal))                               //nolint:misspell // internal key, translated at the boundary
	obj.Set("derniere_collecte", briefListValue(result.LastCollected, briefCollectedValue)) //nolint:misspell // internal key, translated at the boundary
	setBriefDayAgenda(&obj, result)
	setBriefDayPoints(&obj, result)
	setBriefDayFollowing(&obj, result)
	setBriefDayPending(&obj, result)
	obj.Set("regles", briefRulesValue(result.Rules))      //nolint:misspell // internal key, translated at the boundary
	setBriefMore(&obj, "regles_autres", result.MoreRules) //nolint:misspell // internal key, translated at the boundary
	obj.Set("en_entier", core.StringValue(result.InFull)) //nolint:misspell // internal key, translated at the boundary
	return core.ObjectValue(obj)
}

func setBriefDayAgenda(obj *core.OrderedObject, result store.BriefDayResult) {
	if len(result.Urgencies) > 0 {
		obj.Set("urgences", strListValue(result.Urgencies)) //nolint:misspell // internal key, translated at the boundary
	}
	setBriefMore(obj, "urgences_autres", result.MoreUrgencies) //nolint:misspell // internal key, translated at the boundary
	if len(result.Agenda) > 0 {
		obj.Set("agenda", briefListValue(result.Agenda, briefAgendaLineValue))
	}
	setBriefMore(obj, "agenda_autres", result.MoreMeetings) //nolint:misspell // internal key, translated at the boundary
}

func setBriefDayPoints(obj *core.OrderedObject, result store.BriefDayResult) {
	obj.Set("points_total", core.IntValue(int64(result.OpenTotal)))       //nolint:misspell // internal key, translated at the boundary
	obj.Set("points", briefListValue(result.OpenPoints, briefPointValue)) //nolint:misspell // internal key, translated at the boundary
	setBriefMore(obj, "points_autres", result.MoreOpenPoints)             //nolint:misspell // internal key, translated at the boundary
	if result.DeferredQualification != nil {
		obj.Set("qualification_differee", deferredValue(*result.DeferredQualification)) //nolint:misspell // internal key, translated at the boundary
	}
}

func setBriefDayFollowing(obj *core.OrderedObject, result store.BriefDayResult) {
	if len(result.Cases) > 0 {
		obj.Set("dossiers", briefListValue(result.Cases, briefCaseValue)) //nolint:misspell // internal key, translated at the boundary
	}
	setBriefMore(obj, "dossiers_autres", result.MoreCases) //nolint:misspell // internal key, translated at the boundary
	if len(result.FollowUps) > 0 {
		obj.Set("suites", briefListValue(result.FollowUps, suiteValue)) //nolint:misspell // internal key, translated at the boundary
	}
	setBriefMore(obj, "suites_autres", result.MoreFollowUps) //nolint:misspell // internal key, translated at the boundary
	if len(result.ClosedNoReply) > 0 {
		obj.Set("clos_sans_reponse", briefListValue(result.ClosedNoReply, noReplyValue)) //nolint:misspell // internal key, translated at the boundary
	}
	setBriefMore(obj, "clos_autres", result.MoreClosedNoReply) //nolint:misspell // internal key, translated at the boundary
}

func setBriefDayPending(obj *core.OrderedObject, result store.BriefDayResult) {
	if len(result.Awaiting) > 0 {
		obj.Set("attente", briefListValue(result.Awaiting, briefAwaitingValue)) //nolint:misspell // internal key, translated at the boundary
	}
	setBriefMore(obj, "attente_autres", result.MoreAwaiting) //nolint:misspell // internal key, translated at the boundary
	if len(result.ToRead) > 0 {
		obj.Set("a_lire", briefListValue(result.ToRead, briefToReadValue)) //nolint:misspell // internal key, translated at the boundary
	}
	setBriefMore(obj, "a_lire_autres", result.MoreToRead) //nolint:misspell // internal key, translated at the boundary
	if len(result.Drafts) > 0 {
		obj.Set("brouillons", briefListValue(result.Drafts, briefDraftValue)) //nolint:misspell // internal key, translated at the boundary
	}
	setBriefMore(obj, "brouillons_autres", result.MoreDrafts) //nolint:misspell // internal key, translated at the boundary
	if len(result.SentToday) > 0 {
		obj.Set("envoyes_du_jour", briefListValue(result.SentToday, briefSentValue)) //nolint:misspell // internal key, translated at the boundary
	}
	setBriefMore(obj, "envoyes_du_jour_autres", result.MoreSentToday) //nolint:misspell // internal key, translated at the boundary
}

func briefListValue[T any](items []T, value func(T) core.Value) core.Value {
	values := make([]core.Value, len(items))
	for i, item := range items {
		values[i] = value(item)
	}
	return core.ListValue(values)
}

func setBriefMore(obj *core.OrderedObject, key string, more *string) {
	if more != nil {
		obj.Set(key, core.StringValue(*more))
	}
}

func briefCollectedValue(line store.BriefSourceLine) core.Value {
	return objectOf(
		fld("connecteur", core.StringValue(line.Connector)), //nolint:misspell // internal key, translated at the boundary
		fld("le", nullableTextValue(line.AtLocal)),          //nolint:misspell // internal key, translated at the boundary
	)
}

func briefCaseValue(line store.BriefCaseDayLine) core.Value {
	return objectOf(
		fld("dossier", core.IntValue(line.CaseID)),   //nolint:misspell // internal key, translated at the boundary
		fld("titre", core.StringValue(line.Title)),   //nolint:misspell // internal key, translated at the boundary
		fld("raison", core.StringValue(line.Reason)), //nolint:misspell // internal key, translated at the boundary
	)
}

func briefAwaitingValue(entry store.BriefAwaitingLine) core.Value {
	return objectOf(
		fld("conversation", ptrIntValue(entry.Conversation)),
		fld("titre", nullableTextValue(entry.Title)), //nolint:misspell // internal key, translated at the boundary
		fld("le", nullableTextValue(entry.AtLocal)),  //nolint:misspell // internal key, translated at the boundary
	)
}

func briefToReadValue(entry store.BriefToReadLine) core.Value {
	return objectOf(
		fld("conversation", ptrIntValue(entry.Conversation)),
		fld("titre", nullableTextValue(entry.Title)), //nolint:misspell // internal key, translated at the boundary
	)
}

func briefDraftValue(draft store.BriefDraftLine) core.Value {
	obj := core.NewOrderedObject(
		fld("proposition", core.IntValue(draft.Proposal)),         //nolint:misspell // internal key, translated at the boundary
		fld("destinataires", nullableTextValue(draft.Recipients)), //nolint:misspell // internal key, translated at the boundary
	)
	if draft.Note != "" {
		obj.Set("note", core.StringValue(draft.Note))
	}
	return core.ObjectValue(obj)
}

func briefSentValue(line store.BriefSentLine) core.Value {
	return objectOf(
		fld("proposition", ptrIntValue(line.Proposal)),           //nolint:misspell // internal key, translated at the boundary
		fld("destinataires", nullableTextValue(line.Recipients)), //nolint:misspell // internal key, translated at the boundary
		fld("le", nullableTextValue(line.AtLocal)),               //nolint:misspell // internal key, translated at the boundary
		fld("simule", core.BoolValue(line.Simulated)),            //nolint:misspell // internal key, translated at the boundary
	)
}

func briefAgendaLineValue(line store.BriefAgendaLine) core.Value {
	obj := core.NewOrderedObject(
		fld("id", core.IntValue(line.ID)),
		fld("debut_paris", nullableTextValue(line.StartLocal)), //nolint:misspell // internal key, translated at the boundary
		fld("fin_paris", nullableTextValue(line.EndLocal)),     //nolint:misspell // internal key, translated at the boundary
		fld("sujet", nullableTextValue(line.Subject)),          //nolint:misspell // internal key, translated at the boundary
		fld("organisateur", nullableTextValue(line.Organizer)), //nolint:misspell // internal key, translated at the boundary
		fld("toute_journee", core.BoolValue(line.AllDay)),      //nolint:misspell // internal key, translated at the boundary
		fld("annule", core.BoolValue(line.Cancelled)),          //nolint:misspell // internal key, translated at the boundary
	)
	if line.Block != nil && *line.Block {
		obj.Set("bloc", core.BoolValue(true)) //nolint:misspell // internal key, translated at the boundary
	}
	if line.Decision != nil {
		decision := core.NewOrderedObject(
			fld("decision", core.StringValue(line.Decision.Decision)),
			fld("libelle", core.StringValue(line.Decision.Label)), //nolint:misspell // internal key, translated at the boundary
			fld("source", core.StringValue(line.Decision.Source)),
		)
		if line.Decision.Reason != nil && *line.Decision.Reason != "" {
			decision.Set("raison", core.StringValue(*line.Decision.Reason)) //nolint:misspell // internal key, translated at the boundary
		}
		obj.Set("decision", core.ObjectValue(decision))
	}
	if len(line.ConflictsWith) > 0 {
		obj.Set("en_conflit_avec", int64ListValue(line.ConflictsWith)) //nolint:misspell // internal key, translated at the boundary
	}
	return core.ObjectValue(obj)
}

func briefPointValue(point store.BriefPointLine) core.Value {
	obj := core.NewOrderedObject(
		fld("conversation", ptrIntValue(point.Conversation)),
		fld("titre", nullableTextValue(point.Title)),           //nolint:misspell // internal key, translated at the boundary
		fld("canal_type", core.StringValue(point.ChannelType)), //nolint:misspell // internal key, translated at the boundary
		fld("etat", core.StringValue(point.State)),             //nolint:misspell // internal key, translated at the boundary
		fld("urgence", core.StringValue(point.Urgency)),        //nolint:misspell // internal key, translated at the boundary
		fld("messages", core.IntValue(int64(point.Messages))),
		fld("dernier_message", briefMessageValue(point.LastMessage)), //nolint:misspell // internal key, translated at the boundary
	)
	if point.OwnerLastWord != nil {
		obj.Set("dernier_mot_titulaire", briefMessageValue(*point.OwnerLastWord)) //nolint:misspell // internal key, translated at the boundary
	}
	if point.Proposal != nil {
		obj.Set("proposition", core.IntValue(*point.Proposal)) //nolint:misspell // internal key, translated at the boundary
	}
	if point.ToDo != nil {
		obj.Set("a_faire", core.StringValue(*point.ToDo)) //nolint:misspell // internal key, translated at the boundary
	}
	if point.Ticket != nil {
		obj.Set("ticket", core.StringValue(*point.Ticket))
	}
	return core.ObjectValue(obj)
}

func briefMessageValue(line store.BriefMessageLine) core.Value {
	return objectOf(
		fld("id", core.IntValue(line.ID)),
		fld("auteur", core.StringValue(line.Author)),   //nolint:misspell // internal key, translated at the boundary
		fld("le", core.StringValue(line.AtLocal)),      //nolint:misspell // internal key, translated at the boundary
		fld("extrait", core.StringValue(line.Excerpt)), //nolint:misspell // internal key, translated at the boundary
	)
}

func briefRulesValue(lines []store.BriefRuleLine) core.Value {
	values := make([]core.Value, len(lines))
	for i, line := range lines {
		obj := core.NewOrderedObject(
			fld("id", core.IntValue(line.ID)),
			fld("texte", core.StringValue(line.Text)), //nolint:misspell // internal key, translated at the boundary
			fld("source", core.StringValue(line.Source)),
		)
		if line.ToSort {
			obj.Set("a_trier", core.BoolValue(true)) //nolint:misspell // internal key, translated at the boundary
		}
		if line.EndsAt != nil {
			obj.Set("fin_le", core.StringValue(*line.EndsAt)) //nolint:misspell // internal key, translated at the boundary
		}
		values[i] = core.ObjectValue(obj)
	}
	return core.ListValue(values)
}

func briefMeetingValue(result store.BriefMeetingResult) core.Value {
	obj := core.NewOrderedObject(fld("vue", core.StringValue(result.View))) //nolint:misspell // internal key, translated at the boundary
	var decision = core.NullValue()
	if result.Event.Decision != nil {
		d := result.Event.Decision
		decision = objectOf(
			fld("id", core.IntValue(d.ID)),
			fld("decision", core.StringValue(d.Decision)),
			fld("libelle", core.StringValue(d.Label)), //nolint:misspell // internal key, translated at the boundary
			fld("source", core.StringValue(d.Source)),
			fld("raison", nullableTextValue(d.Reason)),           //nolint:misspell // internal key, translated at the boundary
			fld("depuis_paris", nullableTextValue(d.SinceLocal)), //nolint:misspell // internal key, translated at the boundary
			fld("portee", core.StringValue(d.Scope)),             //nolint:misspell // internal key, translated at the boundary
		)
	}
	obj.Set("evenement", objectOf( //nolint:misspell // internal key, translated at the boundary
		fld("id", core.IntValue(result.Event.ID)),
		fld("sujet", nullableTextValue(result.Event.Subject)),                 //nolint:misspell // internal key, translated at the boundary
		fld("debut_paris", nullableTextValue(result.Event.StartLocal)),        //nolint:misspell // internal key, translated at the boundary
		fld("fin_paris", nullableTextValue(result.Event.EndLocal)),            //nolint:misspell // internal key, translated at the boundary
		fld("annule", core.BoolValue(result.Event.Cancelled)),                 //nolint:misspell // internal key, translated at the boundary
		fld("organisateur", nullableTextValue(result.Event.Organizer)),        //nolint:misspell // internal key, translated at the boundary
		fld("reponse_titulaire", nullableTextValue(result.Event.OwnerAnswer)), //nolint:misspell // internal key, translated at the boundary
		fld("decision", decision),
	))
	attendees := make([]core.Value, len(result.Attendees))
	for i, attendee := range result.Attendees {
		entry := core.NewOrderedObject(
			fld("nom", core.StringValue(attendee.Name)), //nolint:misspell // internal key, translated at the boundary
		)
		if attendee.Answer != nil {
			entry.Set("reponse", core.StringValue(*attendee.Answer)) //nolint:misspell // internal key, translated at the boundary
		}
		if attendee.Role != nil {
			entry.Set("role", core.StringValue(*attendee.Role))
		}
		attendees[i] = core.ObjectValue(entry)
	}
	obj.Set("presents", core.ListValue(attendees)) //nolint:misspell // internal key, translated at the boundary
	if result.MoreAttendees != nil {
		obj.Set("presents_autres", core.StringValue(*result.MoreAttendees)) //nolint:misspell // internal key, translated at the boundary
	}
	if result.NoExchanges != nil {
		obj.Set("sans_echanges", core.StringValue(*result.NoExchanges)) //nolint:misspell // internal key, translated at the boundary
	} else {
		people := make([]core.Value, len(result.People))
		for i, person := range result.People {
			people[i] = briefPersonValue(person)
		}
		obj.Set("personnes", core.ListValue(people)) //nolint:misspell // internal key, translated at the boundary
		if result.MorePeople != nil {
			obj.Set("personnes_autres", core.StringValue(*result.MorePeople)) //nolint:misspell // internal key, translated at the boundary
		}
	}
	obj.Set("regles", briefRulesValue(result.Rules)) //nolint:misspell // internal key, translated at the boundary
	if result.MoreRules != nil {
		obj.Set("regles_autres", core.StringValue(*result.MoreRules)) //nolint:misspell // internal key, translated at the boundary
	}
	return core.ObjectValue(obj)
}

func briefPersonValue(person store.BriefPersonLine) core.Value {
	obj := core.NewOrderedObject(
		fld("id", core.IntValue(person.ID)),
		fld("nom", core.StringValue(person.Name)),  //nolint:misspell // internal key, translated at the boundary
		fld("slug", core.StringValue(person.Slug)), //nolint:misspell // internal key, shared with Python
	)
	if len(person.Exchanges) > 0 {
		values := make([]core.Value, len(person.Exchanges))
		for i, line := range person.Exchanges {
			values[i] = briefMessageValue(line)
		}
		obj.Set("echanges", core.ListValue(values)) //nolint:misspell // internal key, translated at the boundary
	}
	if len(person.OpenMessages) > 0 {
		obj.Set("ouverts", int64ListValue(person.OpenMessages)) //nolint:misspell // internal key, translated at the boundary
	}
	if len(person.Cases) > 0 {
		values := make([]core.Value, len(person.Cases))
		for i, ref := range person.Cases {
			values[i] = objectOf(
				fld("id", core.IntValue(ref.ID)),
				fld("titre", nullableTextValue(ref.Title)), //nolint:misspell // internal key, translated at the boundary
			)
		}
		obj.Set("dossiers", core.ListValue(values)) //nolint:misspell // internal key, translated at the boundary
	}
	return core.ObjectValue(obj)
}

func briefCommandDecl() commandDecl {
	return commandDecl{options: []optDecl{
		{flag: "--today", dest: "aujourdhui", kind: optFlag, help: "arg.brief.aujourdhui"}, //nolint:misspell // internal dest name
		{flag: "--meeting", dest: "reunion", kind: optText, help: "arg.brief.reunion"},     //nolint:misspell // internal dest name
		{flag: "--about", dest: "propos", kind: optVariadic, help: "arg.brief.propos"},
		{flag: "--message", dest: "message", kind: optText, help: "arg.brief.message"},
		{flag: "--person", dest: "personne", kind: optAppendText, help: "arg.brief.personne"},
		{flag: "--conversation", dest: "discussion", kind: optText, help: "arg.brief.discussion"},
		{flag: "--topic", dest: "sujet", kind: optText, help: "arg.brief.sujet"},
		{flag: "--space", dest: "espace", kind: optText, help: "arg.brief.espace"},
		{flag: "--moment", dest: "moment", kind: optAppendChoice, choices: core.RuleMoments, help: "arg.brief.moment"},
	}}
}
