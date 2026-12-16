// The native routing and repository reads (issue #402): `route`, `routing coverage`, `repo
// list` and `repo show`. An external (command or module) router configured in [routage] stays
// delegated to Python, which is the one that launches it; every write verb of the group too.
package main

import (
	"context"
	"errors"
	"io"
	"strings"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/platform"
	"github.com/human-in-command/visum/internal/store"
)

// configuredRouter is the [routage] routeur name, "" when unset (the base router then stands).
func configuredRouter() string {
	conf, err := platform.LoadConfig()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(conf.Opt("routage", "routeur"))
}

// --- route (bare command) ---

// runRoute answers the bare `route` command.
func runRoute(argv []string, req request, prog0 string, stdout, stderr io.Writer) int {
	if name := configuredRouter(); name != "" && name != "base" {
		return pythonDelegate(argv, stdout, stderr)
	}
	return runBare(argv, req, prog0, stdout, stderr, verbDecl{
		internal: "router", //nolint:misspell // internal command name, translated at the boundary
		decl: commandDecl{options: []optDecl{
			{flag: "--person", dest: "personne", kind: optText}, //nolint:misspell // internal dest name
			{flag: "--topic", dest: "sujet", kind: optText},     //nolint:misspell // internal dest name
			{flag: "--message", dest: "message", kind: optText},
			{flag: "--text", dest: "texte", kind: optText}, //nolint:misspell // internal dest name
		}},
		native: routeVerb,
	})
}

// routeVerb answers `route` natively (the base router; external routers stay delegated).
func routeVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	opts := store.RouteOptions{
		PersonRef: strings.TrimSpace(v.text("personne")), //nolint:misspell // internal dest name
		TopicRef:  strings.TrimSpace(v.text("sujet")),    //nolint:misspell // internal dest name
		Text:      textOptPtr(v, "texte"),                //nolint:misspell // internal dest name
	}
	if v.has("message") {
		ref := strings.TrimSpace(v.text("message"))
		id, err := parseStrictInt(ref)
		if err != nil {
			return contextIDFailure(native, internal, ref, "label.table.message", wantJSON, stdout, stderr)
		}
		opts.MessageID = &id
	}
	result, err := native.db.Route(context.Background(), opts)
	if err != nil {
		return routeFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	var warnings []string
	if result.ResolutionNote != "" && result.Input.Person != nil {
		if shown, err := native.db.PersonShow(context.Background(), *result.Input.Person, native.rt.loc); err == nil {
			profile := shown.Profile
			warnings = append(warnings, personResolvedWarning(native, opts.PersonRef, profile.ID, profile.Name, profile.Slug))
		}
	}
	return succeed(native, internal, routeValue(result), warnings, wantJSON, stdout, stderr)
}

