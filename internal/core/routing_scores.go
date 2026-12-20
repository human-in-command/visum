// Routing scores (ported from `assistant/noyau/routage.py`, read side): who handles a topic, a person or
// a message — repository, machines, agent. Pure: stored rows in, ranked candidates out. A gap is never
// filled by a guess: an unqualified repository is returned with its gaps named. Nothing here returns a
// launch command; it returns data.

package core

import (
	"fmt"
	"sort"
	"strings"
)

// The routing scores and statuses of the reference.
const (
	RoutingExactTopicScore   = 100
	RoutingPersonTopicScore  = 20
	RoutingStatusQualified   = "qualifie"      //nolint:misspell // stored routing status, shared with Python
	RoutingStatusToQualify   = "a_qualifier"   //nolint:misspell // stored routing status, shared with Python
	RoutingSourceObserved    = "observe"       //nolint:misspell // stored source value, shared with Python
	RoutingSourceReference   = "referentiel"   //nolint:misspell // stored source value, shared with Python
	RoutingSourceOwnerStated = "dit_titulaire" //nolint:misspell // stored source value, shared with Python
	RoutingSourceAssumed     = "suppose"       //nolint:misspell // stored source value, shared with Python
)

// RoutingReliableSources are the sources that may qualify a repository (`SOURCES_FIABLES`): an assumed
// row never qualifies one.
var RoutingReliableSources = []string{ //nolint:misspell // stored source values, shared with Python
	RoutingSourceObserved, RoutingSourceReference, RoutingSourceOwnerStated}

// MayOverwrite reports whether a stored source may be replaced by a new one
// (`_poser_poste` / `_poser_agent`): an owner-stated line is kept against any weaker source.
func MayOverwrite(source, newSource string) bool {
	if source == RoutingSourceOwnerStated && newSource != RoutingSourceOwnerStated {
		return false
	}
	return true
}

// RepoKey is the comparison form of a repository name (`cle_depot`): "project_sample" and
// "Project-Sample" both read "project sample".
func RepoKey(name string) string {
	return NormalizeName(name)
}

// RepoShortName is the last segment of a directory name (`nom_court`).
func RepoShortName(name string) string {
	trimmed := strings.TrimRight(name, "/")
	if i := strings.LastIndexByte(trimmed, '/'); i >= 0 {
		return trimmed[i+1:]
	}
	return trimmed
}

// SameRepo reports whether two names designate the same repository, full name or last segment, case and
// separators aside (`meme_depot`).
func SameRepo(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	return RepoKey(a) == RepoKey(b) || RepoKey(RepoShortName(a)) == RepoKey(RepoShortName(b))
}

// IsPseudoRepo reports whether a name is a "no repository" grouping rather than a code repository
// (`est_pseudo`).
func IsPseudoRepo(name string) bool {
	return strings.HasPrefix(RepoKey(name), "sans repo") //nolint:misspell // the stored pseudo-repo prefix, shared with Python
}

// RoutingMachine is one stored machine of a repository (`depot_poste`).
type RoutingMachine struct {
	RepoID          int64
	Machine         string
	Order           *int64
	Path            *string
	DirectoryListed bool
	DirectoryName   *string
	Tool            *string
	Model           *string
	Source          string
}

// RoutingAgent is one stored agent of a repository (`depot_agent`).
type RoutingAgent struct {
	RepoID  int64
	Role    *string
	Address *string
	Thread  *int64
	Note    *string
	Source  string
}

// RoutingStatusOf is the qualification status computed from the standing machines and agents
// (`statut_calcule`): qualified only with a reliable machine path and a reliable agent address.
func RoutingStatusOf(machines []RoutingMachine, agents []RoutingAgent) string {
	machineOK := false
	for _, m := range machines {
		if m.Path != nil && *m.Path != "" && containsString(RoutingReliableSources, m.Source) {
			machineOK = true
		}
	}
	agentOK := false
	for _, a := range agents {
		if a.Address != nil && *a.Address != "" && containsString(RoutingReliableSources, a.Source) {
			agentOK = true
		}
	}
	if machineOK && agentOK {
		return RoutingStatusQualified
	}
	return RoutingStatusToQualify
}

