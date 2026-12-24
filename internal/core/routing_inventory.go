package core

import "sort"

type ProjectMachineView struct {
	Machine  string
	Live     bool
	Repos    []ProjectRepoView
	Sessions []ProjectSessionView
}

type ProjectRepoView struct {
	Repo            string
	DirectoryName   string
	Path            *string
	DirectoryListed bool
	Missing         bool
}

type ProjectSessionView struct {
	Address string
	Repo    string
	Type    *string
}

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

type MachineOrder struct {
	Machine string
	Order   int
}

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

// nil when the repository declares no tool.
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
