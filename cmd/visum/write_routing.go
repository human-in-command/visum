// `repo qualify` versions what it sets, and protects it once the owner stated it.
package main

import (
	"context"
	"errors"
	"io"
	"strconv"
	"strings"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

func repoQualifyDecl() verbDecl {
	return verbDecl{
		internal: "depot qualifier", //nolint:misspell // internal command name, translated at the boundary
		decl: commandDecl{
			positionals: []posDecl{{name: "depot", required: true, public: "repo", help: "arg.repo qualify.repo"}},
			options: []optDecl{
				{flag: "--machine", dest: "poste", kind: optText, help: "arg.depot qualifier.poste"},
				{flag: "--order", dest: "ordre", kind: optInt, help: "arg.repo qualify.order"},
				{flag: "--path", dest: "chemin", kind: optText, help: "arg.repo qualify.path"},
				{flag: "--directory-name", dest: "nom_annuaire", kind: optText, help: "arg.depot qualifier.nom-annuaire"},
				{flag: "--directory-listed", dest: "coche_annuaire", kind: optChoice, choices: []string{"0", "1"}, help: "arg.depot qualifier.coche-annuaire", metavar: "DIRECTORY_LISTED"},
				{flag: "--tool", dest: "outil", kind: optText, help: "arg.outil"},
				{flag: "--model", dest: "modele", kind: optText, help: "arg.repo qualify.model"},
				{flag: "--note", dest: "note", kind: optText, help: "arg.repo qualify.note"},
				{flag: "--role", dest: "role", kind: optText, help: "arg.repo qualify.role"},
				{flag: "--address", dest: "adresse", kind: optText, help: "arg.depot qualifier.adresse"},
				{flag: "--thread", dest: "fil", kind: optInt, help: "arg.repo qualify.thread"},
				{flag: "--source", dest: "source", kind: optChoice, choices: core.TopicRepoSources, help: "arg.source"}, //nolint:misspell // internal dest name, shared with Python
				approvalOption(false),
			},
		},
		native: repoQualifyVerb,
	}
}

func repoQualifyVerb(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) int {
	source := v.choice("source")
	if source == "" {
		source = "suppose" //nolint:misspell // stored default source, shared with Python
	}
	paroleID := int64(0)
	if source == "dit_titulaire" { //nolint:misspell // stored source value, shared with Python
		var code int
		var ok bool
		paroleID, code, ok = memoryApproval(native, v, internal, true, wantJSON, stdout, stderr) //nolint:misspell // internal dest name
		if !ok {
			return code
		}
	}
	ref := strings.TrimSpace(v.pos(0))
	if _, err := native.db.RepoResolveRef(context.Background(), ref); err != nil {
		if errors.Is(err, store.ErrRepoNotFound) {
			reason := native.rt.tr.T("msg.routage.repo_not_found", core.StringParam("depot", ref)) //nolint:misspell // internal message key
			return failCode(native, internal, "introuvable", reason, wantJSON, stdout, stderr)     //nolint:misspell // internal error code
		}
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	poste := v.text("poste")
	adresse := v.text("adresse")
	if reason := repoQualifyMisuse(native, v); reason != "" {
		return failUsage(native, internal, reason, wantJSON, stdout, stderr)
	}
	coche, err := repoDirectoryListed(v)
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	ctx := context.Background()
	result, err := native.db.DepotQualify(ctx, store.DepotQualifyInput{
		DepotRef:  ref,
		Poste:     poste,
		Order:     givenInt(v, "ordre"),
		Path:      textOptPtr(v, "chemin"),
		DirName:   textOptPtr(v, "nom_annuaire"),
		DirListed: coche,
		Tool:      textOptPtr(v, "outil"),
		Model:     textOptPtr(v, "modele"),
		Note:      textOptPtr(v, "note"),
		Address:   adresse,
		Role:      textOptPtr(v, "role"),
		Fil:       givenInt(v, "fil"),
		AgentNote: textOptPtr(v, "note"),
		Source:    source,
		ParoleID:  paroleID,
		By:        v.globals.actor,
		Now:       nowISO(native),
	})
	if err != nil {
		switch {
		case errors.Is(err, store.ErrRepoNotFound):
			reason := native.rt.tr.T("msg.routage.repo_not_found", core.StringParam("depot", strings.TrimSpace(v.pos(0)))) //nolint:misspell // internal message key
			return failCode(native, internal, "introuvable", reason, wantJSON, stdout, stderr)                             //nolint:misspell // internal error code
		default:
			return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
		}
	}
	return succeed(native, internal, repoQualifyValue(result), nil, wantJSON, stdout, stderr)
}

func repoQualifyMisuse(native nativeRead, v *leafValues) string {
	if !v.has("poste") && (v.has("ordre") || v.has("chemin") || v.has("nom_annuaire") || v.has("outil") ||
		v.has("modele") || v.has("coche_annuaire")) {
		return native.rt.tr.T("msg.routage.machine_options_need_machine") //nolint:misspell // internal message key
	}
	if !v.has("adresse") && (v.has("role") || v.has("fil")) {
		return native.rt.tr.T("msg.routage.agent_options_need_address") //nolint:misspell // internal message key
	}
	if !v.has("poste") && !v.has("adresse") {
		return native.rt.tr.T("msg.routage.nothing_to_qualify") //nolint:misspell // internal message key
	}
	return ""
}

func givenInt(v *leafValues, dest string) *int64 {
	if !v.has(dest) {
		return nil
	}
	n, _ := v.intValue(dest)
	return &n
}

func repoDirectoryListed(v *leafValues) (*int64, error) {
	if !v.has("coche_annuaire") {
		return nil, nil
	}
	n, err := strconv.Atoi(strings.TrimSpace(v.choice("coche_annuaire")))
	if err != nil {
		return nil, err
	}
	listed := int64(n)
	return &listed, nil
}

func repoQualifyValue(result store.DepotQualifyResult) core.Value {
	faits := make([]core.Value, len(result.Faits))
	for i, f := range result.Faits {
		faits[i] = objectOf(
			fld("quoi", core.StringValue(f.Quoi)),         //nolint:misspell // internal key, translated at the boundary
			fld("resultat", core.StringValue(f.Resultat)), //nolint:misspell // internal key, translated at the boundary
		)
	}
	return objectOf(
		fld("depot", core.StringValue(result.Depot)),                  //nolint:misspell // internal key, translated at the boundary
		fld("faits", core.ListValue(faits)),                           //nolint:misspell // internal key, translated at the boundary
		fld("statut_routage", core.StringValue(result.StatutRoutage)), //nolint:misspell // internal key, translated at the boundary
		fld("manque", strListValue(result.Manque)),                    //nolint:misspell // internal key, translated at the boundary
	)
}
