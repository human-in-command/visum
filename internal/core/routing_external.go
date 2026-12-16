// External routing (ported from the external half of `assistant/noyau/routage.py`): what is asked of an
// outer project directory, how its JSON answers are read, and how they become candidates. Pure: texts
// and parsed values in, candidates out. The port that runs a command lives in the connector adapter and
// reaches this code through ExternalRouter; nothing here starts a process.

package core

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// The external routing limits and match kinds of the reference.
const (
	RoutingMaxQueries      = 3
	RoutingQueryMaxLength  = 200
	RoutingMatchHandles    = "handles"
	RoutingMatchReferred   = "referred"
	RoutingMatchOutOfScope = "out_of_scope"
)

// RoutingMatchKinds is the match strength order, strongest first (`CORRESPONDANCES`).
var RoutingMatchKinds = []string{RoutingMatchHandles, RoutingMatchReferred, RoutingMatchOutOfScope}

// RoutingPersonRef is the person of a routing request, with the topics known of them.
type RoutingPersonRef struct {
	ID     *int64
	Slug   string
	Topics []PersonTopic
}

// RoutingTopicRef is the topic of a routing request.
type RoutingTopicRef struct {
	ID    *int64
	Slug  string
	Label string
}

// RoutingMessageRef is the message of a routing request.
type RoutingMessageRef struct {
	ID          *int64
	Subject     *string
	ChannelType *string
}

// RoutingRequest is what is to be routed (`demande`): a person, a topic, a message, a free text.
type RoutingRequest struct {
	Person   *RoutingPersonRef
	Topic    *RoutingTopicRef
	Message  *RoutingMessageRef
	Text     *string
	FreeText *string
}

// ExternalRouter is the port of an outer project directory: who handles a request, and its project
// list when it has one. The connector adapter implements it without a shell; nil keeps the local base
// alone. An error answers as an external failure, never as a guess.
type ExternalRouter interface {
	WhoHandles(ctx context.Context, request RoutingRequest) (ExternalOutcome, error)
	Projects(ctx context.Context) ([]ExternalProject, bool, error)
}

// CommandRunner is the port of one no-shell command run for the external router adapter: an explicit
// argv, a bound, and the captured streams back. Tests inject a stand-in: no process is launched.
type CommandRunner interface {
	Run(ctx context.Context, argv []string) (code int, stdout string, stderr string, err error)
}

// ExternalMachine is one machine named by an outer directory for a repository.
type ExternalMachine struct {
	Machine string
	Online  *bool
}

// ExternalMatch is one parsed "who handles" result (`analyser_qui_gere`).
type ExternalMatch struct {
	Name       string
	ID         any
	Title      *string
	Mission    *string
	MatchKind  string
	Score      float64
	Machines   []ExternalMachine
	ReferredBy []string
}

// ExternalPresence is one machine presence of an outer project.
type ExternalPresence struct {
	Machine string
	Path    *string
	Online  *bool
}

// ExternalProjectAgent is one agent of an outer project.
type ExternalProjectAgent struct {
	Address string
	Name    *string
	Type    *string
	Machine *string
}

// ExternalProject is one parsed outer project (`analyser_projets`).
type ExternalProject struct {
	Name      string
	ID        any
	Title     *string
	Mission   *string
	Presences []ExternalPresence
	Agents    []ExternalProjectAgent
}

// ExternalOutcome is the answer of an external router: its candidates and out-of-scope repositories.
type ExternalOutcome struct {
	Candidates []RoutingCandidate
	OutOfScope []RoutingOutOfScope
	Queries    []string
	RouterName string
}

// RoutingOutOfScope is a repository an outer directory puts out of scope for the request.
type RoutingOutOfScope struct {
	Repo    string  `json:"repo"`
	Mission *string `json:"mission"`
}

var routingSpacePattern = regexp.MustCompile(`\s+`)

// RoutingShortText is one query text cut to its bound (`_court`).
func RoutingShortText(text string) string {
	cut := routingSpacePattern.ReplaceAllString(strings.TrimSpace(text), " ")
	runes := []rune(cut)
	if len(runes) > RoutingQueryMaxLength {
		runes = runes[:RoutingQueryMaxLength]
	}
	return strings.TrimSpace(string(runes))
}

