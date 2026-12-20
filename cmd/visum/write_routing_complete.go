// The native `repo complete` write (ported from `depot_completer`, `motifs_dossiers`,
// `poste_principal`, `trouver_dossiers_git` and `_inventaire` of `assistant/services_routage.py`):
// repositories are filled from the real world — the router's outer directory, the git folders of
// `[routage] dossiers` — without guessing and without ever deleting a machine the real world no
// longer lists. This file reads the configuration and the machine, asks the planner and words the
// answer; the writes live in the store.
package main

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/human-in-command/visum/internal/connectors/router"
	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// repoCompleteDecl is the native `repo complete [--dry-run]`.
func repoCompleteDecl() verbDecl {
	return verbDecl{
		internal: "depot completer", //nolint:misspell // internal command name, translated at the boundary
		decl: commandDecl{
			options: []optDecl{
				{flag: "--dry-run", dest: "a_sec", kind: optFlag}, //nolint:misspell // internal dest name
			},
		},
		native: repoCompleteVerb,
	}
}

// repoCompleteVerb answers `repo complete`.
func repoCompleteVerb(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) int {
	ctx := context.Background()
	var warnings []string
	machines := externalInventory(ctx, native, &warnings)
	folders := findGitFolders(folderPatterns(native))
	principal := mainMachine(native)
	seeds, err := native.db.RepoSeeds(ctx)
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	plan := core.PlanRepoFill(native.rt.tr, seeds, machines, folders, principal)
	dryRun := v.flag("a_sec") //nolint:misspell // internal dest name
	data := repoCompleteData(native, plan, machines, folders, principal, dryRun)
	if !dryRun {
		result, err := native.db.DepotComplete(ctx, store.DepotCompleteInput{
			Plan: plan, Home: userHome(), By: v.globals.actor, Now: nowISO(native)})
		if err != nil {
			return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
		}
		data = repoCompleteAppliedData(native, plan, machines, folders, principal, result)
	}
	return succeed(native, internal, data, warnings, wantJSON, stdout, stderr)
}

