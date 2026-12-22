// The native `brief` views (issue #402): `--today` and `--meeting REF` over the local store
// (the triage-backed sections included), and the drafting forms (issue #485): --message,
// --person, --conversation, --topic, --space and --moment give the `a_savoir` block read-only.
// `--about` (issue #583) answers over the local search of the history.
package main

import (
	"context"
	"io"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// runBrief answers the bare `brief` command.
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
	if err := briefReachRefusal(native, &parsed); err != nil {
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	ctx := context.Background()
	if parsed.has("propos") {
		return briefAboutVerb(native, &parsed, internal, wantJSON, stdout, stderr)
	}
	if parsed.flag("aujourdhui") { //nolint:misspell // internal dest name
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
		if wantJSON {
			return succeed(native, internal, briefDayValue(result, native), nil, wantJSON, stdout, stderr)
		}
		return writeScreenLines(native, briefDayScreen(result, native), "", stdout, stderr)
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

// briefReachRefusal refuses, to a key with a reach (#721), the brief forms that start from a person, a topic or
// free words: people and topics are not partitioned by space, so such a key meets them only through a message, a
// conversation or a meeting in its reach (#771, Q1). Nil without a reach.
func briefReachRefusal(native nativeRead, parsed *leafValues) error {
	if native.db.Reach() == nil || (!parsed.has("propos") && !parsed.has("personne") && !parsed.has("sujet")) { //nolint:misspell // internal dest names
		return nil
	}
	return core.OutsideReachError("a client key with a reach briefs from a message, a conversation, a meeting or " +
		"--today, never from --about, --person or --topic")
}

// briefDayValue is the answer of `brief --today` (`vue_jour`), sections in the reference order.
func briefDayValue(result store.BriefDayResult, native nativeRead) core.Value {
	obj := core.NewOrderedObject(
		fld("vue", core.StringValue(result.View)),             //nolint:misspell // internal key, translated at the boundary
		fld("consigne", core.StringValue(result.Instruction)), //nolint:misspell // internal key, translated at the boundary
	)
	if result.Onboarding != nil {
		obj.Set("mise_en_service", onboardingValue(*result.Onboarding, native)) //nolint:misspell // internal key, translated at the boundary
	}
	obj.Set("maintenant", nullableTextValue(result.NowLocal)) //nolint:misspell // internal key, translated at the boundary
	collected := make([]core.Value, len(result.LastCollected))
	for i, line := range result.LastCollected {
		collected[i] = objectOf(
			fld("connecteur", core.StringValue(line.Connector)), //nolint:misspell // internal key, translated at the boundary
			fld("le", nullableTextValue(line.AtLocal)),          //nolint:misspell // internal key, translated at the boundary
		)
	}
	obj.Set("derniere_collecte", core.ListValue(collected)) //nolint:misspell // internal key, translated at the boundary
	if len(result.Urgencies) > 0 {
		obj.Set("urgences", strListValue(result.Urgencies)) //nolint:misspell // internal key, translated at the boundary
	}
	if result.MoreUrgencies != nil {
		obj.Set("urgences_autres", core.StringValue(*result.MoreUrgencies)) //nolint:misspell // internal key, translated at the boundary
	}
	if len(result.Agenda) > 0 {
		agenda := make([]core.Value, len(result.Agenda))
		for i, line := range result.Agenda {
			agenda[i] = briefAgendaLineValue(line)
		}
		obj.Set("agenda", core.ListValue(agenda))
	}
	if result.MoreMeetings != nil {
		obj.Set("agenda_autres", core.StringValue(*result.MoreMeetings)) //nolint:misspell // internal key, translated at the boundary
	}
	obj.Set("points_total", core.IntValue(int64(result.OpenTotal))) //nolint:misspell // internal key, translated at the boundary
	points := make([]core.Value, len(result.OpenPoints))
	for i, point := range result.OpenPoints {
		points[i] = briefPointValue(point)
	}
	obj.Set("points", core.ListValue(points)) //nolint:misspell // internal key, translated at the boundary
	if result.MoreOpenPoints != nil {
		obj.Set("points_autres", core.StringValue(*result.MoreOpenPoints)) //nolint:misspell // internal key, translated at the boundary
	}
	if result.DeferredQualification != nil {
		obj.Set("qualification_differee", deferredValue(*result.DeferredQualification)) //nolint:misspell // internal key, translated at the boundary
	}
	if len(result.Cases) > 0 {
		cases := make([]core.Value, len(result.Cases))
		for i, line := range result.Cases {
			cases[i] = objectOf(
				fld("dossier", core.IntValue(line.CaseID)),   //nolint:misspell // internal key, translated at the boundary
				fld("titre", core.StringValue(line.Title)),   //nolint:misspell // internal key, translated at the boundary
				fld("raison", core.StringValue(line.Reason)), //nolint:misspell // internal key, translated at the boundary
			)
		}
		obj.Set("dossiers", core.ListValue(cases)) //nolint:misspell // internal key, translated at the boundary
	}
	if result.MoreCases != nil {
		obj.Set("dossiers_autres", core.StringValue(*result.MoreCases)) //nolint:misspell // internal key, translated at the boundary
	}
	if len(result.FollowUps) > 0 {
		values := make([]core.Value, len(result.FollowUps))
		for i, suite := range result.FollowUps {
			values[i] = suiteValue(suite)
		}
		obj.Set("suites", core.ListValue(values)) //nolint:misspell // internal key, translated at the boundary
	}
	if result.MoreFollowUps != nil {
		obj.Set("suites_autres", core.StringValue(*result.MoreFollowUps)) //nolint:misspell // internal key, translated at the boundary
	}
	if len(result.ClosedNoReply) > 0 {
		values := make([]core.Value, len(result.ClosedNoReply))
		for i, entry := range result.ClosedNoReply {
			values[i] = noReplyValue(entry)
		}
		obj.Set("clos_sans_reponse", core.ListValue(values)) //nolint:misspell // internal key, translated at the boundary
	}
	if result.MoreClosedNoReply != nil {
		obj.Set("clos_autres", core.StringValue(*result.MoreClosedNoReply)) //nolint:misspell // internal key, translated at the boundary
	}
	if len(result.Awaiting) > 0 {
		values := make([]core.Value, len(result.Awaiting))
		for i, entry := range result.Awaiting {
			values[i] = objectOf(
				fld("conversation", ptrIntValue(entry.Conversation)),
				fld("titre", nullableTextValue(entry.Title)), //nolint:misspell // internal key, translated at the boundary
				fld("le", nullableTextValue(entry.AtLocal)),  //nolint:misspell // internal key, translated at the boundary
			)
		}
		obj.Set("attente", core.ListValue(values)) //nolint:misspell // internal key, translated at the boundary
	}
	if result.MoreAwaiting != nil {
		obj.Set("attente_autres", core.StringValue(*result.MoreAwaiting)) //nolint:misspell // internal key, translated at the boundary
	}
	if len(result.ToRead) > 0 {
		values := make([]core.Value, len(result.ToRead))
		for i, entry := range result.ToRead {
			values[i] = objectOf(
				fld("conversation", ptrIntValue(entry.Conversation)),
				fld("titre", nullableTextValue(entry.Title)), //nolint:misspell // internal key, translated at the boundary
			)
		}
		obj.Set("a_lire", core.ListValue(values)) //nolint:misspell // internal key, translated at the boundary
	}
	if result.MoreToRead != nil {
		obj.Set("a_lire_autres", core.StringValue(*result.MoreToRead)) //nolint:misspell // internal key, translated at the boundary
	}
	if len(result.Drafts) > 0 {
		values := make([]core.Value, len(result.Drafts))
		for i, draft := range result.Drafts {
			values[i] = objectOf(
				fld("proposition", core.IntValue(draft.Proposal)),         //nolint:misspell // internal key, translated at the boundary
				fld("destinataires", nullableTextValue(draft.Recipients)), //nolint:misspell // internal key, translated at the boundary
			)
		}
		obj.Set("brouillons", core.ListValue(values)) //nolint:misspell // internal key, translated at the boundary
	}
	if result.MoreDrafts != nil {
		obj.Set("brouillons_autres", core.StringValue(*result.MoreDrafts)) //nolint:misspell // internal key, translated at the boundary
	}
	obj.Set("regles", briefRulesValue(result.Rules)) //nolint:misspell // internal key, translated at the boundary
	if result.MoreRules != nil {
		obj.Set("regles_autres", core.StringValue(*result.MoreRules)) //nolint:misspell // internal key, translated at the boundary
	}
	obj.Set("en_entier", core.StringValue(result.InFull)) //nolint:misspell // internal key, translated at the boundary
	return core.ObjectValue(obj)
}

// briefAgendaLineValue is one meeting of the day (`_agenda`).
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

// briefPointValue is one open point of the day (`_point`).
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

// briefMessageValue is one message of a brief (`_message`).
func briefMessageValue(line store.BriefMessageLine) core.Value {
	return objectOf(
		fld("id", core.IntValue(line.ID)),
		fld("auteur", core.StringValue(line.Author)),   //nolint:misspell // internal key, translated at the boundary
		fld("le", core.StringValue(line.AtLocal)),      //nolint:misspell // internal key, translated at the boundary
		fld("extrait", core.StringValue(line.Excerpt)), //nolint:misspell // internal key, translated at the boundary
	)
}

// briefRulesValue is the rules shown in a brief view.
func briefRulesValue(lines []store.BriefRuleLine) core.Value {
	values := make([]core.Value, len(lines))
	for i, line := range lines {
		obj := core.NewOrderedObject(
			fld("id", core.IntValue(line.ID)),
			fld("texte", core.StringValue(line.Text)), //nolint:misspell // internal key, translated at the boundary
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

// --- meeting ---

// briefMeetingValue is the answer of `brief --meeting REF` (`vue_reunion`).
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

// briefPersonValue is one person of the meeting view (`_personnes`).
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

// briefCommandDecl declares the options of `brief`.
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