// routeFailure maps a route refusal of the store to its catalogue refusal.
func routeFailure(native nativeRead, internal string, err error, wantJSON bool, stdout, stderr io.Writer) int {
	var refusal *core.AppError
	if errors.As(err, &refusal) && refusal.Code != "" {
		return failCode(native, internal, refusal.Code, refusal.Reason, wantJSON, stdout, stderr)
	}
	if errors.Is(err, store.ErrMessageNotFound) {
		return messageFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	return personFailure(native, internal, "", err, wantJSON, stdout, stderr)
}

// routeValue is the answer of `route` (`router`).
func routeValue(result store.RouteResult) core.Value {
	candidates := make([]core.Value, len(result.Candidates))
	for i, candidate := range result.Candidates {
		candidates[i] = routingCandidateValue(candidate)
	}
	unqualified := make([]core.Value, len(result.Unqualified))
	for i, entry := range result.Unqualified {
		unqualified[i] = objectOf(
			fld("type", core.StringValue(entry.Type)),
			fld("ref", core.StringValue(entry.Ref)),        //nolint:misspell // internal key, shared with Python
			fld("detail", nullableTextValue(entry.Detail)), //nolint:misspell // internal key, shared with Python
		)
	}
	obj := core.NewOrderedObject(
		fld("routeur", core.StringValue(result.Router)),         //nolint:misspell // internal key, translated at the boundary
		fld("repli_de", nullableTextValue(result.FallbackFrom)), //nolint:misspell // internal key, translated at the boundary
		fld("entree", objectOf( //nolint:misspell // internal key, translated at the boundary
			fld("personne", nullableTextValue(result.Input.Person)), //nolint:misspell // internal key, translated at the boundary
			fld("sujet", nullableTextValue(result.Input.Topic)),     //nolint:misspell // internal key, translated at the boundary
			fld("message", ptrIntValue(result.Input.Message)),
			fld("canal_type", nullableTextValue(result.Input.ChannelType)), //nolint:misspell // internal key, translated at the boundary
			fld("texte", nullableTextValue(result.Input.Text)),             //nolint:misspell // internal key, translated at the boundary
		)),
		fld("candidats", core.ListValue(candidates)),     //nolint:misspell // internal key, translated at the boundary
		fld("non_qualifie", core.ListValue(unqualified)), //nolint:misspell // internal key, translated at the boundary
		fld("rappel", core.StringValue(result.Reminder)), //nolint:misspell // internal key, translated at the boundary
	)
	if len(result.Queries) > 0 {
		obj.Set("requetes", strListValue(result.Queries)) //nolint:misspell // internal key, translated at the boundary
	}
	if len(result.OutOfScope) > 0 {
		values := make([]core.Value, len(result.OutOfScope))
		for i, entry := range result.OutOfScope {
			values[i] = objectOf(
				fld("depot", core.StringValue(entry.Repo)),       //nolint:misspell // internal key, translated at the boundary
				fld("mission", nullableTextValue(entry.Mission)), //nolint:misspell // internal key, shared with Python
			)
		}
		obj.Set("hors_perimetre", core.ListValue(values)) //nolint:misspell // internal key, translated at the boundary
	}
	return core.ObjectValue(obj)
}

// routingCandidateValue is one candidate, its keys in the reference order.
func routingCandidateValue(candidate core.RoutingCandidate) core.Value {
	obj := core.NewOrderedObject(fld("depot", core.StringValue(candidate.Repo))) //nolint:misspell // internal key, translated at the boundary
	if candidate.BaseRepo != nil {
		obj.Set("depot_base", core.StringValue(*candidate.BaseRepo)) //nolint:misspell // internal key, translated at the boundary
	}
	if candidate.Title != nil {
		obj.Set("titre", core.StringValue(*candidate.Title)) //nolint:misspell // internal key, translated at the boundary
	}
	if candidate.Mission != nil {
		obj.Set("mission", core.StringValue(*candidate.Mission))
	}
	if candidate.MatchKind != nil {
		obj.Set("correspondance", core.StringValue(*candidate.MatchKind)) //nolint:misspell // internal key, translated at the boundary
	}
	obj.Set("chemin", nullableTextValue(candidate.Path)) //nolint:misspell // internal key, translated at the boundary
	obj.Set("score", core.IntValue(int64(candidate.Score)))
	obj.Set("raison", core.StringValue(candidate.Reason))    //nolint:misspell // internal key, translated at the boundary
	obj.Set("raisons", strListValue(candidate.Reasons))      //nolint:misspell // internal key, translated at the boundary
	obj.Set("qualifie", core.BoolValue(candidate.Qualified)) //nolint:misspell // internal key, translated at the boundary
	obj.Set("mention", nullableTextValue(candidate.Note))    //nolint:misspell // internal key, translated at the boundary
	machines := make([]core.Value, len(candidate.Machines))
	for i, machine := range candidate.Machines {
		machines[i] = routingMachineValue(machine)
	}
	obj.Set("postes", core.ListValue(machines)) //nolint:misspell // internal key, translated at the boundary
	if candidate.Agent == nil {
		obj.Set("agent", core.NullValue())
	} else {
		obj.Set("agent", routingAgentValue(*candidate.Agent))
	}
	if len(candidate.ReferredBy) > 0 {
		obj.Set("cite_par", strListValue(candidate.ReferredBy)) //nolint:misspell // internal key, translated at the boundary
	}
	return core.ObjectValue(obj)
}

// routingMachineValue is one machine of a candidate (`postes_sortie`).
func routingMachineValue(machine core.RoutingMachineOut) core.Value {
	return objectOf(
		fld("poste", core.StringValue(machine.Machine)),                //nolint:misspell // internal key, shared with Python
		fld("ordre", ptrIntValue(machine.Order)),                       //nolint:misspell // internal key, translated at the boundary
		fld("chemin", nullableTextValue(machine.Path)),                 //nolint:misspell // internal key, translated at the boundary
		fld("coche_annuaire", core.BoolValue(machine.DirectoryListed)), //nolint:misspell // internal key, translated at the boundary
		fld("nom_annuaire", nullableTextValue(machine.DirectoryName)),  //nolint:misspell // internal key, translated at the boundary
		fld("outil", nullableTextValue(machine.Tool)),                  //nolint:misspell // internal key, translated at the boundary
		fld("modele", nullableTextValue(machine.Model)),                //nolint:misspell // internal key, translated at the boundary
		fld("source", nullableTextValue(machine.Source)),
	)
}

// routingAgentValue is one agent (`agent_sortie`).
func routingAgentValue(agent core.RoutingAgentOut) core.Value {
	return objectOf(
		fld("role", nullableTextValue(agent.Role)),
		fld("adresse", nullableTextValue(agent.Address)), //nolint:misspell // internal key, translated at the boundary
		fld("fil", ptrIntValue(agent.Thread)),            //nolint:misspell // internal key, translated at the boundary
		fld("note", nullableTextValue(agent.Note)),
		fld("source", nullableTextValue(agent.Source)),
	)
}

// --- routing coverage ---

// runRouting answers the `routing` group.
func runRouting(argv []string, req request, prog0 string, stdout, stderr io.Writer) int {
	if strings.Contains(configuredRouter(), ".") {
		return pythonDelegate(argv, stdout, stderr)
	}
	return runGroup(argv, req, prog0, stdout, stderr, routingGroupDecl())
}

func routingGroupDecl() groupDecl {
	verbs := map[string]verbDecl{
		"coverage": {
			internal: "routage couverture", //nolint:misspell // internal command name, translated at the boundary
			native:   routingCoverageVerb,
		},
	}
	return groupDecl{object: "routing", verbs: verbs, order: sortedVerbs(verbs)}
}

// routingCoverageVerb answers `routing coverage` natively.
func routingCoverageVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	routerName := strings.TrimSpace(native.rt.conf.Opt("routage", "routeur"))
	if routerName == "" {
		routerName = "base"
	}
	fallbackName := strings.TrimSpace(native.rt.conf.Opt("routage", "repli"))
	if fallbackName == "" {
		fallbackName = "base"
	}
	var fallback *string
	if fallbackName != routerName {
		fallback = &fallbackName
	}
	result, err := native.db.RoutingCoverage(context.Background(), routerName, fallback)
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	return succeed(native, internal, routingCoverageValue(result), nil, wantJSON, stdout, stderr)
}