// folderPatterns is `[routage] dossiers`: comma-separated glob patterns, empty means no folder read.
func folderPatterns(native nativeRead) []string {
	raw := native.rt.conf.Opt("routage", "dossiers") //nolint:misspell // configuration name, shared with Python
	out := []string{}
	for _, pattern := range strings.Split(raw, ",") {
		if trimmed := strings.TrimSpace(pattern); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

// mainMachine is `[routage] poste_principal`, or the machine's host name.
func mainMachine(native nativeRead) string {
	if named := native.rt.conf.Opt("routage", "poste_principal"); named != "" { //nolint:misspell // configuration name, shared with Python
		return named
	}
	host, err := os.Hostname()
	if err != nil {
		return ""
	}
	return host
}

// externalInventory is `_inventaire`: the outer directory of the active router, seen by machine;
// nothing when the router has none, a warning and nothing when it fails.
func externalInventory(ctx context.Context, native nativeRead, warnings *[]string) []core.ProjectMachineView {
	name := strings.TrimSpace(native.rt.conf.Opt("routage", "routeur"))
	if name == "" || name == "base" {
		return []core.ProjectMachineView{}
	}
	command, err := router.NewFromConfig(native.rt.conf, name)
	if err != nil {
		repoInventoryWarning(native, warnings, name, err)
		return []core.ProjectMachineView{}
	}
	projects, present, err := command.Projects(ctx)
	if err != nil {
		repoInventoryWarning(native, warnings, name, err)
		return []core.ProjectMachineView{}
	}
	if !present {
		return []core.ProjectMachineView{}
	}
	return core.MachinesFromProjects(projects)
}

func repoInventoryWarning(native nativeRead, warnings *[]string, name string, err error) {
	*warnings = append(*warnings, native.rt.tr.T("msg.routage.inventory_unavailable", //nolint:misspell // internal message key
		core.StringParam("routeur", name), core.StringParam("detail", err.Error()))) //nolint:misspell // locale parameter name
}

// findGitFolders is `trouver_dossiers_git`: the folders matching the patterns that carry a `.git`,
// read-only, each seen once.
func findGitFolders(patterns []string) []core.GitFolder {
	seen := map[string]bool{}
	out := []core.GitFolder{}
	for _, pattern := range patterns {
		matches, err := filepath.Glob(expandUser(pattern))
		if err != nil {
			continue
		}
		sort.Strings(matches)
		for _, path := range matches {
			if seen[path] {
				continue
			}
			seen[path] = true
			info, err := os.Stat(path)
			if err != nil || !info.IsDir() {
				continue
			}
			if _, err := os.Stat(filepath.Join(path, ".git")); err != nil {
				continue
			}
			out = append(out, core.GitFolder{Name: filepath.Base(path), Path: path})
		}
	}
	return out
}

func userHome() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return home
}

// repoCompleteResume is the `resume` half of the answer: what was read of the real world.
func repoCompleteResume(native nativeRead, machines []core.ProjectMachineView, folders []core.GitFolder,
	principal string, dryRun bool) core.Value {
	names := make([]string, 0, len(machines))
	for _, machine := range machines {
		names = append(names, machine.Machine)
	}
	principalValue := core.StringValue(principal)
	if principal == "" {
		principalValue = core.NullValue()
	}
	return objectOf(
		fld("dossiers_git", core.IntValue(int64(len(folders)))), //nolint:misspell // internal key, translated at the boundary
		fld("postes_annuaire", strListValue(names)),             //nolint:misspell // internal key, translated at the boundary
		fld("poste_principal", principalValue),                  //nolint:misspell // internal key, translated at the boundary
		fld("a_sec", core.BoolValue(dryRun)),                    //nolint:misspell // internal key, translated at the boundary
	)
}

// repoCompleteData words the dry-run answer: the plan as it stands, nothing written.
func repoCompleteData(native nativeRead, plan core.RepoFillPlan, machines []core.ProjectMachineView,
	folders []core.GitFolder, principal string, dryRun bool) core.Value {
	detail := make([]core.Value, 0, len(plan.Entries))
	for _, entry := range plan.Entries {
		machineNames := []string{}
		for _, machine := range entry.Machines {
			machineNames = append(machineNames, machine.Name)
		}
		addresses := []string{}
		for _, agent := range entry.Agents {
			addresses = append(addresses, agent.Address)
		}
		sort.Strings(machineNames)
		sort.Strings(addresses)
		sources := sortedUnique(entry.Sources)
		detail = append(detail, objectOf(
			fld("depot", core.StringValue(entry.Name)), //nolint:misspell // internal key, translated at the boundary
			fld("nouveau", core.BoolValue(entry.New)),  //nolint:misspell // internal key, translated at the boundary
			fld("postes", strListValue(machineNames)),  //nolint:misspell // internal key, translated at the boundary
			fld("agents", strListValue(addresses)),     //nolint:misspell // internal key, translated at the boundary
			fld("sources", strListValue(sources)),      //nolint:misspell // internal key, translated at the boundary
		))
	}
	return repoCompleteAnswer(native, plan, machines, folders, principal, dryRun,
		objectOf(
			fld("depots_crees", core.IntValue(0)),            //nolint:misspell // internal key, translated at the boundary
			fld("postes", core.IntValue(0)),                  //nolint:misspell // internal key, translated at the boundary
			fld("agents", core.IntValue(0)),                  //nolint:misspell // internal key, translated at the boundary
			fld("inchanges", core.IntValue(0)),               //nolint:misspell // internal key, translated at the boundary
			fld("conserves_dit_titulaire", core.IntValue(0)), //nolint:misspell // internal key, translated at the boundary
		), detail, core.NullValue())
}

// repoCompleteAppliedData words the answer once the plan was applied.
func repoCompleteAppliedData(native nativeRead, plan core.RepoFillPlan, machines []core.ProjectMachineView,
	folders []core.GitFolder, principal string, result store.DepotCompleteResult) core.Value {
	detail := make([]core.Value, 0, len(result.Detail))
	for _, line := range result.Detail {
		detail = append(detail, objectOf(
			fld("depot", core.StringValue(line.Depot)),                  //nolint:misspell // internal key, translated at the boundary
			fld("nouveau", core.BoolValue(line.New)),                    //nolint:misspell // internal key, translated at the boundary
			fld("statut_routage", core.StringValue(line.RoutingStatus)), //nolint:misspell // internal key, translated at the boundary
		))
	}
	totals := objectOf(
		fld("depots_crees", core.IntValue(int64(result.Created))),              //nolint:misspell // internal key, translated at the boundary
		fld("postes", core.IntValue(int64(result.Machines))),                   //nolint:misspell // internal key, translated at the boundary
		fld("agents", core.IntValue(int64(result.Agents))),                     //nolint:misspell // internal key, translated at the boundary
		fld("inchanges", core.IntValue(int64(result.Unchanged))),               //nolint:misspell // internal key, translated at the boundary
		fld("conserves_dit_titulaire", core.IntValue(int64(result.Conserved))), //nolint:misspell // internal key, translated at the boundary
	)
	return repoCompleteAnswer(native, plan, machines, folders, principal, false, totals, detail,
		repoCompleteBalance(native))
}

// repoCompleteBalance is the `bilan` half: how the repositories now stand (`depot_lister`).
func repoCompleteBalance(native nativeRead) core.Value {
	listed, err := native.db.RepoList(context.Background(), "")
	if err != nil {
		return core.NullValue()
	}
	qualified := int64(0)
	toQualify := int64(0)
	names := []string{}
	for _, repo := range listed.Repos {
		if repo.RoutingStatus == core.RoutingStatusQualified {
			qualified++
			continue
		}
		toQualify++
		if !repo.Pseudo {
			names = append(names, repo.Name)
		}
	}
	return objectOf(
		fld("qualifies", core.IntValue(qualified)),   //nolint:misspell // internal key, translated at the boundary
		fld("a_qualifier", core.IntValue(toQualify)), //nolint:misspell // internal key, translated at the boundary
		fld("a_qualifier_noms", strListValue(names)), //nolint:misspell // internal key, translated at the boundary
	)
}

func repoCompleteAnswer(native nativeRead, plan core.RepoFillPlan, machines []core.ProjectMachineView,
	folders []core.GitFolder, principal string, dryRun bool, totals core.Value, detail []core.Value,
	balance core.Value) core.Value {
	ignored := make([]core.Value, 0, len(plan.Ignored))
	for _, line := range plan.Ignored {
		ignored = append(ignored, objectOf(
			fld("depot", core.StringValue(line.Name)),    //nolint:misspell // internal key, translated at the boundary
			fld("raison", core.StringValue(line.Reason)), //nolint:misspell // internal key, translated at the boundary
		))
	}
	missing := make([]core.Value, 0, len(plan.Missing))
	for _, line := range plan.Missing {
		missing = append(missing, objectOf(
			fld("poste", core.StringValue(line.Machine)), //nolint:misspell // internal key, translated at the boundary
			fld("depot", core.StringValue(line.Name)),    //nolint:misspell // internal key, translated at the boundary
		))
	}
	return objectOf(
		fld("resume", repoCompleteResume(native, machines, folders, principal, dryRun)), //nolint:misspell // internal key, translated at the boundary
		fld("totaux", totals),                               //nolint:misspell // internal key, translated at the boundary
		fld("bilan", balance),                               //nolint:misspell // internal key, translated at the boundary
		fld("detail", core.ListValue(detail)),               //nolint:misspell // internal key, translated at the boundary
		fld("ignores", core.ListValue(ignored)),             //nolint:misspell // internal key, translated at the boundary
		fld("manquants_sur_poste", core.ListValue(missing)), //nolint:misspell // internal key, translated at the boundary
	)
}

func sortedUnique(values []string) []string {
	sorted := append([]string{}, values...)
	sort.Strings(sorted)
	out := []string{}
	for _, value := range sorted {
		if len(out) == 0 || out[len(out)-1] != value {
			out = append(out, value)
		}
	}
	return out
}
