package main

import (
	"context"
	"errors"
	"io"
	"strings"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

func runAgenda(argv []string, req request, prog0 string, stdout, stderr io.Writer) int {
	if before, invalid := parseBeforeGlobals(argv, req.index); invalid == "" {
		group := readGroupVerb(argv[req.index+1:], before)
		if group.verb == "block" && !group.help && group.missingOpt == "" && group.invalidAs == "" {
			return runAgendaBlock(argv, prog0, req, group, stdout, stderr)
		}
	}
	return runGroup(argv, req, prog0, stdout, stderr, groupDeclOf("agenda"))
}

func runAgendaBlock(argv []string, prog0 string, req request, group groupVerb, stdout, stderr io.Writer) int {
	tokens := argv[req.index+1:]
	sub := readGroupVerb(tokens[group.at+1:], group.globals)
	if sub.help && sub.verb == "" {
		return writeHelp(argv, "agenda block", stdout, stderr)
	}
	if sub.missingOpt != "" {
		return writeUsage(argv, stringPointer("agenda block"),
			"argument "+sub.missingOpt+": expected one argument", stdout, stderr)
	}
	if sub.invalidAs != "" {
		return writeUsage(argv, stringPointer("agenda block"), invalidActorReason(sub.invalidAs), stdout, stderr)
	}
	if sub.verb == "" {
		if len(sub.unknown) > 0 {
			return writeUsage(argv, nil, unrecognizedReason(sub.unknown), stdout, stderr)
		}
		return writeVerbsRequired(argv, "agenda block", stdout, stderr)
	}
	public := "agenda block " + sub.verb
	leaf, known := commandOf(public)
	if !known {
		return writeUsage(argv, stringPointer("agenda block"),
			"argument <verb>: invalid choice: '"+sub.verb+"' (choose from "+
				strings.Join(verbsOf("agenda block"), ", ")+")", stdout, stderr)
	}
	return runLeafVerb(argv, prog0, public, tokens[group.at+1:][sub.at+1:], sub.globals, sub.unknown, leaf.verb(),
		stdout, stderr)
}

func agendaBlocksLeaf() verbDecl {
	return verbDecl{
		internal: "agenda blocs", //nolint:misspell // internal command name, translated at the boundary
		decl: commandDecl{options: []optDecl{
			{flag: "--all", dest: "tous", kind: optFlag, help: "arg.toutes"}, //nolint:misspell // internal dest name
		}},
		native: agendaBlocksVerb,
	}
}

func agendaConflictsLeaf() verbDecl {
	return verbDecl{
		internal: "agenda conflits", //nolint:misspell // internal command name, translated at the boundary
		decl: commandDecl{options: []optDecl{
			{flag: "--days", dest: "jours", kind: optInt, help: "arg.jours"}, //nolint:misspell // internal dest name
		}},
		native: agendaConflictsVerb,
	}
}

func agendaDecisionsLeaf() verbDecl {
	return verbDecl{
		internal: "agenda decisions", //nolint:misspell // internal command name, translated at the boundary
		decl: commandDecl{options: []optDecl{
			{flag: "--event", dest: "evenement", kind: optText, help: "arg.evenement"},                   //nolint:misspell // internal dest name
			{flag: "--history", dest: "historique", kind: optFlag, help: "arg.agenda decisions.history"}, //nolint:misspell // internal dest name
			{flag: "--limit", dest: "limite", kind: optInt, help: "arg.limite"},                          //nolint:misspell // internal dest name
		}},
		native: agendaDecisionsVerb,
	}
}

func agendaListLeaf() verbDecl {
	return verbDecl{
		internal: "agenda lister", //nolint:misspell // internal command name, translated at the boundary
		decl: commandDecl{options: []optDecl{
			{flag: "--days", dest: "jours", kind: optInt, help: "arg.agenda lister.jours"}, //nolint:misspell // internal dest name
			{flag: "--from", dest: "du", kind: optText, help: "arg.du"},                    //nolint:misspell // internal dest name
			{flag: "--to", dest: "au", kind: optText, help: "arg.au"},                      //nolint:misspell // internal dest name
			{flag: "--agenda", dest: "agenda", kind: optText, help: "arg.agenda lister.agenda"},
			{flag: "--space", dest: "espace", kind: optText, help: "arg.espace"},                                                        //nolint:misspell // internal dest name
			{flag: "--category", dest: "categorie", kind: optChoice, choices: []string{"perso", "pro", "autre"}, help: "arg.categorie"}, //nolint:misspell // internal dest name and stored category values, shared with Python
			{flag: "--account", dest: "compte", kind: optText, help: "arg.compte"},                                                      //nolint:misspell // internal dest name
			{flag: "--tool", dest: "outil", kind: optText, help: "arg.outil"},                                                           //nolint:misspell // internal dest name
			{flag: "--connector", dest: "connecteur", kind: optText, help: "arg.connecteur"},                                            //nolint:misspell // internal dest name
			{flag: "--conflicts", dest: "conflits", kind: optFlag, help: "arg.agenda list.conflicts"},                                   //nolint:misspell // internal dest name
			{flag: "--no-reply", dest: "sans_reponse", kind: optFlag, help: "arg.agenda list.no-reply"},                                 //nolint:misspell // internal dest name
			{flag: "--read-source", dest: "lire_source", kind: optFlag, help: "arg.lire-source"},                                        //nolint:misspell // internal dest name
		}},
		native: agendaListVerb,
	}
}

func agendaPendingLeaf() verbDecl {
	return verbDecl{
		internal: "agenda en-attente", //nolint:misspell // internal command name, translated at the boundary
		native:   agendaPendingVerb,
	}
}

// "" when the anchor is fresh
func anchorWarning(native nativeRead) string {
	// a trial database collects no calendar: saying it was never read would contradict what it shows (#938)
	if trial, _, err := native.db.Setting(context.Background(), demoMarkerKey); err == nil && trial == "1" {
		return ""
	}
	warning, err := native.db.AgendaAnchorWarning(context.Background(), nowISO(native), native.rt.loc, native.rt.tr)
	if err != nil {
		return ""
	}
	return warning
}

func agendaListVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	days := v.limitPtr("jours") //nolint:misspell // internal dest name
	if days != nil && *days == 0 {
		days = nil
	}
	opts := store.AgendaListOptions{
		NowISO: nowISO(native), Location: native.rt.loc,
		FromDate: textOptPtr(v, "du"), ToDate: textOptPtr(v, "au"), Days: days, //nolint:misspell // internal dest names
		UnansweredOnly: v.flag("sans_reponse"), ConflictsOnly: v.flag("conflits"), //nolint:misspell // internal dest names
		Agenda: v.text("agenda"), Space: v.text("espace"), Category: v.choice("categorie"), //nolint:misspell // internal dest names
		Account: v.text("compte"), Connector: v.text("connecteur"), Tool: v.text("outil"), //nolint:misspell // internal dest names
	}
	var warnings []string
	if v.flag("lire_source") && native.db.Reach() != nil { //nolint:misspell // internal dest name
		// the reread stores the events it finds: not cut to a reach yet (#721)
		return writeAppFailure(native, internal, core.OutsideReachError(
			"`agenda list --read-source` stores what it reads and is not cut to a reach yet: drop --read-source"),
			wantJSON, stdout, stderr)
	}
	if v.flag("lire_source") { //nolint:misspell // internal dest name: a window beyond the collection window, on demand
		// the reread stores the events it finds: a writing form of a reading leaf
		if code, done := requireFormRole(native, internal, "agenda list", "--read-source", wantJSON,
			stdout, stderr); done {
			return code
		}
		more, code, done := agendaReadSourceWindowOf(native, v, internal, opts, wantJSON, stdout, stderr)
		if done {
			return code
		}
		warnings = append(warnings, more...)
	}
	result, err := native.db.AgendaList(context.Background(), opts)
	if err != nil {
		return agendaFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	events := make([]core.Value, len(result.Events))
	for i, line := range result.Events {
		events[i] = agendaListEventValue(line)
	}
	data := objectOf(
		fld("du_paris", core.StringValue(result.FromLocal)), //nolint:misspell // internal key, translated at the boundary
		fld("au_paris", core.StringValue(result.ToLocal)),   //nolint:misspell // internal key, translated at the boundary
		fld("total", core.IntValue(int64(result.Total))),
		fld("conflits", core.IntValue(int64(result.Conflicts))),                                //nolint:misspell // internal key, translated at the boundary
		fld("evenements", core.ListValue(events)),                                              //nolint:misspell // internal key, translated at the boundary
		fld("lecture_pure", core.StringValue(native.rt.tr.T("msg.services_agenda.list_note"))), //nolint:misspell // internal key and message key, translated at the boundary
	)
	if warning := anchorWarning(native); warning != "" {
		warnings = append(warnings, warning)
	}
	return succeed(native, internal, data, warnings, wantJSON, stdout, stderr)
}

func agendaConflictsVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	days := 0
	if value := v.limitPtr("jours"); value != nil { //nolint:misspell // internal dest name
		days = *value
	}
	result, err := native.db.AgendaConflicts(context.Background(), nowISO(native), days, native.rt.loc)
	if err != nil {
		return agendaFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	return succeed(native, internal, agendaConflictsValue(result), anchorWarnings(native), wantJSON, stdout, stderr)
}

func agendaPendingVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	result, err := native.db.AgendaPending(context.Background(), nowISO(native), native.rt.loc)
	if err != nil {
		return agendaFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	return succeed(native, internal, agendaPendingValue(result), anchorWarnings(native), wantJSON, stdout, stderr)
}

func anchorWarnings(native nativeRead) []string {
	if warning := anchorWarning(native); warning != "" {
		return []string{warning}
	}
	return nil
}

func agendaDecisionsVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	ctx := context.Background()
	var warnings []string
	if ref := strings.TrimSpace(v.text("evenement")); ref != "" { //nolint:misspell // internal dest name
		if code, done := requireFormRole(native, internal, "agenda decisions", "--event", wantJSON,
			stdout, stderr); done {
			return code
		}
		more, code, done := agendaDecisionsEventOnDemand(native, v, internal, ref, ctx, wantJSON, stdout, stderr)
		if done {
			return code
		}
		warnings = append(warnings, more...)
	}
	result, err := native.db.AgendaDecisionsList(context.Background(), store.AgendaDecisionsOptions{
		EventRef: textOptPtr(v, "evenement"), History: v.flag("historique"), Limit: v.limitPtr("limite"), //nolint:misspell // internal dest names
		Location: native.rt.loc,
	})
	if err != nil {
		return agendaFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	values := make([]core.Value, len(result.Decisions))
	for i, line := range result.Decisions {
		values[i] = agendaDecisionFullValue(line)
	}
	data := objectOf(
		fld("decisions", core.ListValue(values)),
		fld("total", core.IntValue(int64(result.Total))),
		fld("tronque", core.BoolValue(result.Truncated)), //nolint:misspell // internal key, translated at the boundary
	)
	if result.Truncated {
		warnings = append(warnings, native.rt.tr.T("msg.coupure.list_truncated", //nolint:misspell // internal message key
			core.IntParam("shown", int64(len(result.Decisions))), core.IntParam("total", int64(result.Total))))
	}
	return succeed(native, internal, data, warnings, wantJSON, stdout, stderr)
}

func agendaBlocksVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	result, err := native.db.AgendaBlocks(context.Background(), nowISO(native), v.flag("tous"), native.rt.loc) //nolint:misspell // internal dest name
	if err != nil {
		return agendaFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	return succeed(native, internal, agendaBlocksValue(result), nil, wantJSON, stdout, stderr)
}

func connectorLabel(native nativeRead) string {
	if value, found, err := native.db.Setting(context.Background(), demoMarkerKey); err == nil && found && value == "1" {
		return "demo"
	}
	name := strings.ToLower(strings.TrimSpace(firstCSV(native.rt.conf.Opt(core.SectionConnectors, core.KeyActive))))
	if name == "" {
		name = strings.ToLower(strings.TrimSpace(native.rt.conf.Opt(core.SectionConnector, "module")))
	}
	if name == "" {
		name = core.LegacyConnector
	}
	return connectorLabelFor(name)
}

// a name the catalog does not know is shown as given, never as a guessed label
func connectorLabelFor(name string) string {
	if d, ok := core.ConnectorDescriptorOf(strings.ToLower(strings.TrimSpace(name))); ok {
		return d.Label
	}
	return name
}

func firstCSV(text string) string {
	if at := strings.IndexByte(text, ','); at >= 0 {
		return text[:at]
	}
	return text
}

func eventNotFoundReason(native nativeRead, err error) string {
	ref := quotedRefOf(err.Error())
	if runes := []rune(ref); len(runes) > 30 {
		ref = string(runes[:30])
	}
	return native.rt.tr.T("msg.services_agenda.event_not_found", //nolint:misspell // internal message key
		core.StringParam("ref", ref), core.StringParam("systeme", connectorLabel(native))) //nolint:misspell // internal param names
}

func quotedRefOf(text string) string {
	start := strings.IndexByte(text, '"')
	if start < 0 {
		return text
	}
	rest := text[start+1:]
	if end := strings.IndexByte(rest, '"'); end >= 0 {
		return rest[:end]
	}
	return rest
}

func agendaFailure(native nativeRead, internal string, err error, wantJSON bool, stdout, stderr io.Writer) int {
	switch {
	case errors.Is(err, store.ErrEventNotFound):
		return failCode(native, internal, "evenement_introuvable", eventNotFoundReason(native, err), wantJSON, stdout, stderr) //nolint:misspell // internal error code
	case errors.Is(err, store.ErrAmbiguousEvent):
		return failCode(native, internal, "reference_ambigue", err.Error(), wantJSON, stdout, stderr) //nolint:misspell // internal error code
	default:
		var refusal *core.AppError
		if errors.As(err, &refusal) && refusal.Code != "" {
			reason := refusal.Reason
			if refusal.Code == "evenement_introuvable" { //nolint:misspell // internal error code
				reason = eventNotFoundReason(native, err)
			}
			return failCode(native, internal, refusal.Code, reason, wantJSON, stdout, stderr)
		}
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
}