// routingCoverageValue is the answer of `routing coverage` (`routage_couverture`).
func routingCoverageValue(result store.RoutingCoverageResult) core.Value {
	withoutRepo := make([]core.Value, len(result.Topics.WithoutRepo))
	for i, topic := range result.Topics.WithoutRepo {
		withoutRepo[i] = objectOf(
			fld("slug", core.StringValue(topic.Slug)),
			fld("libelle", core.StringValue(topic.Label)),   //nolint:misspell // internal key, translated at the boundary
			fld("perimetre", core.StringValue(topic.Scope)), //nolint:misspell // internal key, translated at the boundary
		)
	}
	return objectOf(
		fld("routeur", core.StringValue(result.Router)),  //nolint:misspell // internal key, translated at the boundary
		fld("repli", nullableTextValue(result.Fallback)), //nolint:misspell // internal key, translated at the boundary
		fld("sujets", objectOf( //nolint:misspell // internal key, translated at the boundary
			fld("total", core.IntValue(int64(result.Topics.Total))),
			fld("avec_depot", core.IntValue(int64(result.Topics.WithRepo))), //nolint:misspell // internal key, translated at the boundary
			fld("sans_depot", core.ListValue(withoutRepo)),                  //nolint:misspell // internal key, translated at the boundary
		)),
		fld("depots", objectOf( //nolint:misspell // internal key, translated at the boundary
			fld("total", core.IntValue(int64(result.Repos.Total))),
			fld("qualifies", core.IntValue(int64(result.Repos.Qualified))), //nolint:misspell // internal key, translated at the boundary
			fld("sans_poste", strListValue(result.Repos.WithoutMachine)),   //nolint:misspell // internal key, translated at the boundary
			fld("sans_agent", strListValue(result.Repos.WithoutAgent)),     //nolint:misspell // internal key, translated at the boundary
			fld("sans_sujet", strListValue(result.Repos.WithoutTopic)),     //nolint:misspell // internal key, translated at the boundary
		)),
	)
}

// --- repo ---

// runRepo answers the `repo` group.
func runRepo(argv []string, req request, prog0 string, stdout, stderr io.Writer) int {
	return runGroup(argv, req, prog0, stdout, stderr, repoGroupDecl())
}

func repoGroupDecl() groupDecl {
	verbs := map[string]verbDecl{
		"complete": {internal: "depot completer"}, //nolint:misspell // internal command name, translated at the boundary
		"list": {
			internal: "depot lister", //nolint:misspell // internal command name, translated at the boundary
			decl: commandDecl{options: []optDecl{
				{flag: "--status", dest: "statut", kind: optChoice, choices: []string{"qualifie", "a_qualifier"}}, //nolint:misspell // internal dest name and stored routing statuses, shared with Python
			}},
			native: repoListVerb,
		},
		"qualify": {internal: "depot qualifier"}, //nolint:misspell // internal command name, translated at the boundary
		"show": {
			internal: "depot voir",                                                         //nolint:misspell // internal command name, translated at the boundary
			decl:     commandDecl{positionals: []posDecl{{name: "depot", required: true}}}, //nolint:misspell // internal positional name
			native:   repoShowVerb,
		},
	}
	return groupDecl{object: "repo", verbs: verbs, order: sortedVerbs(verbs)}
}

