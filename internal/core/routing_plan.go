package core

import "strings"

type GitFolder struct {
	Name string
	Path string
}

type RepoSeed struct {
	Name string
	Path *string
}

type PlanMachine struct {
	Name            string
	Path            *string
	DirectoryListed bool
	DirectoryName   *string
	Tool            *string
	Note            string
	Order           int
}

type PlanAgent struct {
	Address string
	Role    *string
	Note    *string
}

type PlanEntry struct {
	Name      string
	New       bool
	DepotPath *string
	Machines  []PlanMachine
	Agents    []PlanAgent
	Sources   []string
}

type PlanIgnored struct {
	Name   string
	Reason string
}

type PlanMissing struct {
	Machine string
	Name    string
}

type RepoFillPlan struct {
	Entries []PlanEntry
	Ignored []PlanIgnored
	Missing []PlanMissing
}

func PlanRepoFill(tr *Translator, dbRepos []RepoSeed, external []ProjectMachineView,
	folders []GitFolder, mainMachine string) RepoFillPlan {
	state := newPlanState(dbRepos)
	planDirectoryRepos(&state, tr, external, folders)
	planGitFolders(&state, tr, folders, mainMachine)
	return state.finish(external, mainMachine)
}

type planState struct {
	plan       RepoFillPlan
	byKey      map[string]*PlanEntry
	order      []*PlanEntry
	dbRepos    []RepoSeed
	existing   map[string]bool
	folderKeys map[string]bool
	live       map[string]bool
}

func newPlanState(dbRepos []RepoSeed) planState {
	state := planState{
		plan:       RepoFillPlan{Entries: []PlanEntry{}, Ignored: []PlanIgnored{}, Missing: []PlanMissing{}},
		byKey:      map[string]*PlanEntry{},
		existing:   map[string]bool{},
		folderKeys: map[string]bool{},
		live:       map[string]bool{},
		dbRepos:    dbRepos,
	}
	for _, seed := range dbRepos {
		state.existing[RepoKey(seed.Name)] = true
	}
	return state
}

func (s *planState) entry(name string) *PlanEntry {
	key := RepoKey(name)
	if e := s.byKey[key]; e != nil {
		return e
	}
	e := &PlanEntry{Name: name, New: true}
	for _, seed := range s.dbRepos {
		if RepoKey(seed.Name) == key {
			e.Name = seed.Name
			e.New = false
			break
		}
	}
	s.byKey[key] = e
	s.order = append(s.order, e)
	return e
}

func planDirectoryRepos(s *planState, tr *Translator, external []ProjectMachineView, folders []GitFolder) {
	for _, view := range external {
		if view.Live {
			s.live[view.Machine] = true
		}
	}
	for _, folder := range folders {
		s.folderKeys[RepoKey(folder.Name)] = true
	}
	for _, view := range external {
		for _, repoView := range view.Repos {
			if repoView.Repo == "" {
				continue
			}
			if repoView.Missing {
				s.plan.Missing = append(s.plan.Missing, PlanMissing{Machine: view.Machine, Name: repoView.Repo})
				continue
			}
			if !repoView.DirectoryListed && !s.existing[RepoKey(repoView.Repo)] && !s.folderKeys[RepoKey(repoView.Repo)] {
				s.plan.Ignored = append(s.plan.Ignored, PlanIgnored{
					Name:   repoView.Repo,
					Reason: tr.T("msg.routage.ignored_not_listed"), //nolint:misspell // internal message key
				})
				continue
			}
			e := s.entry(repoView.Repo)
			if machine := machineOf(e, view.Machine); machine != nil {
				fillMachineFromDirectory(machine, repoView, tr)
			} else {
				e.Machines = append(e.Machines, machineFromDirectory(view.Machine, repoView, tr))
			}
			e.Sources = append(e.Sources, "directory")
		}
	}
}

