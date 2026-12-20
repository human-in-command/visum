package core

import "testing"

func planTranslator(t *testing.T) *Translator {
	t.Helper()
	tr, err := NewTranslator("en")
	if err != nil {
		t.Fatalf("translator: %v", err)
	}
	return tr
}

func TestPlanRepoFillFromGitFolder(t *testing.T) {
	tr := planTranslator(t)
	plan := PlanRepoFill(tr, []RepoSeed{{Name: "Standing/Other"}},
		nil, []GitFolder{{Name: "New-Repo", Path: "/home/me/new-repo"}}, "box-one")
	if len(plan.Entries) != 1 {
		t.Fatalf("one entry: %d", len(plan.Entries))
	}
	entry := plan.Entries[0]
	if entry.Name != "New-Repo" || !entry.New {
		t.Fatalf("a new repository from the git folder: %+v", entry)
	}
	if entry.DepotPath == nil || *entry.DepotPath != "/home/me/new-repo" {
		t.Fatalf("the depot path is the folder: %+v", entry.DepotPath)
	}
	if len(entry.Machines) != 1 || entry.Machines[0].Name != "box-one" || entry.Machines[0].Order != 1 {
		t.Fatalf("the main machine first: %+v", entry.Machines)
	}
	if entry.Machines[0].DirectoryListed || entry.Machines[0].DirectoryName != nil {
		t.Fatalf("a git folder is not a directory listing: %+v", entry.Machines[0])
	}
	if len(entry.Sources) != 1 || entry.Sources[0] != "git_folder" {
		t.Fatalf("the source is the git folder: %+v", entry.Sources)
	}
}

func TestPlanRepoFillKeepsStandingNameAndPath(t *testing.T) {
	tr := planTranslator(t)
	stored := "/srv/standing"
	plan := PlanRepoFill(tr, []RepoSeed{{Name: "Standing Repo", Path: &stored}}, nil,
		[]GitFolder{{Name: "standing-repo", Path: "/home/me/standing"}}, "box-one")
	if len(plan.Entries) != 1 {
		t.Fatalf("one entry: %d", len(plan.Entries))
	}
	entry := plan.Entries[0]
	if entry.Name != "Standing Repo" || entry.New {
		t.Fatalf("the standing name wins over the folder: %+v", entry)
	}
	if entry.DepotPath == nil || *entry.DepotPath != "/home/me/standing" {
		t.Fatalf("the folder path fills the depot path: %+v", entry.DepotPath)
	}
}

func TestPlanRepoFillFromDirectory(t *testing.T) {
	tr := planTranslator(t)
	path := "/srv/shared"
	machines := []ProjectMachineView{{
		Machine: "shared-box", Live: true,
		Repos: []ProjectRepoView{{Repo: "Team-Repo", DirectoryName: "Group/Team-Repo", Path: &path, DirectoryListed: true}},
		Sessions: []ProjectSessionView{
			{Address: "agent@shared", Repo: "Team-Repo", Type: planStrPtr("claude code")},
			{Address: "agent@shared", Repo: "group/team repo", Type: planStrPtr("aider")},
		},
	}}
	plan := PlanRepoFill(tr, nil, machines, nil, "")
	if len(plan.Entries) != 1 {
		t.Fatalf("one entry: %d", len(plan.Entries))
	}
	entry := plan.Entries[0]
	if !entry.New || entry.Name != "Team-Repo" {
		t.Fatalf("a new repository named by the directory: %+v", entry)
	}
	machine := entry.Machines[0]
	if !machine.DirectoryListed || machine.DirectoryName == nil || *machine.DirectoryName != "Group/Team-Repo" {
		t.Fatalf("the directory listing is kept: %+v", machine)
	}
	if machine.Path == nil || *machine.Path != path || machine.Order != 1 {
		t.Fatalf("the directory path is kept: %+v", machine)
	}
	if machine.Note != tr.T("msg.routage.note_seen_in_directory") { //nolint:misspell // internal message key
		t.Fatalf("the note says where the line comes from: %q", machine.Note)
	}
	if len(entry.Agents) != 1 || entry.Agents[0].Address != "agent@shared" {
		t.Fatalf("one agent by address: %+v", entry.Agents)
	}
	if entry.Agents[0].Role != nil || entry.Agents[0].Note == nil || *entry.Agents[0].Note != "claude code, aider" {
		t.Fatalf("no single role, the session types as note: %+v", entry.Agents[0])
	}
}

func TestPlanRepoFillMissingAndUnlisted(t *testing.T) {
	tr := planTranslator(t)
	machines := []ProjectMachineView{{
		Machine: "remote",
		Repos: []ProjectRepoView{
			{Repo: "Gone", Missing: true},
			{Repo: "Unlisted", DirectoryListed: false},
		},
	}}
	plan := PlanRepoFill(tr, nil, machines, nil, "")
	if len(plan.Entries) != 0 {
		t.Fatalf("nothing is invented: %d entries", len(plan.Entries))
	}
	if len(plan.Missing) != 1 || plan.Missing[0].Machine != "remote" || plan.Missing[0].Name != "Gone" {
		t.Fatalf("a missing repository is reported: %+v", plan.Missing)
	}
	if len(plan.Ignored) != 1 || plan.Ignored[0].Name != "Unlisted" ||
		plan.Ignored[0].Reason != tr.T("msg.routage.ignored_not_listed") { //nolint:misspell // internal message key
		t.Fatalf("an unlisted repository is ignored: %+v", plan.Ignored)
	}
}

func planStrPtr(s string) *string { return &s }