// RoutingGaps is what a repository lacks to be routable (`lacunes`), in short English sentences. A
// pseudo-repository lacks nothing by construction.
func RoutingGaps(repoName string, machines []RoutingMachine, agents []RoutingAgent) []string {
	out := []string{}
	if IsPseudoRepo(repoName) {
		return out
	}
	if len(machines) == 0 {
		out = append(out, "no machine")
	} else {
		hasPath := false
		for _, m := range machines {
			if m.Path != nil && *m.Path != "" {
				hasPath = true
			}
		}
		if !hasPath {
			out = append(out, "no path")
		}
	}
	if len(agents) == 0 {
		out = append(out, "no agent")
	}
	return out
}

// RoutingQualifyNote is the "to qualify" mention carrying its gaps (`mention_a_qualifier`).
func RoutingQualifyNote(gaps []string) string {
	what := strings.Join(gaps, ", ")
	if what == "" {
		what = "repository not validated"
	}
	return "to qualify (" + what + ")"
}

// RoutingMachineOut is one machine as a candidate shows it (`postes_sortie`).
type RoutingMachineOut struct {
	Machine         string  `json:"machine"`
	Order           *int64  `json:"order,omitempty"`
	Path            *string `json:"path"`
	Online          *bool   `json:"online,omitempty"`
	DirectoryListed bool    `json:"directory_listed"`
	DirectoryName   *string `json:"directory_name"`
	Tool            *string `json:"tool"`
	Model           *string `json:"model"`
	Source          *string `json:"source"`
}

// RoutingAgentOut is one agent as a candidate shows it (`agent_sortie`).
type RoutingAgentOut struct {
	Role    *string `json:"role"`
	Address *string `json:"address"`
	Thread  *int64  `json:"thread"`
	Note    *string `json:"note"`
	Source  *string `json:"source"`
}

// RoutingCandidate is one repository that may handle the request, ranked.
type RoutingCandidate struct {
	RepoID      int64               `json:"repo_id,omitempty"`
	Repo        string              `json:"repo"`
	BaseRepo    *string             `json:"base_repo,omitempty"`
	Title       *string             `json:"title,omitempty"`
	Mission     *string             `json:"mission,omitempty"`
	MatchKind   *string             `json:"match_kind,omitempty"`
	Score       int                 `json:"score"`
	Path        *string             `json:"path"`
	Reason      string              `json:"reason"`
	Reasons     []string            `json:"reasons"`
	Machines    []RoutingMachineOut `json:"machines"`
	Agent       *RoutingAgentOut    `json:"agent"`
	OtherAgents []RoutingAgentOut   `json:"other_agents,omitempty"`
	Qualified   bool                `json:"qualified"`
	Note        *string             `json:"note"`
	ReferredBy  []string            `json:"referred_by,omitempty"`
}

// PersonTopic is one topic of a person (`personne_sujet` joined to `sujet`).
type PersonTopic struct {
	TopicID int64
	Slug    string
	Label   string
}

// TopicRepoLink is one standing topic-to-repository link with its topic and repository
// (`sujet_depot` joined).
type TopicRepoLink struct {
	TopicID       int64
	Slug          string
	Label         string
	RepoID        int64
	Repo          string
	Path          *string
	RoutingStatus string
	Rank          int64
	Reason        *string
	Source        string
}

func machineOutOf(m RoutingMachine) RoutingMachineOut {
	var source *string
	if m.Source != "" {
		source = &m.Source
	}
	return RoutingMachineOut{
		Machine: m.Machine, Order: m.Order, Path: m.Path, DirectoryListed: m.DirectoryListed,
		DirectoryName: m.DirectoryName, Tool: m.Tool, Model: m.Model, Source: source,
	}
}

func agentOutOf(a RoutingAgent) RoutingAgentOut {
	var source *string
	if a.Source != "" {
		source = &a.Source
	}
	return RoutingAgentOut{Role: a.Role, Address: a.Address, Thread: a.Thread, Note: a.Note, Source: source}
}

// PrincipalAgent is the first agent with the others beside it (`agent_principal`).
func PrincipalAgent(agents []RoutingAgentOut) (*RoutingAgentOut, []RoutingAgentOut) {
	if len(agents) == 0 {
		return nil, nil
	}
	first := agents[0]
	var others []RoutingAgentOut
	if len(agents) > 1 {
		others = append([]RoutingAgentOut{}, agents[1:]...)
	}
	return &first, others
}

type routingScored struct {
	link    TopicRepoLink
	reasons []routingReason
}

type routingReason struct {
	score  int
	reason string
}