// RoutingQueries is what is asked of an outer router, most precise first (`requetes`): the free text
// given, else the topic label, else the message subject, else the joined text, else the person's topics
// (at most three). Empty means nothing to ask.
func RoutingQueries(request RoutingRequest) []string {
	if request.FreeText != nil && strings.TrimSpace(*request.FreeText) != "" {
		return []string{RoutingShortText(*request.FreeText)}
	}
	if request.Topic != nil {
		label := request.Topic.Label
		if label == "" {
			label = request.Topic.Slug
		}
		return []string{RoutingShortText(label)}
	}
	if request.Message != nil && request.Message.Subject != nil && strings.TrimSpace(*request.Message.Subject) != "" {
		return []string{RoutingShortText(*request.Message.Subject)}
	}
	if request.Message != nil && request.Text != nil && strings.TrimSpace(*request.Text) != "" {
		return []string{RoutingShortText(*request.Text)}
	}
	out := []string{}
	if request.Person != nil {
		for _, topic := range request.Person.Topics {
			label := topic.Label
			if label == "" {
				label = topic.Slug
			}
			q := RoutingShortText(label)
			if q != "" && !containsString(out, q) {
				out = append(out, q)
			}
		}
	}
	if len(out) > RoutingMaxQueries {
		out = out[:RoutingMaxQueries]
	}
	return out
}

func routingJSONList(output string) ([]any, error) {
	trimmed := strings.TrimSpace(output)
	if trimmed == "" {
		return nil, fmt.Errorf("empty output")
	}
	var decoded any
	if err := json.Unmarshal([]byte(trimmed), &decoded); err != nil {
		return nil, err
	}
	return routingListOf(decoded)
}

func routingListOf(decoded any) ([]any, error) {
	switch value := decoded.(type) {
	case []any:
		return value, nil
	case map[string]any:
		for _, key := range []string{"results", "items", "projects"} {
			if list, ok := value[key].([]any); ok {
				return list, nil
			}
		}
		return nil, fmt.Errorf("expected a JSON list, or an object with results, items, projects")
	default:
		return nil, fmt.Errorf("expected a JSON list, or an object with results, items, projects")
	}
}