func planGitFolders(s *planState, tr *Translator, folders []GitFolder, mainMachine string) {
	if mainMachine == "" {
		return
	}
	for _, folder := range folders {
		e := s.entry(folder.Name)
		if machineOf(e, mainMachine) == nil {
			path := folder.Path
			e.Machines = append(e.Machines, PlanMachine{Name: mainMachine, Path: &path,
				Note: tr.T("msg.routage.note_git_folder")}) //nolint:misspell // internal message key
		}
		e.Sources = append(e.Sources, "git_folder")
		if e.DepotPath == nil {
			path := folder.Path
			e.DepotPath = &path
		}
	}
}

func (s planState) finish(external []ProjectMachineView, mainMachine string) RepoFillPlan {
	for _, e := range s.order {
		s.finalizePath(e, mainMachine)
		s.finalizeOrders(e, mainMachine)
		planAgentsOf(e, external)
		s.plan.Entries = append(s.plan.Entries, *e)
	}
	return s.plan
}

func (s planState) finalizePath(e *PlanEntry, mainMachine string) {
	if mainMachine == "" {
		return
	}
	if local := machineOf(e, mainMachine); local != nil && e.DepotPath == nil {
		e.DepotPath = local.Path
	}
}

func (s planState) finalizeOrders(e *PlanEntry, mainMachine string) {
	names := make([]string, 0, len(e.Machines))
	for _, machine := range e.Machines {
		names = append(names, machine.Name)
	}
	for _, placed := range OrderMachines(names, s.live, mainMachine) {
		machineOf(e, placed.Machine).Order = placed.Order
	}
}

func machineOf(e *PlanEntry, name string) *PlanMachine {
	for i := range e.Machines {
		if e.Machines[i].Name == name {
			return &e.Machines[i]
		}
	}
	return nil
}

func machineFromDirectory(name string, repoView ProjectRepoView, tr *Translator) PlanMachine {
	machine := PlanMachine{Name: name,
		Path: repoView.Path,
		Note: tr.T("msg.routage.note_seen_in_directory"), //nolint:misspell // internal message key
		Tool: nil,
	}
	applyDirectoryListing(&machine, repoView)
	return machine
}

func fillMachineFromDirectory(machine *PlanMachine, repoView ProjectRepoView, tr *Translator) {
	machine.Path = repoView.Path
	machine.Tool = nil
	machine.Note = tr.T("msg.routage.note_seen_in_directory") //nolint:misspell // internal message key
	applyDirectoryListing(machine, repoView)
}

func applyDirectoryListing(machine *PlanMachine, repoView ProjectRepoView) {
	machine.DirectoryListed = repoView.DirectoryListed
	if repoView.DirectoryName != "" {
		name := repoView.DirectoryName
		machine.DirectoryName = &name
		return
	}
	name := repoView.Repo
	machine.DirectoryName = &name
}

func planAgentsOf(e *PlanEntry, external []ProjectMachineView) {
	types := map[string][]string{}
	for _, view := range external {
		for _, session := range view.Sessions {
			if !planSessionKnown(e, session) {
				continue
			}
			planSessionAdd(types, session)
		}
	}
	for i := range e.Agents {
		if parts := types[e.Agents[i].Address]; len(parts) > 0 {
			note := strings.Join(parts, ", ")
			e.Agents[i].Note = &note
		}
	}
}

func planSessionKnown(e *PlanEntry, session ProjectSessionView) bool {
	if session.Repo == "" || session.Address == "" || !sessionBelongs(session.Repo, e) {
		return false
	}
	for i := range e.Agents {
		if e.Agents[i].Address == session.Address {
			return true
		}
	}
	e.Agents = append(e.Agents, PlanAgent{Address: session.Address, Role: nil})
	return true
}

func planSessionAdd(types map[string][]string, session ProjectSessionView) {
	if session.Type == nil || *session.Type == "" {
		return
	}
	for _, seen := range types[session.Address] {
		if seen == *session.Type {
			return
		}
	}
	types[session.Address] = append(types[session.Address], *session.Type)
}

func sessionBelongs(repo string, e *PlanEntry) bool {
	if RepoKey(repo) == RepoKey(e.Name) {
		return true
	}
	for _, machine := range e.Machines {
		if machine.DirectoryName != nil && SameRepo(*machine.DirectoryName, repo) {
			return true
		}
	}
	return false
}
