// Outer-inventory projection (ported from `postes_depuis_projets`, `ordonner_postes` and
// `outil_principal` of `assistant/noyau/routage.py`): an outer directory seen by machine, the order
// of a repository's machines, and its preferred tool. Pure: parsed projects in, views out.

package core

import "sort"

// MachinesFromProjects is the per-machine view of an outer directory (`postes_depuis_projets`).
type ProjectMachineView struct {
	Machine  string
	Live     bool
	Repos    []ProjectRepoView
	Sessions []ProjectSessionView
}

// ProjectRepoView is one repository seen on one machine from an outer directory.
type ProjectRepoView struct {
	Repo            string
	DirectoryName   string
	Path            *string
	DirectoryListed bool
	Missing         bool
}

// ProjectSessionView is one agent session seen on one machine.
type ProjectSessionView struct {
	Address string
	Repo    string
	Type    *string
}

// MachinesFromProjects projects an outer directory by machine (`postes_depuis_projets`).
func MachinesFromProjects(projects []ExternalProject) []ProjectMachineView {
	byMachine := map[string]*ProjectMachineView{}
	for _, project := range projects {
		for _, presence := range project.Presences {
			view := byMachine[presence.Machine]
			if view == nil {
				view = &ProjectMachineView{Machine: presence.Machine}
				byMachine[presence.Machine] = view
			}
			if presence.Online != nil && *presence.Online {
				view.Live = true
			}
			view.Repos = append(view.Repos, ProjectRepoView{
				Repo: RepoShortName(project.Name), DirectoryName: project.Name,
				Path: presence.Path, DirectoryListed: true,
			})
		}
		for _, agent := range project.Agents {
			machine := ""
			if agent.Machine != nil {
				machine = *agent.Machine
			} else if len(project.Presences) > 0 {
				machine = project.Presences[0].Machine
			}
			if machine == "" {
				continue
			}
			view := byMachine[machine]
			if view == nil {
				view = &ProjectMachineView{Machine: machine}
				byMachine[machine] = view
			}
			view.Sessions = append(view.Sessions, ProjectSessionView{
				Address: agent.Address, Repo: RepoShortName(project.Name), Type: agent.Type,
			})
		}
	}
	names := make([]string, 0, len(byMachine))
	for name := range byMachine {
		names = append(names, name)
	}
	sort.Strings(names)
	out := make([]ProjectMachineView, 0, len(names))
	for _, name := range names {
		out = append(out, *byMachine[name])
	}
	return out
}

// MachineOrder is one machine with its order (`ordonner_postes` answer).
type MachineOrder struct {
	Machine string
	Order   int
}

// OrderMachines orders the machines of a repository: the main one first, then the live ones, then the
// rest, alphabetic on ties (`ordonner_postes`).
func OrderMachines(names []string, live map[string]bool, main string) []MachineOrder {
	seen := map[string]bool{}
	unique := []string{}
	for _, name := range names {
		if !seen[name] {
			seen[name] = true
			unique = append(unique, name)
		}
	}
	rankOf := func(name string) int {
		if main != "" && name == main {
			return 0
		}
		if live[name] {
			return 1
		}
		return 2
	}
	sort.Slice(unique, func(i, j int) bool {
		if rankOf(unique[i]) != rankOf(unique[j]) {
			return rankOf(unique[i]) < rankOf(unique[j])
		}
		return unique[i] < unique[j]
	})
	out := make([]MachineOrder, 0, len(unique))
	for i, name := range unique {
		out = append(out, MachineOrder{Machine: name, Order: i + 1})
	}
	return out
}

// MainTool is the preferred tool of a repository: `claude-code` when present, else the first declared,
// else nothing (`outil_principal`).
func MainTool(tools []string) *string {
	declared := []string{}
	for _, tool := range tools {
		if tool != "" {
			declared = append(declared, tool)
		}
	}
	if containsString(declared, "claude-code") {
		tool := "claude-code"
		return &tool
	}
	if len(declared) > 0 {
		return &declared[0]
	}
	return nil
}