// CrossCandidates ranks the repositories from the local joins (`croiser`): an exact topic scores 100
// (minus 10 per rank step), a topic of the person 20 (minus 2 per step); a repository scored for
// several reasons keeps the best as its reason and gains one point per extra reason.
func CrossCandidates(personTopics []PersonTopic, links []TopicRepoLink, machines []RoutingMachine, agents []RoutingAgent, exactTopicID *int64) []RoutingCandidate {
	personTopicIDs := map[int64]bool{}
	for _, t := range personTopics {
		personTopicIDs[t.TopicID] = true
	}
	byRepo := map[int64]*routingScored{}
	order := []int64{}
	note := func(link TopicRepoLink, score int, reason string) {
		entry, ok := byRepo[link.RepoID]
		if !ok {
			entry = &routingScored{link: link}
			byRepo[link.RepoID] = entry
			order = append(order, link.RepoID)
		}
		entry.reasons = append(entry.reasons, routingReason{score: score, reason: reason})
	}
	for _, link := range links {
		rank := link.Rank
		if rank < 1 {
			rank = 1
		}
		if exactTopicID != nil && link.TopicID == *exactTopicID {
			note(link, RoutingExactTopicScore-10*int(rank-1),
				fmt.Sprintf("exact topic %q (rank %d)", link.Slug, rank))
		}
		if personTopicIDs[link.TopicID] {
			note(link, RoutingPersonTopicScore-2*int(rank-1),
				fmt.Sprintf("topic of the person %q (rank %d)", link.Slug, rank))
		}
	}
	machinesByRepo := map[int64][]RoutingMachine{}
	sortedMachines := append([]RoutingMachine{}, machines...)
	sort.SliceStable(sortedMachines, func(i, j int) bool {
		oi, oj := int64(99), int64(99)
		if sortedMachines[i].Order != nil {
			oi = *sortedMachines[i].Order
		}
		if sortedMachines[j].Order != nil {
			oj = *sortedMachines[j].Order
		}
		if oi != oj {
			return oi < oj
		}
		return sortedMachines[i].Machine < sortedMachines[j].Machine
	})
	for _, m := range sortedMachines {
		machinesByRepo[m.RepoID] = append(machinesByRepo[m.RepoID], m)
	}
	agentsByRepo := map[int64][]RoutingAgent{}
	for _, a := range agents {
		agentsByRepo[a.RepoID] = append(agentsByRepo[a.RepoID], a)
	}
	out := []RoutingCandidate{}
	for _, repoID := range order {
		entry := byRepo[repoID]
		link := entry.link
		best := entry.reasons[0]
		for _, r := range entry.reasons[1:] {
			if r.score > best.score {
				best = r
			}
		}
		reasons := append([]routingReason{}, entry.reasons...)
		sort.SliceStable(reasons, func(i, j int) bool { return reasons[i].score > reasons[j].score })
		reasonTexts := make([]string, 0, len(reasons))
		for _, r := range reasons {
			reasonTexts = append(reasonTexts, r.reason)
		}
		repoMachines := machinesByRepo[repoID]
		repoAgents := agentsByRepo[repoID]
		gaps := RoutingGaps(link.Repo, repoMachines, repoAgents)
		qualified := link.RoutingStatus == RoutingStatusQualified && len(gaps) == 0
		path := link.Path
		if path == nil {
			for _, m := range repoMachines {
				if m.Path != nil && *m.Path != "" {
					path = m.Path
					break
				}
			}
		}
		machineOuts := make([]RoutingMachineOut, 0, len(repoMachines))
		for _, m := range repoMachines {
			machineOuts = append(machineOuts, machineOutOf(m))
		}
		agentOuts := make([]RoutingAgentOut, 0, len(repoAgents))
		for _, a := range repoAgents {
			agentOuts = append(agentOuts, agentOutOf(a))
		}
		principal, others := PrincipalAgent(agentOuts)
		var noteText *string
		if !qualified {
			n := RoutingQualifyNote(gaps)
			noteText = &n
		}
		out = append(out, RoutingCandidate{
			RepoID: repoID, Repo: link.Repo, Score: best.score + len(entry.reasons) - 1,
			Path: path, Reason: best.reason, Reasons: reasonTexts, Machines: machineOuts,
			Agent: principal, OtherAgents: others, Qualified: qualified, Note: noteText,
		})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Score != out[j].Score {
			return out[i].Score > out[j].Score
		}
		return out[i].Repo < out[j].Repo
	})
	return out
}