func routingTextOf(value any) *string {
	text, ok := value.(string)
	if !ok {
		return nil
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	return &text
}

func routingNameOf(obj map[string]any) string {
	if name := routingTextOf(obj["display_name"]); name != nil {
		return *name
	}
	if name := routingTextOf(obj["name"]); name != nil {
		return *name
	}
	return ""
}

func routingBoolOf(value any) *bool {
	b, ok := value.(bool)
	if !ok {
		return nil
	}
	return &b
}

// ParseWhoHandles reads one "who handles" JSON answer (`analyser_qui_gere`): a bare list, or an object
// with `results` / `items`. A result without a name is dropped.
func ParseWhoHandles(output string) ([]ExternalMatch, error) {
	items, err := routingJSONList(output)
	if err != nil {
		return nil, err
	}
	out := []ExternalMatch{}
	for _, item := range items {
		obj, ok := item.(map[string]any)
		if !ok {
			continue
		}
		name := routingNameOf(obj)
		if name == "" {
			continue
		}
		kind := RoutingMatchHandles
		if text := routingTextOf(obj["match_kind"]); text != nil {
			kind = *text
		} else if text := routingTextOf(obj["kind"]); text != nil {
			kind = *text
		}
		if !containsString(RoutingMatchKinds, kind) {
			kind = RoutingMatchHandles
		}
		machines := []ExternalMachine{}
		if list, ok := obj["machines"].([]any); ok {
			for _, entry := range list {
				switch machine := entry.(type) {
				case map[string]any:
					label := routingTextOf(machine["machine"])
					if label == nil {
						label = routingTextOf(machine["name"])
					}
					if label != nil {
						machines = append(machines, ExternalMachine{Machine: *label, Online: routingBoolOf(machine["online"])})
					}
				case string:
					if text := routingTextOf(machine); text != nil {
						machines = append(machines, ExternalMachine{Machine: *text})
					}
				}
			}
		}
		score := 0.0
		switch value := obj["score"].(type) {
		case float64:
			score = value
		case int64:
			score = float64(value)
		}
		referredBy := []string{}
		if list, ok := obj["referred_by"].([]any); ok {
			for _, entry := range list {
				if text := routingTextOf(entry); text != nil {
					referredBy = append(referredBy, *text)
				}
			}
		}
		id := obj["repository_id"]
		if id == nil {
			id = obj["id"]
		}
		mission := routingTextOf(obj["mission"])
		if mission == nil {
			mission = routingTextOf(obj["summary"])
		}
		out = append(out, ExternalMatch{
			Name: name, ID: id, Title: routingTextOf(obj["title"]), Mission: mission,
			MatchKind: kind, Score: score, Machines: machines, ReferredBy: referredBy,
		})
	}
	return out, nil
}

// ParseProjects reads one outer project list (`analyser_projets`): a bare list, or an object with
// `items` / `projects`. Archived presences are ignored; a project without a name is dropped.
func ParseProjects(output string) ([]ExternalProject, error) {
	items, err := routingJSONList(output)
	if err != nil {
		return nil, err
	}
	out := []ExternalProject{}
	for _, item := range items {
		obj, ok := item.(map[string]any)
		if !ok {
			continue
		}
		name := routingNameOf(obj)
		if name == "" {
			continue
		}
		sheet := map[string]any{}
		if nested, ok := obj["sheet"].(map[string]any); ok {
			sheet = nested
		}
		presences := []ExternalPresence{}
		if list, ok := obj["presences"].([]any); ok {
			for _, entry := range list {
				presence, ok := entry.(map[string]any)
				if !ok || presence["archived_at"] != nil {
					continue
				}
				machine := routingTextOf(presence["machine"])
				if machine == nil {
					continue
				}
				online := routingBoolOf(presence["machine_online"])
				if online == nil {
					online = routingBoolOf(presence["online"])
				}
				presences = append(presences, ExternalPresence{Machine: *machine, Path: routingTextOf(presence["path"]), Online: online})
			}
		}
		agents := []ExternalProjectAgent{}
		agentList, ok := obj["active_agents"].([]any)
		if !ok {
			agentList, _ = obj["agents"].([]any)
		}
		for _, entry := range agentList {
			agent, ok := entry.(map[string]any)
			if !ok {
				continue
			}
			handle := routingTextOf(agent["handle"])
			if handle == nil {
				continue
			}
			agents = append(agents, ExternalProjectAgent{
				Address: *handle, Name: routingTextOf(agent["name"]),
				Type: routingTextOf(agent["agent_type"]), Machine: routingTextOf(agent["machine"]),
			})
		}
		title := routingTextOf(obj["title"])
		if title == nil {
			title = routingTextOf(sheet["title"])
		}
		mission := routingTextOf(obj["mission"])
		if mission == nil {
			mission = routingTextOf(sheet["mission"])
		}
		out = append(out, ExternalProject{
			Name: name, ID: obj["id"], Title: title, Mission: mission, Presences: presences, Agents: agents,
		})
	}
	return out, nil
}

func externalProjectOf(match ExternalMatch, projects []ExternalProject) *ExternalProject {
	for i := range projects {
		if match.ID != nil && projects[i].ID != nil && fmt.Sprintf("%v", projects[i].ID) == fmt.Sprintf("%v", match.ID) {
			return &projects[i]
		}
	}
	for i := range projects {
		if RepoKey(projects[i].Name) == RepoKey(match.Name) {
			return &projects[i]
		}
	}
	return nil
}

// ExternalCandidates turns outer answers into candidates: a repository returned
// by several queries keeps its best result; `out_of_scope` goes aside. Ranking follows the match kind,
// then the outer score.
func ExternalCandidates(responses []RoutingQueryAnswer, projects []ExternalProject, routerName string) (ExternalOutcome, []RoutingOutOfScope) {
	type best struct {
		rank  int
		score float64
		query string
		match ExternalMatch
	}
	bestByKey := map[string]*best{}
	outByKey := map[string]RoutingOutOfScope{}
	outOrder := []string{}
	matchRank := func(kind string) int {
		for i, known := range RoutingMatchKinds {
			if kind == known {
				return i
			}
		}
		return 0
	}
	for _, response := range responses {
		for _, match := range response.Matches {
			key := RepoKey(match.Name)
			if match.MatchKind == RoutingMatchOutOfScope {
				if _, seen := outByKey[key]; !seen {
					outByKey[key] = RoutingOutOfScope{Repo: match.Name, Mission: match.Mission}
					outOrder = append(outOrder, key)
				}
				continue
			}
			rank := matchRank(match.MatchKind)
			current, seen := bestByKey[key]
			if !seen || rank < current.rank || (rank == current.rank && match.Score > current.score) {
				bestByKey[key] = &best{rank: rank, score: match.Score, query: response.Query, match: match}
			}
		}
	}
	keys := make([]string, 0, len(bestByKey))
	for key := range bestByKey {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		a, b := bestByKey[keys[i]], bestByKey[keys[j]]
		if a.rank != b.rank {
			return a.rank < b.rank
		}
		return a.match.Name < b.match.Name
	})
	candidates := []RoutingCandidate{}
	kept := map[string]bool{}
	for _, key := range keys {
		entry := bestByKey[key]
		match := entry.match
		kept[key] = true
		project := externalProjectOf(match, projects)
		var presences []ExternalPresence
		var projectAgents []ExternalProjectAgent
		if project != nil {
			presences = project.Presences
			projectAgents = project.Agents
		}
		onlineByMachine := map[string]*bool{}
		for _, m := range match.Machines {
			onlineByMachine[m.Machine] = m.Online
		}
		presenceMachines := map[string]bool{}
		for _, p := range presences {
			presenceMachines[p.Machine] = true
		}
		names := []string{}
		for _, p := range presences {
			names = append(names, p.Machine)
		}
		for _, m := range match.Machines {
			if !presenceMachines[m.Machine] {
				names = append(names, m.Machine)
			}
		}
		machines := []RoutingMachineOut{}
		var path *string
		source := RoutingSourceObserved
		for i, name := range names {
			var presencePath *string
			var online *bool
			for _, p := range presences {
				if p.Machine == name {
					presencePath = p.Path
					online = p.Online
					break
				}
			}
			if online == nil {
				online = onlineByMachine[name]
			}
			order := int64(i + 1)
			machines = append(machines, RoutingMachineOut{
				Machine: name, Order: &order, Path: presencePath, Online: online,
				DirectoryName: &match.Name, Source: &source,
			})
			if path == nil && presencePath != nil && *presencePath != "" {
				path = presencePath
			}
		}
		agents := []RoutingAgentOut{}
		for _, a := range projectAgents {
			agents = append(agents, RoutingAgentOut{Address: &a.Address, Note: a.Type, Source: &source})
		}
		reason := fmt.Sprintf("%s: %s for %q", routerName, match.MatchKind, entry.query)
		title := match.Title
		mission := match.Mission
		if project != nil {
			if title == nil {
				title = project.Title
			}
			if mission == nil {
				mission = project.Mission
			}
		}
		qualified := path != nil && *path != "" && len(agents) > 0
		var note *string
		if !qualified {
			gaps := []string{}
			if path == nil || *path == "" {
				gaps = append(gaps, "no path")
			}
			if len(agents) == 0 {
				gaps = append(gaps, "no agent")
			}
			n := RoutingQualifyNote(gaps)
			note = &n
		}
		principal, others := PrincipalAgent(agents)
		candidates = append(candidates, RoutingCandidate{
			Repo: match.Name, Title: title, Mission: mission, MatchKind: &match.MatchKind,
			Score: int(match.Score), Path: path, Reason: reason, Reasons: []string{reason},
			Machines: machines, Agent: principal, OtherAgents: others, Qualified: qualified, Note: note,
			ReferredBy: match.ReferredBy,
		})
	}
	outOfScope := []RoutingOutOfScope{}
	for _, key := range outOrder {
		if !kept[key] {
			outOfScope = append(outOfScope, outByKey[key])
		}
	}
	return ExternalOutcome{Candidates: candidates, OutOfScope: outOfScope, RouterName: routerName}, outOfScope
}

// RoutingQueryAnswer is one query and what an outer directory answered to it.
type RoutingQueryAnswer struct {
	Query   string
	Matches []ExternalMatch
}
