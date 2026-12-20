// The fill plan of `repo complete` (ported from `planifier` of `assistant/noyau/routage.py`): what
// the real world says about repositories — an outer directory seen by machine, git folders on this
// machine — turned into machine and agent lines to pose, without inventing anything. Pure: views and
// the translator in, a plan out.

package core

import "strings"

// GitFolder is one repository folder on this machine (`trouver_dossiers_git` answer).
type GitFolder struct {
	Name string
	Path string
}

// RepoSeed is a standing repository as the planner sees it: its name and stored path, if any.
type RepoSeed struct {
	Name string
	Path *string
}

// PlanMachine is one machine line of the plan, with the source note the directory or the git folder
// gave it; `Order` is set once every machine of the repository is known.
type PlanMachine struct {
	Name            string
	Path            *string
	DirectoryListed bool
	DirectoryName   *string
	Tool            *string
	Note            string
	Order           int
}

// PlanAgent is one agent line of the plan: the address, a role only when a single one was seen, the
// seen session types as its note.
type PlanAgent struct {
	Address string
	Role    *string
	Note    *string
}

// PlanEntry is one repository of the plan: to create or already standing, the path to store, the
// machine and agent lines to pose and where each came from.
type PlanEntry struct {
	Name      string
	New       bool
	DepotPath *string
	Machines  []PlanMachine
	Agents    []PlanAgent
	Sources   []string
}

// PlanIgnored is a repository name the plan refuses: neither declared in the directory nor a known
// git repository.
type PlanIgnored struct {
	Name   string
	Reason string
}

// PlanMissing is a repository the directory knows on a machine but that is missing there.
type PlanMissing struct {
	Machine string
	Name    string
}

// RepoFillPlan is the answer of the planner: one entry per repository, in the order they were first
// seen, with what was ignored and what is missing.
type RepoFillPlan struct {
	Entries []PlanEntry
	Ignored []PlanIgnored
	Missing []PlanMissing
}

// PlanRepoFill plans the fill from the real world (`planifier`), inventing nothing: a repository is
// created only when it is really there — declared in the directory, or a git folder on the main
// machine.
func PlanRepoFill(tr *Translator, dbRepos []RepoSeed, external []ProjectMachineView,
	folders []GitFolder, mainMachine string) RepoFillPlan {
	state := newPlanState(dbRepos)
	planDirectoryRepos(&state, tr, external, folders)
	planGitFolders(&state, tr, folders, mainMachine)
	return state.finish(external, mainMachine)
}

// planState carries the plan under construction: the entries by key, in the order they were first
// seen, and what the standing repositories and the git folders are.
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

// entry is the plan's entry for a repository name, created on first sight under the standing name
// when one matches (`entree`).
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

// planDirectoryRepos walks the outer directory: a missing repository is reported, an unlisted one
// ignored, the others become machine lines.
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

// planGitFolders walks the git folders of the main machine: one machine line each, the folder path
// as the repository's stored path.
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

// finish freezes the plan: machine orders, agent lines, the depot path of the main machine, and the
// entries in the order they were first seen.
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

// machineFromDirectory is one machine line as the outer directory states it (`note_seen_in_directory`).
func machineFromDirectory(name string, repoView ProjectRepoView, tr *Translator) PlanMachine {
	machine := PlanMachine{Name: name,
		Path: repoView.Path,
		Note: tr.T("msg.routage.note_seen_in_directory"), //nolint:misspell // internal message key
		Tool: nil,                                        // the projected view carries no tool list (`outil_principal` of none)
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

// applyDirectoryListing sets the directory side of a machine line: listed or not, and the directory
// name or the short repository name when the view gave none (`d.get("nom_annuaire") or d["nom"]`).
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

// planAgentsOf gathers the agent sessions seen on each machine under this repository's entry: the
// address once, a role only when a single one was seen, the session types in the order they came as
// its note.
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

// planSessionKnown tells whether the session belongs to this entry, and registers its address once.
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

// planSessionAdd records the session's type under its address, once per type, in the order they came.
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

// sessionBelongs tells whether a session's repository is this entry's repository (`cle_depot` equal,
// or one of the entry's machine lines named under the same repository).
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
