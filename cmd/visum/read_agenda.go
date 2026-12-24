// The native read-only agenda commands (issue #402): `agenda list|conflicts|pending|
// decisions|blocks` over the local store, with the on-demand source reads of issue #485
// (`agenda list --read-source`, `agenda decisions --event`): the events are reread read-only
// at their account and stored silently, the line handed to Python for a system the Go registry
// does not open. Every write verb stays with Python. The calendar-anchor warning of the
// reference is added here.
package main

import (
	"context"
	"errors"
	"io"
	"strings"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// runAgenda answers the `agenda` group.
func runAgenda(argv []string, req request, prog0 string, stdout, stderr io.Writer) int {
	if before, invalid := parseBeforeGlobals(argv, req.index); invalid == "" {
		group := readGroupVerb(argv[req.index+1:], before)
		if group.verb == "block" && !group.help && group.missingOpt == "" && group.invalidAs == "" {
			return runAgendaBlock(argv, prog0, req, group, stdout, stderr)
		}
	}
	return runGroup(argv, req, prog0, stdout, stderr, groupDeclOf("agenda"))
}

// runAgendaBlock answers the `agenda block` sub-group natively (`link`, `propose-removal`, `remove`).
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

// agendaBlocksLeaf is `agenda blocks`.
func agendaBlocksLeaf() verbDecl {
	return verbDecl{
		internal: "agenda blocs", //nolint:misspell // internal command name, translated at the boundary
		decl: commandDecl{options: []optDecl{
			{flag: "--all", dest: "tous", kind: optFlag, help: "arg.toutes"}, //nolint:misspell // internal dest name
		}},
		native: agendaBlocksVerb,
	}
}

// agendaConflictsLeaf is `agenda conflicts`.
func agendaConflictsLeaf() verbDecl {
	return verbDecl{
		internal: "agenda conflits", //nolint:misspell // internal command name, translated at the boundary
		decl: commandDecl{options: []optDecl{
			{flag: "--days", dest: "jours", kind: optInt, help: "arg.jours"}, //nolint:misspell // internal dest name
		}},
		native: agendaConflictsVerb,
	}
}

// agendaDecisionsLeaf is `agenda decisions`.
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

// agendaListLeaf is `agenda list`.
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

// agendaPendingLeaf is `agenda pending`.
func agendaPendingLeaf() verbDecl {
	return verbDecl{
		internal: "agenda en-attente", //nolint:misspell // internal command name, translated at the boundary
		native:   agendaPendingVerb,
	}
}

// anchorWarning is the calendar-anchor warning line, "" when the anchor is fresh.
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

// agendaListVerb answers `agenda list` natively (local store, with the on-demand source read
// of `--read-source` before the listing).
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

// agendaConflictsVerb answers `agenda conflicts` natively.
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

// agendaPendingVerb answers `agenda pending` natively.
func agendaPendingVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	result, err := native.db.AgendaPending(context.Background(), nowISO(native), native.rt.loc)
	if err != nil {
		return agendaFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	return succeed(native, internal, agendaPendingValue(result), anchorWarnings(native), wantJSON, stdout, stderr)
}

// anchorWarnings is the anchor warning as a list, empty when fresh.
func anchorWarnings(native nativeRead) []string {
	if warning := anchorWarning(native); warning != "" {
		return []string{warning}
	}
	return nil
}

// agendaDecisionsVerb answers `agenda decisions` natively: an event reference may reread the
// event at its source on demand (`trouver_evenement` with its ctx), read-only, before the listing.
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

// agendaBlocksVerb answers `agenda blocks` natively.
func agendaBlocksVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	result, err := native.db.AgendaBlocks(context.Background(), nowISO(native), v.flag("tous"), native.rt.loc) //nolint:misspell // internal dest name
	if err != nil {
		return agendaFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	return succeed(native, internal, agendaBlocksValue(result), nil, wantJSON, stdout, stderr)
}

// connectorLabel is the readable name of the configured connector (`registre.libelle`).
func connectorLabel(native nativeRead) string {
	if value, found, err := native.db.Setting(context.Background(), demoMarkerKey); err == nil && found && value == "1" {
		return "demo"
	}
	name := strings.ToLower(strings.TrimSpace(firstCSV(native.rt.conf.Opt("connecteurs", "actifs"))))
	if name == "" {
		name = strings.ToLower(strings.TrimSpace(native.rt.conf.Opt("connecteur", "module")))
	}
	if name == "" {
		name = core.LegacyConnector
	}
	return connectorLabelFor(name)
}

// connectorLabelFor is the readable name of a configured connector name: the label its catalog entry gives, and the
// name as given when the catalog does not know it (never a guessed name).
func connectorLabelFor(name string) string {
	if d, ok := core.ConnectorDescriptorOf(strings.ToLower(strings.TrimSpace(name))); ok {
		return d.Label
	}
	return name
}

// firstCSV is the first item of a comma-separated setting.
func firstCSV(text string) string {
	if at := strings.IndexByte(text, ','); at >= 0 {
		return text[:at]
	}
	return text
}

// eventNotFoundReason rebuilds the reference sentence for an absent event.
func eventNotFoundReason(native nativeRead, err error) string {
	ref := quotedRefOf(err.Error())
	if runes := []rune(ref); len(runes) > 30 {
		ref = string(runes[:30])
	}
	return native.rt.tr.T("msg.services_agenda.event_not_found", //nolint:misspell // internal message key
		core.StringParam("ref", ref), core.StringParam("systeme", connectorLabel(native))) //nolint:misspell // internal param names
}

// quotedRefOf is the first quoted segment of a store error text.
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

// agendaFailure maps an agenda refusal of the store to its catalogue refusal.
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

// --- agenda renderings ---

// agendaDecisionValue is one standing decision (`_resume_decision`).
func agendaDecisionValue(decision *store.AgendaDecisionLine) core.Value {
	if decision == nil {
		return core.NullValue()
	}
	return objectOf(
		fld("id", core.IntValue(decision.ID)),
		fld("decision", core.StringValue(decision.Decision)),
		fld("libelle", core.StringValue(decision.Label)), //nolint:misspell // internal key, translated at the boundary
		fld("source", core.StringValue(decision.Source)),
		fld("raison", nullableTextValue(decision.Reason)),           //nolint:misspell // internal key, translated at the boundary
		fld("depuis_paris", nullableTextValue(decision.SinceLocal)), //nolint:misspell // internal key, translated at the boundary
		fld("portee", core.StringValue(decision.Scope)),             //nolint:misspell // internal key, translated at the boundary
	)
}

// agendaEventBase is the shared object of one event (`resume_evenement`), conflicts aside.
func agendaEventBase(line store.AgendaEventLine) core.OrderedObject {
	obj := core.NewOrderedObject(
		fld("id", core.IntValue(line.ID)),
		fld("sujet", nullableTextValue(line.Subject)),                 //nolint:misspell // internal key, translated at the boundary
		fld("debut_paris", nullableTextValue(line.StartLocal)),        //nolint:misspell // internal key, translated at the boundary
		fld("fin_paris", nullableTextValue(line.EndLocal)),            //nolint:misspell // internal key, translated at the boundary
		fld("toute_journee", core.BoolValue(line.AllDay)),             //nolint:misspell // internal key, translated at the boundary
		fld("organisateur", nullableTextValue(line.Organizer)),        //nolint:misspell // internal key, translated at the boundary
		fld("reponse_titulaire", nullableTextValue(line.OwnerAnswer)), //nolint:misspell // internal key, translated at the boundary
		fld("montre_comme", nullableTextValue(line.ShownAs)),          //nolint:misspell // internal key, translated at the boundary
		fld("bloc", core.BoolValue(line.Block)),                       //nolint:misspell // internal key, translated at the boundary
		fld("annule", core.BoolValue(line.Cancelled)),                 //nolint:misspell // internal key, translated at the boundary
		fld("decision", agendaDecisionValue(line.Decision)),
	)
	if line.AgendaName != nil && *line.AgendaName != "" {
		obj.Set("agenda", core.StringValue(*line.AgendaName)) //nolint:misspell // internal key, shared with Python
	}
	if line.AgendaID != nil && *line.AgendaID != "" {
		obj.Set("agenda_id", core.StringValue(*line.AgendaID))
	}
	return obj
}

// agendaListEventValue is one event of `agenda list`, enriched with its cuts and conflicts.
func agendaListEventValue(line store.AgendaEventLine) core.Value {
	obj := agendaEventBase(line)
	if line.Space != nil {
		obj.Set("espace", core.StringValue(*line.Space)) //nolint:misspell // internal key, translated at the boundary
	}
	if line.Category != nil {
		obj.Set("categorie", core.StringValue(*line.Category)) //nolint:misspell // internal key, translated at the boundary
	}
	if line.Account != nil {
		obj.Set("compte", core.StringValue(*line.Account)) //nolint:misspell // internal key, translated at the boundary
	}
	if line.Connector != nil {
		obj.Set("connecteur", core.StringValue(*line.Connector)) //nolint:misspell // internal key, translated at the boundary
	}
	if line.Tool != nil {
		obj.Set("outil", core.StringValue(*line.Tool)) //nolint:misspell // internal key, translated at the boundary
	}
	obj.Set("en_conflit_avec", int64ListValue(line.ConflictsWith)) //nolint:misspell // internal key, translated at the boundary
	return core.ObjectValue(obj)
}

// agendaConflictValue is one rendered conflict (Python conflict renderer).
func agendaConflictValue(line store.AgendaConflictLine) core.Value {
	events := make([]core.Value, 0, 2)
	for _, event := range line.Events {
		obj := agendaEventBase(event.AgendaEventLine)
		obj.Set("presents_importants", strListValue(event.ImportantAttendees)) //nolint:misspell // internal key, translated at the boundary
		events = append(events, core.ObjectValue(obj))
	}
	return objectOf(
		fld("debut_paris", nullableTextValue(line.StartLocal)), //nolint:misspell // internal key, translated at the boundary
		fld("fin_paris", nullableTextValue(line.EndLocal)),     //nolint:misspell // internal key, translated at the boundary
		fld("minutes", core.IntValue(int64(line.Minutes))),
		fld("evenements", core.ListValue(events)),                         //nolint:misspell // internal key, translated at the boundary
		fld("tranche_par_titulaire", core.BoolValue(line.DecidedByOwner)), //nolint:misspell // internal key, translated at the boundary
	)
}

// agendaConflictsValue is the answer of `agenda conflicts`.
func agendaConflictsValue(result store.AgendaConflictsResult) core.Value {
	values := make([]core.Value, len(result.Conflicts))
	for i, line := range result.Conflicts {
		values[i] = agendaConflictValue(line)
	}
	return objectOf(
		fld("du_paris", core.StringValue(result.FromLocal)), //nolint:misspell // internal key, translated at the boundary
		fld("au_paris", core.StringValue(result.ToLocal)),   //nolint:misspell // internal key, translated at the boundary
		fld("total", core.IntValue(int64(result.Total))),
		fld("sans_decision_du_titulaire", core.IntValue(int64(result.WithoutOwnerDecision))), //nolint:misspell // internal key, translated at the boundary
		fld("conflits", core.ListValue(values)),                                              //nolint:misspell // internal key, translated at the boundary
		fld("regle", core.StringValue(result.Rule)),                                          //nolint:misspell // internal key, translated at the boundary
	)
}

// agendaPendingValue is the answer of `agenda pending` (and the invitations half of the morning point).
func agendaPendingValue(result store.AgendaPendingResult) core.Value {
	values := make([]core.Value, len(result.Invitations))
	for i, line := range result.Invitations {
		values[i] = agendaPendingLineValue(line)
	}
	return objectOf(
		fld("total", core.IntValue(int64(result.Total))),
		fld("invitations", core.ListValue(values)),
	)
}

// agendaPendingLineValue is one unanswered invitation (`rendre_invitations`).
func agendaPendingLineValue(line store.PendingInvitationLine) core.Value {
	obj := agendaEventBase(line.AgendaEventLine)
	obj.Set("organisateur_etiquettes", strListValue(line.OrganizerLabels)) //nolint:misspell // internal key, translated at the boundary
	obj.Set("presents", core.IntValue(int64(line.Attendees)))              //nolint:misspell // internal key, translated at the boundary
	obj.Set("presents_importants", strListValue(line.ImportantAttendees))  //nolint:misspell // internal key, translated at the boundary
	conflicts := make([]core.Value, len(line.ConflictsWith))
	for i, ref := range line.ConflictsWith {
		conflicts[i] = objectOf(
			fld("id", core.IntValue(ref.ID)),
			fld("sujet", nullableTextValue(ref.Subject)),                 //nolint:misspell // internal key, translated at the boundary
			fld("reponse_titulaire", nullableTextValue(ref.OwnerAnswer)), //nolint:misspell // internal key, translated at the boundary
			fld("minutes", core.IntValue(int64(ref.Minutes))),
		)
	}
	obj.Set("en_conflit_avec", core.ListValue(conflicts)) //nolint:misspell // internal key, translated at the boundary
	blocks := make([]core.Value, len(line.LinkedBlocks))
	for i, ref := range line.LinkedBlocks {
		blocks[i] = objectOf(
			fld("id", core.IntValue(ref.ID)),
			fld("sujet", nullableTextValue(ref.Subject)),          //nolint:misspell // internal key, translated at the boundary
			fld("debut_paris", nullableTextValue(ref.StartLocal)), //nolint:misspell // internal key, translated at the boundary
		)
	}
	obj.Set("blocs_lies", core.ListValue(blocks)) //nolint:misspell // internal key, translated at the boundary
	return core.ObjectValue(obj)
}

// agendaMorningValue is the morning point of the first checkpoint (`agenda_8h`, `point_8h`).
func agendaMorningValue(point store.AgendaMorningPointResult) core.Value {
	values := make([]core.Value, len(point.Conflicts.List))
	for i, line := range point.Conflicts.List {
		values[i] = agendaConflictValue(line)
	}
	conflicts := objectOf(
		fld("du_paris", nullableTextValue(point.Conflicts.FromLocal)), //nolint:misspell // internal key, translated at the boundary
		fld("au_paris", nullableTextValue(point.Conflicts.ToLocal)),   //nolint:misspell // internal key, translated at the boundary
		fld("total", core.IntValue(int64(point.Conflicts.Total))),
		fld("sans_decision_du_titulaire", core.IntValue(int64(point.Conflicts.WithoutOwnerDecision))), //nolint:misspell // internal key, translated at the boundary
		fld("liste", core.ListValue(values)),                                                          //nolint:misspell // internal key, translated at the boundary
	)
	invitations := make([]core.Value, len(point.UnansweredInvitations.Invitations))
	for i, line := range point.UnansweredInvitations.Invitations {
		invitations[i] = agendaPendingLineValue(line)
	}
	return objectOf(
		fld("conflits", conflicts), //nolint:misspell // internal key, translated at the boundary
		fld("invitations_sans_reponse", objectOf( //nolint:misspell // internal key, translated at the boundary
			fld("total", core.IntValue(int64(point.UnansweredInvitations.Total))),
			fld("liste", core.ListValue(invitations)), //nolint:misspell // internal key, translated at the boundary
		)),
	)
}

// agendaDecisionFullValue is one row of `agenda decisions` (`cmd_decisions`).
func agendaDecisionFullValue(line store.AgendaDecisionFullLine) core.Value {
	var event = core.NullValue()
	if line.Event != nil {
		event = objectOf(
			fld("id", core.IntValue(line.Event.ID)),
			fld("sujet", nullableTextValue(line.Event.Subject)),          //nolint:misspell // internal key, translated at the boundary
			fld("debut_paris", nullableTextValue(line.Event.StartLocal)), //nolint:misspell // internal key, translated at the boundary
			fld("annule", core.BoolValue(line.Event.Cancelled)),          //nolint:misspell // internal key, translated at the boundary
		)
	}
	return objectOf(
		fld("id", core.IntValue(line.ID)),
		fld("decision", core.StringValue(line.Decision)),
		fld("libelle", core.StringValue(line.Label)), //nolint:misspell // internal key, translated at the boundary
		fld("source", core.StringValue(line.Source)),
		fld("raison", nullableTextValue(line.Reason)),             //nolint:misspell // internal key, translated at the boundary
		fld("depuis_paris", nullableTextValue(line.SinceLocal)),   //nolint:misspell // internal key, translated at the boundary
		fld("portee", core.StringValue(line.Scope)),               //nolint:misspell // internal key, translated at the boundary
		fld("cle", core.StringValue(line.Key)),                    //nolint:misspell // internal key, translated at the boundary
		fld("en_cours", core.BoolValue(line.InProgress)),          //nolint:misspell // internal key, translated at the boundary
		fld("jusqu_au_paris", nullableTextValue(line.UntilLocal)), //nolint:misspell // internal key, translated at the boundary
		fld("evenement", event),                                   //nolint:misspell // internal key, translated at the boundary
		fld("parole", ptrIntValue(line.Approval)),                 //nolint:misspell // internal key, translated at the boundary
	)
}

// agendaBlocksValue is the answer of `agenda blocks`.
func agendaBlocksValue(result store.AgendaBlocksResult) core.Value {
	values := make([]core.Value, len(result.Blocks))
	for i, line := range result.Blocks {
		values[i] = agendaBlockValue(line)
	}
	return objectOf(
		fld("total", core.IntValue(int64(result.Total))),
		fld("a_proposer_au_retrait", core.IntValue(int64(result.ToProposeRemoval))),               //nolint:misspell // internal key, translated at the boundary
		fld("sans_invitation_officielle", core.IntValue(int64(result.WithoutOfficialInvitation))), //nolint:misspell // internal key, translated at the boundary
		fld("blocs", core.ListValue(values)),                                                      //nolint:misspell // internal key, translated at the boundary
		fld("regle", core.StringValue(result.Rule)),                                               //nolint:misspell // internal key, translated at the boundary
	)
}

// agendaBlockValue is one block (`_rendre_bloc`).
func agendaBlockValue(line store.AgendaBlockLine) core.Value {
	links := make([]core.Value, len(line.Links))
	for i, link := range line.Links {
		links[i] = objectOf(
			fld("lien", core.IntValue(link.Link)),                                   //nolint:misspell // internal key, translated at the boundary
			fld("statut", core.StringValue(link.Status)),                            //nolint:misspell // internal key, translated at the boundary
			fld("retrait_propose_paris", nullableTextValue(link.RemovalProposedAt)), //nolint:misspell // internal key, translated at the boundary
			fld("retire_paris", nullableTextValue(link.RemovedAt)),                  //nolint:misspell // internal key, translated at the boundary
			fld("raison", nullableTextValue(link.Reason)),                           //nolint:misspell // internal key, translated at the boundary
			fld("invitation", objectOf( //nolint:misspell // internal key, shared with Python
				fld("id", core.IntValue(link.Invitation.ID)),
				fld("sujet", nullableTextValue(link.Invitation.Subject)),                 //nolint:misspell // internal key, translated at the boundary
				fld("debut_paris", nullableTextValue(link.Invitation.StartLocal)),        //nolint:misspell // internal key, translated at the boundary
				fld("reponse_titulaire", nullableTextValue(link.Invitation.OwnerAnswer)), //nolint:misspell // internal key, translated at the boundary
				fld("annule", core.BoolValue(link.Invitation.Cancelled)),                 //nolint:misspell // internal key, translated at the boundary
			)),
			fld("a_proposer_au_retrait", core.BoolValue(link.ToProposeRemoval)), //nolint:misspell // internal key, translated at the boundary
			fld("remarque", core.StringValue(link.Remark)),                      //nolint:misspell // internal key, translated at the boundary
		)
	}
	obj := core.NewOrderedObject(
		fld("id", core.IntValue(line.ID)),
		fld("sujet", nullableTextValue(line.Subject)),                       //nolint:misspell // internal key, translated at the boundary
		fld("debut_paris", nullableTextValue(line.StartLocal)),              //nolint:misspell // internal key, translated at the boundary
		fld("fin_paris", nullableTextValue(line.EndLocal)),                  //nolint:misspell // internal key, translated at the boundary
		fld("annule", core.BoolValue(line.Cancelled)),                       //nolint:misspell // internal key, translated at the boundary
		fld("liens", core.ListValue(links)),                                 //nolint:misspell // internal key, translated at the boundary
		fld("a_proposer_au_retrait", core.BoolValue(line.ToProposeRemoval)), //nolint:misspell // internal key, translated at the boundary
	)
	if line.WithoutOfficialInvitation {
		obj.Set("sans_invitation_officielle", core.BoolValue(true)) //nolint:misspell // internal key, translated at the boundary
		candidates := make([]core.Value, len(line.CandidateInvitations))
		for i, candidate := range line.CandidateInvitations {
			candidates[i] = objectOf(
				fld("id", core.IntValue(candidate.ID)),
				fld("sujet", nullableTextValue(candidate.Subject)),                 //nolint:misspell // internal key, translated at the boundary
				fld("debut_paris", nullableTextValue(candidate.StartLocal)),        //nolint:misspell // internal key, translated at the boundary
				fld("organisateur", nullableTextValue(candidate.Organizer)),        //nolint:misspell // internal key, translated at the boundary
				fld("reponse_titulaire", nullableTextValue(candidate.OwnerAnswer)), //nolint:misspell // internal key, translated at the boundary
			)
		}
		obj.Set("invitations_candidates", core.ListValue(candidates)) //nolint:misspell // internal key, shared with Python
	}
	return core.ObjectValue(obj)
}