// repoListVerb answers `repo list` natively.
func repoListVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	result, err := native.db.RepoList(context.Background(), v.choice("statut")) //nolint:misspell // internal dest name
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	values := make([]core.Value, len(result.Repos))
	for i, line := range result.Repos {
		values[i] = objectOf(
			fld("id", core.IntValue(line.ID)),
			fld("nom", core.StringValue(line.Name)),                     //nolint:misspell // internal key, translated at the boundary
			fld("statut_routage", core.StringValue(line.RoutingStatus)), //nolint:misspell // internal key, translated at the boundary
			fld("chemin", nullableTextValue(line.Path)),                 //nolint:misspell // internal key, translated at the boundary
			fld("postes", strListValue(line.Machines)),                  //nolint:misspell // internal key, translated at the boundary
			fld("agents", strListValue(line.Agents)),
			fld("manque", strListValue(line.Missing)), //nolint:misspell // internal key, translated at the boundary
			fld("pseudo", core.BoolValue(line.Pseudo)),
		)
	}
	data := objectOf(
		fld("depots", core.ListValue(values)),                      //nolint:misspell // internal key, translated at the boundary
		fld("qualifies", core.IntValue(int64(result.Qualified))),   //nolint:misspell // internal key, translated at the boundary
		fld("a_qualifier", core.IntValue(int64(result.ToQualify))), //nolint:misspell // internal key, translated at the boundary
	)
	return succeed(native, internal, data, nil, wantJSON, stdout, stderr)
}

// repoShowVerb answers `repo show` natively.
func repoShowVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	ref := strings.TrimSpace(v.pos(0))
	result, err := native.db.RepoShow(context.Background(), ref)
	if err != nil {
		if errors.Is(err, store.ErrRepoNotFound) {
			reason := native.rt.tr.T("msg.routage.repo_not_found", core.StringParam("depot", ref)) //nolint:misspell // internal message key and param name
			return failCode(native, internal, "introuvable", reason, wantJSON, stdout, stderr)     //nolint:misspell // internal error code
		}
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	return succeed(native, internal, repoShowValue(result), nil, wantJSON, stdout, stderr)
}

// repoShowValue is the answer of `repo show` (`depot_voir`).
func repoShowValue(result store.RepoShowResult) core.Value {
	machines := make([]core.Value, len(result.Machines))
	for i, machine := range result.Machines {
		machines[i] = routingMachineValue(machine)
	}
	agents := make([]core.Value, len(result.Agents))
	for i, agent := range result.Agents {
		agents[i] = routingAgentValue(agent)
	}
	topics := make([]core.Value, len(result.Topics))
	for i, topic := range result.Topics {
		topics[i] = objectOf(
			fld("slug", core.StringValue(topic.Slug)),
			fld("rang", core.IntValue(topic.Rank)),         //nolint:misspell // internal key, translated at the boundary
			fld("raison", nullableTextValue(topic.Reason)), //nolint:misspell // internal key, translated at the boundary
			fld("source", core.StringValue(topic.Source)),
		)
	}
	return objectOf(
		fld("depot", objectOf( //nolint:misspell // internal key, translated at the boundary
			fld("id", core.IntValue(result.Repo.ID)),
			fld("nom", core.StringValue(result.Repo.Name)),                     //nolint:misspell // internal key, translated at the boundary
			fld("chemin", nullableTextValue(result.Repo.Path)),                 //nolint:misspell // internal key, translated at the boundary
			fld("traite", nullableTextValue(result.Repo.Handled)),              //nolint:misspell // internal key, translated at the boundary
			fld("indices", nullableTextValue(result.Repo.Hints)),               //nolint:misspell // internal key, translated at the boundary
			fld("statut_routage", core.StringValue(result.Repo.RoutingStatus)), //nolint:misspell // internal key, translated at the boundary
		)),
		fld("postes", core.ListValue(machines)), //nolint:misspell // internal key, translated at the boundary
		fld("agents", core.ListValue(agents)),
		fld("sujets", core.ListValue(topics)),       //nolint:misspell // internal key, translated at the boundary
		fld("manque", strListValue(result.Missing)), //nolint:misspell // internal key, translated at the boundary
	)
}
