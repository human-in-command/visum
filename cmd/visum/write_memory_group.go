// The native group writes (ported from `cmd_ajouter` and `cmd_membre` of
// `assistant/services_groupe.py`): `group add` creates a group with its first members, `group
// member` puts people in or takes them out, on the owner's approval when a mode or a mandate uses
// the group. The SQL is the store's, the pure rules the core's; this file reads the options,
// gates the approval and words the refusals.

//nolint:misspell // the internal command names of the registry are French, byte for byte
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// groupAddDecl is the native `group add <name> [--person <person>...]`.
func groupAddDecl() commandDecl {
	return commandDecl{
		positionals: []posDecl{{name: "name", required: true, help: "arg.groupe ajouter.nom"}},
		options: []optDecl{
			{flag: "--person", dest: "personne", kind: optAppendText, help: "arg.groupe ajouter.personne"}, //nolint:misspell // internal dest name
		},
	}
}

// groupMemberDecl is the native
// `group member <ref> --person <person>... [--remove] [--approval <reference>]`.
func groupMemberDecl() commandDecl {
	return commandDecl{
		positionals: []posDecl{{name: "ref", required: true, help: "arg.groupe membre.ref"}},
		options: []optDecl{
			{flag: "--person", dest: "personne", kind: optAppendText, required: true, help: "arg.groupe membre.personne"}, //nolint:misspell // internal dest name
			{flag: "--remove", dest: "retirer", kind: optFlag, help: "arg.groupe membre.retirer"},                         //nolint:misspell // internal dest name
			approvalOptionAs(false, "arg.groupe membre.parole"),
		},
	}
}

// groupAddVerb answers `group add`.
func groupAddVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	name := strings.Join(strings.Fields(v.pos(0)), " ")
	slug := core.SlugName(name)
	if slug == "" {
		reason := native.rt.tr.T("msg.services_memoire.empty_slug") //nolint:misspell // internal message key
		return failUsage(native, internal, reason, wantJSON, stdout, stderr)
	}
	people, code, ok := resolveGroupPeople(native, v, internal, wantJSON, stdout, stderr)
	if !ok {
		return code
	}
	profile, err := native.db.GroupAdd(context.Background(), store.GroupAddInput{
		Name: name, Slug: slug, PeopleIDs: people, By: v.globals.actor, //nolint:misspell // internal dest names
		Now: nowISO(native), Loc: native.rt.loc})
	if err != nil {
		if errors.Is(err, store.ErrGroupSlugTaken) {
			reason := native.rt.tr.T("msg.services_groupe.exists", core.StringParam("slug", slug)) //nolint:misspell // internal message key
			return failCode(native, internal, "etat_conflit", reason, wantJSON, stdout, stderr)    //nolint:misspell // internal error code
		}
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	return succeed(native, internal, core.ObjectValue(groupCardObject(profile)), nil, wantJSON, stdout, stderr)
}

// groupMemberVerb answers `group member`: the group is read first, then the people, then the
// change is judged — a real change in a group a mode or a mandate uses needs the owner's
// approval, and the refusal names what uses it.
func groupMemberVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	ref := v.pos(0)
	info, err := native.db.GroupContext(context.Background(), ref, nowISO(native))
	if err != nil {
		if errors.Is(err, store.ErrGroupNotFound) {
			refusal := entityRefusal(native, "msg.services_regles.kind_group", ref, nil)
			return failCode(native, internal, refusal.code, refusal.reason, wantJSON, stdout, stderr)
		}
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	people, code, ok := resolveGroupPeople(native, v, internal, wantJSON, stdout, stderr)
	if !ok {
		return code
	}
	remove := v.flag("retirer") //nolint:misspell // internal dest name
	members := make(map[int64]bool, len(info.Members))
	for personID := range info.Members {
		members[personID] = true
	}
	changes := core.GroupChanges(members, people, remove)
	if core.GroupNeedsApproval(len(changes), len(info.Usages)) && !v.has("parole") {
		refusal := core.Refusal{Code: "parole_absente", Reason: groupInUseMessage(native.rt.tr, info.Name, info.Shown),
			Rule: native.rt.tr.T("regle.parole_titulaire")} //nolint:misspell // internal rule key
		return writeFailure(internal, core.NewRefusals(refusal), native.now, native.rt.loc,
			native.rt.tr, wantJSON, stdout, stderr)
	}
	paroleID, code, ok := memoryApproval(native, v, internal, false, wantJSON, stdout, stderr)
	if !ok {
		return code
	}
	result, err := native.db.GroupMember(context.Background(), store.GroupMemberInput{
		GroupRef: ref, PeopleIDs: people, Remove: remove, ParoleID: paroleID, //nolint:misspell // internal dest names
		By: v.globals.actor, Now: nowISO(native), Loc: native.rt.loc})
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	obj := groupCardObject(result.Profile)
	obj.Set("change", core.BoolValue(result.Changed)) //nolint:misspell // internal key, translated at the boundary
	return succeed(native, internal, core.ObjectValue(obj), nil, wantJSON, stdout, stderr)
}

// groupCardObject is the group card (`services_groupe._fiche`): its id, slug and name, its
// members, the mandates and the rules that use it. `group show` adds the trace on top.
func groupCardObject(profile store.GroupProfile) core.OrderedObject {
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
	return obj
}

// groupInUseMessage is the reason a group change needs the owner's approval: the group and the mode-matrix
// lines that use it, each named by its mandate or by its send mode. usages are those the caller sees: with none to
// name, the sentence lists nothing.
func groupInUseMessage(tr *core.Translator, name string, usages []store.GroupUsageLine) string {
	if len(usages) == 0 {
		return tr.T("msg.services_groupe.in_use_unlisted", //nolint:misspell // internal message key
			core.StringParam("nom", name))
	}
	parts := []string{}
	for _, usage := range usages {
		if usage.Mandate != nil {
			title := ""
			if usage.Title != nil {
				title = *usage.Title
			}
			parts = append(parts, fmt.Sprintf("#%d %s", *usage.Mandate, title))
		} else {
			parts = append(parts, tr.Value(usage.Send))
		}
	}
	return tr.T("msg.services_groupe.in_use", //nolint:misspell // internal message key
		core.StringParam("nom", name), core.StringParam("usages", strings.Join(parts, ", ")))
}

// resolveGroupPeople reads the `--person` references of a group write: the exact resolution of
// `services_rule.cible` (an archived person is not there), the first bad reference refuses the call.
func resolveGroupPeople(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) ([]int64, int, bool) {
	people := []int64{}
	for _, ref := range v.all("personne") {
		id, refusal, err := resolveRulePerson(native, ref)
		if err != nil {
			return nil, failUsage(native, internal, err.Error(), wantJSON, stdout, stderr), false
		}
		if refusal != nil {
			return nil, failCode(native, internal, refusal.code, refusal.reason, wantJSON, stdout, stderr), false
		}
		people = append(people, id)
	}
	return people, 0, true
}
