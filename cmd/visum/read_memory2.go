// The native memory commands over topics, cases and groups, and the contact inventory (issue
// #401): `person inventory`, `topic list`, `case list|show` and `group list|show`. The topic
// writes are native since #419 (write_memory_topic.go) and the case writes since #419
// (write_memory_case.go); the group writes stay with Python.
package main

import (
	"context"
	"errors"
	"io"
	"sort"
	"strconv"
	"strings"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// personInventoryDecl is the leaf reading of `person inventory`.
func personInventoryDecl() commandDecl {
	return commandDecl{options: []optDecl{
		{flag: "--sort", dest: "tri", kind: optChoice, choices: core.InventorySorts},           //nolint:misspell // internal dest name
		{flag: "--status", dest: "statut", kind: optChoice, choices: core.InventoryStatusTags}, //nolint:misspell // internal dest name
		{flag: "--min-messages", dest: "min_messages", kind: optInt},                           //nolint:misspell // internal dest name
		{flag: "--limit", dest: "limite", kind: optInt},                                        //nolint:misspell // internal dest name
		{flag: "--brief", dest: "resume", kind: optFlag},                                       //nolint:misspell // internal dest name
	}}
}

// personInventoryVerb answers `person inventory` natively.
func personInventoryVerb(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) int {
	result, err := native.db.PersonInventory(context.Background(), store.InventoryOptions{
		Sort:        v.choice("tri"),            //nolint:misspell // internal dest name
		Status:      v.choice("statut"),         //nolint:misspell // internal dest name
		MinMessages: v.limitPtr("min_messages"), //nolint:misspell // internal dest name
		Limit:       v.limitPtr("limite"),       //nolint:misspell // internal dest name
		SummaryOnly: v.flag("resume"),           //nolint:misspell // internal dest name
		Location:    native.rt.loc,
	})
	if err != nil {
		switch {
		case errors.Is(err, store.ErrInvalidInventorySort):
			reason := native.rt.tr.T("msg.services_inventaire.sort_choices", //nolint:misspell // internal message key
				core.StringParam("choix", strings.Join(core.InventorySorts, ", "))) //nolint:misspell // internal param name
			return failUsage(native, internal, reason, wantJSON, stdout, stderr)
		case errors.Is(err, store.ErrInvalidInventoryStatus):
			reason := native.rt.tr.T("msg.services_inventaire.status_choices", //nolint:misspell // internal message key
				core.StringParam("choix", strings.Join(core.InventoryStatusTags, ", "))) //nolint:misspell // internal param name
			return failUsage(native, internal, reason, wantJSON, stdout, stderr)
		default:
			return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
		}
	}
	unattached := inventoryUnattachedValue(result.Unattached)
	if result.Summary != nil {
		data := objectOf(
			fld("resume", inventorySummaryValue(result.Summary)), //nolint:misspell // internal key, translated at the boundary
			fld("min_messages", core.IntValue(int64(result.MinMessages))),
			fld("non_rattaches", unattached), //nolint:misspell // internal key, translated at the boundary
		)
		return succeed(native, internal, data, nil, wantJSON, stdout, stderr)
	}
	lines := make([]core.Value, len(result.Lines))
	for i, line := range result.Lines {
		lines[i] = inventoryLineValue(line)
	}
	status := core.NullValue()
	if result.Status != nil {
		status = core.StringValue(*result.Status)
	}
	data := objectOf(
		fld("total", core.IntValue(int64(result.Total))),
		fld("affiches", core.IntValue(int64(result.Shown))),
		fld("tri", core.StringValue(result.Sort)), //nolint:misspell // internal key, translated at the boundary
		fld("statut", status),                     //nolint:misspell // internal key, translated at the boundary
		fld("min_messages", core.IntValue(int64(result.MinMessages))),
		fld("non_rattaches", unattached),             //nolint:misspell // internal key, translated at the boundary
		fld("interlocuteurs", core.ListValue(lines)), //nolint:misspell // internal key, translated at the boundary
	)
	return succeed(native, internal, data, nil, wantJSON, stdout, stderr)
}

// inventorySummaryValue is the counts-by-status block of `person inventory --brief`.
func inventorySummaryValue(summary *core.InventorySummary) core.Value {
	statusAt := func(i int) int64 {
		if i < len(summary.ByStatus) {
			return int64(summary.ByStatus[i])
		}
		return 0
	}
	return objectOf(
		fld("interlocuteurs", core.IntValue(int64(summary.Contacts))),             //nolint:misspell // internal key, translated at the boundary
		fld("jamais_presente", core.IntValue(statusAt(0))),                        //nolint:misspell // internal key, translated at the boundary
		fld("sans_fiche", core.IntValue(statusAt(1))),                             //nolint:misspell // internal key, translated at the boundary
		fld("style_non_valide", core.IntValue(statusAt(2))),                       //nolint:misspell // internal key, translated at the boundary
		fld("sans_mandat", core.IntValue(statusAt(3))),                            //nolint:misspell // internal key, translated at the boundary
		fld("a_qualifier", core.IntValue(statusAt(4))),                            //nolint:misspell // internal key, translated at the boundary
		fld("ont_ecrit_au_titulaire", core.IntValue(int64(summary.WroteToOwner))), //nolint:misspell // internal key, translated at the boundary
		fld("titulaire_leur_a_ecrit", core.IntValue(int64(summary.OwnerWrote))),   //nolint:misspell // internal key, translated at the boundary
	)
}

// inventoryUnattachedValue is the unattached one-to-one chats block of the inventory.
func inventoryUnattachedValue(info store.UnattachedInfo) core.Value {
	detail := make([]core.Value, len(info.Detail))
	for i, line := range info.Detail {
		detail[i] = objectOf(
			fld("canal", core.IntValue(line.Channel)),                           //nolint:misspell // internal key, translated at the boundary
			fld("titre", nullableTextValue(line.Title)),                         //nolint:misspell // internal key, translated at the boundary
			fld("messages_titulaire", core.IntValue(int64(line.OwnerMessages))), //nolint:misspell // internal key, translated at the boundary
			fld("raison", core.StringValue(line.Reason)),                        //nolint:misspell // internal key, translated at the boundary
		)
	}
	return objectOf(
		fld("canaux", core.IntValue(int64(info.Channels))),                  //nolint:misspell // internal key, translated at the boundary
		fld("messages_titulaire", core.IntValue(int64(info.OwnerMessages))), //nolint:misspell // internal key, translated at the boundary
		fld("detail", core.ListValue(detail)),                               //nolint:misspell // internal key, translated at the boundary
	)
}

// inventoryLineValue is one contact of the inventory, as the reference shows it.
func inventoryLineValue(line store.InventoryLine) core.Value {
	mandates := make([]core.Value, len(line.Mandate))
	for i, mandate := range line.Mandate {
		mandates[i] = objectOf(
			fld("regle", core.IntValue(mandate.Rule)),     //nolint:misspell // internal key, translated at the boundary
			fld("envoi", core.StringValue(mandate.Send)),  //nolint:misspell // internal key, translated at the boundary
			fld("marque", core.StringValue(mandate.Mark)), //nolint:misspell // internal key, translated at the boundary
			fld("mandat", int64PtrValue(mandate.Mandate)), //nolint:misspell // internal key, translated at the boundary
		)
	}
	followUp := make([]core.Value, len(line.FollowUp))
	for i, follow := range line.FollowUp {
		followUp[i] = objectOf(
			fld("regle", core.IntValue(follow.Rule)),      //nolint:misspell // internal key, translated at the boundary
			fld("niveau", core.StringValue(follow.Level)), //nolint:misspell // internal key, translated at the boundary
		)
	}
	return objectOf(
		fld("id", core.IntValue(line.ID)),
		fld("slug", core.StringValue(line.Slug)),
		fld("nom", core.StringValue(line.Name)), //nolint:misspell // internal key, translated at the boundary
		fld("recu", objectOf( //nolint:misspell // internal key, translated at the boundary
			fld("mail", core.IntValue(int64(line.Received.Mail))),
			fld("chat_1a1", core.IntValue(int64(line.Received.Chat1a1))),
			fld("groupe", core.IntValue(int64(line.Received.Group))), //nolint:misspell // internal key, translated at the boundary
			fld("total", core.IntValue(int64(line.Received.Total))),
		)),
		fld("envoye", objectOf( //nolint:misspell // internal key, translated at the boundary
			fld("mail", core.IntValue(int64(line.Sent.Mail))),
			fld("chat_1a1", core.IntValue(int64(line.Sent.Chat1a1))),
			fld("total", core.IntValue(int64(line.Sent.Total))),
		)),
		fld("envoye_groupes", core.IntValue(int64(line.SentGroups))), //nolint:misspell // internal key, translated at the boundary
		fld("volume", core.IntValue(int64(line.Volume))),
		fld("premier", nullableTextValue(line.First)),          //nolint:misspell // internal key, translated at the boundary
		fld("dernier", nullableTextValue(line.Last)),           //nolint:misspell // internal key, translated at the boundary
		fld("canaux", inventoryChannelsValue(line.Channels)),   //nolint:misspell // internal key, translated at the boundary
		fld("canaux_titres", strListValue(line.ChannelTitles)), //nolint:misspell // internal key, translated at the boundary
		fld("sujets", strListValue(line.Topics)),               //nolint:misspell // internal key, translated at the boundary
		fld("liens", strListValue(line.Links)),                 //nolint:misspell // internal key, translated at the boundary
		fld("fiche", core.BoolValue(line.Card)),                //nolint:misspell // internal key, translated at the boundary
		fld("confiance", nullableTextValue(line.Trust)),        //nolint:misspell // internal key, translated at the boundary
		fld("style", core.StringValue(line.Style)),
		fld("style_propre", core.BoolValue(line.OwnStyle)),                  //nolint:misspell // internal key, translated at the boundary
		fld("mandat", core.ListValue(mandates)),                             //nolint:misspell // internal key, translated at the boundary
		fld("suivi", core.ListValue(followUp)),                              //nolint:misspell // internal key, translated at the boundary
		fld("presente_au_titulaire", core.BoolValue(line.PresentedToOwner)), //nolint:misspell // internal key, translated at the boundary
		fld("presentee_raisons", strListValue(line.PresentationReasons)),    //nolint:misspell // internal key, translated at the boundary
		fld("statuts", strListValue(line.Statuses)),                         //nolint:misspell // internal key, translated at the boundary
	)
}

// inventoryChannelsValue is the per-family channel counts of one inventory line, in the
// reference order (mail, one-to-one chats, groups), not alphabetical.
func inventoryChannelsValue(channels map[string]int) core.Value {
	order := []string{core.FamilyMail, core.FamilyChat1a1, core.FamilyGroup} //nolint:misspell // stored family names, shared with Python
	seen := make(map[string]bool, len(order))
	obj := core.NewOrderedObject()
	for _, key := range order {
		if count, ok := channels[key]; ok {
			obj.Set(key, core.IntValue(int64(count))) //nolint:misspell // stored family name, shared with Python
			seen[key] = true
		}
	}
	extra := make([]string, 0)
	for key := range channels {
		if !seen[key] {
			extra = append(extra, key)
		}
	}
	sort.Strings(extra)
	for _, key := range extra {
		obj.Set(key, core.IntValue(int64(channels[key]))) //nolint:misspell // stored family name, shared with Python
	}
	return core.ObjectValue(obj)
}

// topicScopeValues are the stored topic scopes for `topic list --scope`.
var topicScopeValues = []string{"assistant", "agent_de_projet", "titulaire_seul", "ne_pas_traiter"} //nolint:misspell // stored values, shared with Python

// runTopic answers the `topic` group.
func runTopic(argv []string, req request, prog0 string, stdout, stderr io.Writer) int {
	return runGroup(argv, req, prog0, stdout, stderr, topicGroupDecl())
}

func topicGroupDecl() groupDecl {
	verbs := map[string]verbDecl{
		"list": {
			internal: "sujet lister", //nolint:misspell // internal command name, translated at the boundary
			decl: commandDecl{options: []optDecl{
				{flag: "--scope", dest: "perimetre", kind: optChoice, choices: topicScopeValues}, //nolint:misspell // internal dest name
			}},
			native: topicListVerb,
		},
		"repo": {internal: "sujet depot", decl: topicRepoDecl(), native: topicRepoVerb}, //nolint:misspell // internal command name, translated at the boundary
		"set":  {internal: "sujet poser", decl: topicSetDecl(), native: topicSetVerb},   //nolint:misspell // internal command name, translated at the boundary
	}
	return groupDecl{object: "topic", verbs: verbs, order: sortedVerbs(verbs)}
}

// topicListVerb answers `topic list` natively.
func topicListVerb(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) int {
	result, err := native.db.TopicList(context.Background(), v.choice("perimetre")) //nolint:misspell // internal dest name
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	values := make([]core.Value, len(result.Topics))
	for i, topic := range result.Topics {
		values[i] = objectOf(
			fld("id", core.IntValue(topic.ID)),
			fld("slug", core.StringValue(topic.Slug)),
			fld("libelle", core.StringValue(topic.Caption)),                //nolint:misspell // internal key, translated at the boundary
			fld("perimetre", core.StringValue(topic.Scope)),                //nolint:misspell // internal key, translated at the boundary
			fld("depot", nullableTextValue(topic.Repo)),                    //nolint:misspell // internal key, translated at the boundary
			fld("projet_tracker", nullableTextValue(topic.TrackerProject)), //nolint:misspell // internal key, translated at the boundary
			fld("mots_cles", nullableTextValue(topic.Keywords)),            //nolint:misspell // internal key, translated at the boundary
		)
	}
	data := objectOf(
		fld("sujets", core.ListValue(values)), //nolint:misspell // internal key, translated at the boundary
	)
	return succeed(native, internal, data, nil, wantJSON, stdout, stderr)
}

// caseStateValues are the stored case states (`dossier_lister --etat`).
var caseStateValues = []string{"ouvert", "attente_titulaire", "attente_tiers", "clos", "abandonne"} //nolint:misspell // stored values, shared with Python

// runCase answers the `case` group.
func runCase(argv []string, req request, prog0 string, stdout, stderr io.Writer) int {
	return runGroup(argv, req, prog0, stdout, stderr, caseGroupDecl())
}

func caseGroupDecl() groupDecl {
	verbs := map[string]verbDecl{
		"link": {internal: "dossier lier", decl: caseLinkDecl(), native: caseLinkVerb}, //nolint:misspell // internal command name, translated at the boundary
		"list": {
			internal: "dossier lister", //nolint:misspell // internal command name, translated at the boundary
			decl: commandDecl{options: []optDecl{
				{flag: "--state", dest: "etat", kind: optChoice, choices: caseStateValues}, //nolint:misspell // internal dest name
				{flag: "--all", dest: "tous", kind: optFlag},                               //nolint:misspell // internal dest name
				{flag: "--limit", dest: "limite", kind: optInt},                            //nolint:misspell // internal dest name
			}},
			native: caseListVerb,
		},
		"open": {internal: "dossier ouvrir", decl: caseOpenDecl(), native: caseOpenVerb}, //nolint:misspell // internal command name, translated at the boundary
		"show": {
			internal: "dossier voir", //nolint:misspell // internal command name, translated at the boundary
			decl:     commandDecl{positionals: []posDecl{{name: "id", required: true}}},
			native:   caseShowVerb,
		},
		"state":  {internal: "dossier etat", decl: caseStateDecl(), native: caseStateVerb},     //nolint:misspell // internal command name, translated at the boundary
		"unlink": {internal: "dossier delier", decl: caseUnlinkDecl(), native: caseUnlinkVerb}, //nolint:misspell // internal command name, translated at the boundary
	}
	return groupDecl{object: "case", verbs: verbs, order: sortedVerbs(verbs)}
}

// caseLabel is the public name of the case table in refusal texts.
func caseLabel(native nativeRead) string {
	return native.rt.tr.TOr("label.table.dossier", "dossier") //nolint:misspell // internal message key
}

// caseListVerb answers `case list` natively.
func caseListVerb(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) int {
	sink := &warnSink{}
	result, err := native.db.CaseList(context.Background(), store.CaseListOptions{
		State:    v.choice("etat"),     //nolint:misspell // internal dest name
		All:      v.flag("tous"),       //nolint:misspell // internal dest name
		Limit:    v.limitPtr("limite"), //nolint:misspell // internal dest name
		Location: native.rt.loc,
		Warn:     sink.add,
	})
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	values := make([]core.Value, len(result.Cases))
	for i, line := range result.Cases {
		values[i] = caseSummaryValue(line)
	}
	data := objectOf(
		fld("dossiers", core.ListValue(values)), //nolint:misspell // internal key, translated at the boundary
		fld("total", core.IntValue(int64(result.Total))),
		fld("tronque", core.BoolValue(result.Truncated)), //nolint:misspell // internal key, translated at the boundary
	)
	return succeed(native, internal, data, sink.lines, wantJSON, stdout, stderr)
}

// caseSummaryValue is one case as listed (`resume_dossier`).
func caseSummaryValue(line store.CaseSummaryLine) core.Value {
	return objectOf(
		fld("id", core.IntValue(line.ID)),
		fld("titre", core.StringValue(line.Title)),                 //nolint:misspell // internal key, translated at the boundary
		fld("etat", core.StringValue(line.State)),                  //nolint:misspell // internal key, translated at the boundary
		fld("echeance", nullableTextValue(line.Deadline)),          //nolint:misspell // internal key, translated at the boundary
		fld("ne_jamais_relancer", core.BoolValue(line.NeverRetry)), //nolint:misspell // internal key, translated at the boundary
		fld("ouvert_le", nullableTextValue(line.OpenedAt)),         //nolint:misspell // internal key, translated at the boundary
		fld("clos_le", nullableTextValue(line.ClosedAt)),           //nolint:misspell // internal key, translated at the boundary
	)
}

// caseShowVerb answers `case show` natively.
func caseShowVerb(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) int {
	raw := v.pos(0)
	id, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	if err != nil {
		reason := native.rt.tr.T("msg.services_memoire.numeric_id_expected", //nolint:misspell // internal message key
			core.StringParam("nom", caseLabel(native)), core.StringParam("valeur", raw)) //nolint:misspell // internal param names
		return failUsage(native, internal, reason, wantJSON, stdout, stderr)
	}
	profile, err := native.db.CaseShow(context.Background(), id, native.rt.loc)
	if err != nil {
		if errors.Is(err, store.ErrCaseNotFound) {
			reason := native.rt.tr.T("msg.services_memoire.not_found", //nolint:misspell // internal message key
				core.StringParam("nom", caseLabel(native)), core.IntParam("id", id)) //nolint:misspell // internal param name
			return failCode(native, internal, "introuvable", reason, wantJSON, stdout, stderr) //nolint:misspell // internal error code
		}
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	return succeed(native, internal, caseProfileValue(profile), nil, wantJSON, stdout, stderr)
}

// caseProfileValue is the full card of a case, as the reference builds it.
func caseProfileValue(profile store.CaseProfile) core.Value {
	obj := caseSummaryValue(store.CaseSummaryLine{
		ID: profile.ID, Title: profile.Title, State: profile.State, Deadline: profile.Deadline,
		NeverRetry: profile.NeverRetry, OpenedAt: profile.OpenedAt, ClosedAt: profile.ClosedAt,
	}).Object
	if profile.Topic == nil {
		obj.Set("sujet", core.NullValue()) //nolint:misspell // internal key, translated at the boundary
	} else {
		obj.Set("sujet", objectOf( //nolint:misspell // internal key, translated at the boundary
			fld("slug", core.StringValue(profile.Topic.Slug)),
			fld("libelle", core.StringValue(profile.Topic.Caption)), //nolint:misspell // internal key, translated at the boundary
			fld("perimetre", core.StringValue(profile.Topic.Scope)), //nolint:misspell // internal key, translated at the boundary
		))
	}
	states := make([]core.Value, len(profile.States))
	for i, state := range profile.States {
		states[i] = objectOf(
			fld("etat", core.StringValue(state.State)),     //nolint:misspell // internal key, translated at the boundary
			fld("le", nullableTextValue(state.At)),         //nolint:misspell // internal key, translated at the boundary
			fld("par", core.StringValue(state.By)),         //nolint:misspell // internal key, translated at the boundary
			fld("raison", nullableTextValue(state.Reason)), //nolint:misspell // internal key, translated at the boundary
		)
	}
	obj.Set("etats", core.ListValue(states)) //nolint:misspell // internal key, translated at the boundary
	people := make([]core.Value, len(profile.People))
	for i, person := range profile.People {
		people[i] = objectOf(
			fld("id", core.IntValue(person.ID)),
			fld("slug", core.StringValue(person.Slug)),
			fld("nom", core.StringValue(person.Name)),   //nolint:misspell // internal key, translated at the boundary
			fld("role", nullableTextValue(person.Role)), //nolint:misspell // internal key, translated at the boundary
		)
	}
	obj.Set("personnes", core.ListValue(people)) //nolint:misspell // internal key, translated at the boundary
	links := make([]core.Value, len(profile.Links))
	for i, link := range profile.Links {
		links[i] = objectOf(
			fld("id", core.IntValue(link.ID)),
			fld("systeme", core.StringValue(link.System)), //nolint:misspell // internal key, translated at the boundary
			fld("type", core.StringValue(link.Type)),
			fld("valeur", core.StringValue(link.Value)),     //nolint:misspell // internal key, translated at the boundary
			fld("libelle", nullableTextValue(link.Caption)), //nolint:misspell // internal key, translated at the boundary
		)
	}
	obj.Set("liens", core.ListValue(links)) //nolint:misspell // internal key, translated at the boundary
	messages := make([]core.Value, len(profile.Messages))
	for i, message := range profile.Messages {
		messages[i] = objectOf(
			fld("id", core.IntValue(message.ID)),
			fld("recu_paris", nullableTextValue(message.ReceivedAt)), //nolint:misspell // internal key, translated at the boundary
			fld("auteur", nullableTextValue(message.Author)),         //nolint:misspell // internal key, translated at the boundary
			fld("objet", nullableTextValue(message.Subject)),         //nolint:misspell // internal key, translated at the boundary
			fld("statut", core.StringValue(message.Status)),          //nolint:misspell // internal key, translated at the boundary
		)
	}
	obj.Set("messages", core.ListValue(messages))
	notes := make([]core.Value, len(profile.Notes))
	for i, note := range profile.Notes {
		notes[i] = objectOf(
			fld("texte", core.StringValue(note.Text)),    //nolint:misspell // internal key, translated at the boundary
			fld("auteur", core.StringValue(note.Author)), //nolint:misspell // internal key, translated at the boundary
			fld("du", nullableTextValue(note.From)),      //nolint:misspell // internal key, translated at the boundary
		)
	}
	obj.Set("notes", core.ListValue(notes))
	return core.ObjectValue(obj)
}

// runGroupAnswers answers the `group` group.
func runGroupAnswers(argv []string, req request, prog0 string, stdout, stderr io.Writer) int {
	return runGroup(argv, req, prog0, stdout, stderr, groupAnswerDecl())
}

func groupAnswerDecl() groupDecl {
	verbs := map[string]verbDecl{
		"add": {internal: "groupe ajouter"}, //nolint:misspell // internal command name, translated at the boundary
		"list": {
			internal: "groupe lister", //nolint:misspell // internal command name, translated at the boundary
			native:   groupListVerb,
		},
		"member": {internal: "groupe membre"}, //nolint:misspell // internal command name, translated at the boundary
		"show": {
			internal: "groupe voir", //nolint:misspell // internal command name, translated at the boundary
			decl:     commandDecl{positionals: []posDecl{{name: "ref", required: true}}},
			native:   groupShowVerb,
		},
	}
	return groupDecl{object: "group", verbs: verbs, order: sortedVerbs(verbs)}
}

// groupListVerb answers `group list` natively.
func groupListVerb(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) int {
	result, err := native.db.GroupList(context.Background(), native.rt.loc)
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	values := make([]core.Value, len(result.Groups))
	for i, group := range result.Groups {
		values[i] = objectOf(
			fld("id", core.IntValue(group.ID)),
			fld("slug", core.StringValue(group.Slug)),
			fld("nom", core.StringValue(group.Name)),    //nolint:misspell // internal key, translated at the boundary
			fld("membres", strListValue(group.Members)), //nolint:misspell // internal key, translated at the boundary
		)
	}
	data := objectOf(
		fld("groupes", core.ListValue(values)), //nolint:misspell // internal key, translated at the boundary
	)
	return succeed(native, internal, data, nil, wantJSON, stdout, stderr)
}

// groupShowVerb answers `group show` natively.
func groupShowVerb(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) int {
	ref := v.pos(0)
	profile, err := native.db.GroupShow(context.Background(), ref, nowISO(native), native.rt.loc)
	if err != nil {
		if errors.Is(err, store.ErrGroupNotFound) {
			refusal := entityRefusal(native, "msg.services_regles.kind_group", ref, nil)
			return failCode(native, internal, refusal.code, refusal.reason, wantJSON, stdout, stderr)
		}
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	obj := core.NewOrderedObject(
		fld("id", core.IntValue(profile.ID)),
		fld("slug", core.StringValue(profile.Slug)),
		fld("nom", core.StringValue(profile.Name)), //nolint:misspell // internal key, translated at the boundary
	)
	members := make([]core.Value, len(profile.Members))
	for i, member := range profile.Members {
		members[i] = objectOf(
			fld("id", core.IntValue(member.ID)),
			fld("slug", core.StringValue(member.Slug)),
			fld("nom", core.StringValue(member.Name)),      //nolint:misspell // internal key, translated at the boundary
			fld("depuis", nullableTextValue(member.Since)), //nolint:misspell // internal key, translated at the boundary
		)
	}
	obj.Set("membres", core.ListValue(members)) //nolint:misspell // internal key, translated at the boundary
	mandates := make([]core.Value, len(profile.Mandates))
	for i, usage := range profile.Mandates {
		mandates[i] = objectOf(
			fld("mandat", int64PtrValue(usage.Mandate)),  //nolint:misspell // internal key, translated at the boundary
			fld("titre", nullableTextValue(usage.Title)), //nolint:misspell // internal key, translated at the boundary
			fld("etat", nullableTextValue(usage.State)),  //nolint:misspell // internal key, translated at the boundary
			fld("envoi", core.StringValue(usage.Send)),   //nolint:misspell // internal key, translated at the boundary
		)
	}
	obj.Set("mandats", core.ListValue(mandates)) //nolint:misspell // internal key, translated at the boundary
	ruleIDs := make([]core.Value, len(profile.Rules))
	for i, id := range profile.Rules {
		ruleIDs[i] = core.IntValue(id)
	}
	obj.Set("regles", core.ListValue(ruleIDs)) //nolint:misspell // internal key, translated at the boundary
	if len(profile.Trace) > 0 {
		trace := make([]core.Value, len(profile.Trace))
		for i, line := range profile.Trace {
			trace[i] = objectOf(
				fld("le", nullableTextValue(line.At)),           //nolint:misspell // internal key, translated at the boundary
				fld("personne", nullableTextValue(line.Person)), //nolint:misspell // internal key, translated at the boundary
				fld("retire", core.BoolValue(line.Removed)),     //nolint:misspell // internal key, translated at the boundary
				fld("par", core.StringValue(line.By)),           //nolint:misspell // internal key, translated at the boundary
			)
		}
		obj.Set("trace", core.ListValue(trace))
	}
	return succeed(native, internal, core.ObjectValue(obj), nil, wantJSON, stdout, stderr)
}
