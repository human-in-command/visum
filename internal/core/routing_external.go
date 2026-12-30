package core

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
)

const (
	RoutingMaxQueries      = 3
	RoutingQueryMaxLength  = 200
	RoutingMatchHandles    = "handles"
	RoutingMatchReferred   = "referred"
	RoutingMatchOutOfScope = "out_of_scope"
)

var RoutingMatchKinds = []string{RoutingMatchHandles, RoutingMatchReferred, RoutingMatchOutOfScope}

type RoutingPersonRef struct {
	ID     *int64
	Slug   string
	Topics []PersonTopic
}

type RoutingTopicRef struct {
	ID    *int64
	Slug  string
	Label string
}

type RoutingMessageRef struct {
	ID          *int64
	Subject     *string
	ChannelType *string
}

type RoutingRequest struct {
	Person   *RoutingPersonRef
	Topic    *RoutingTopicRef
	Message  *RoutingMessageRef
	Text     *string
	FreeText *string
}

// nil keeps the local base alone.
// An error is an external failure, never a guess.
type ExternalRouter interface {
	WhoHandles(ctx context.Context, request RoutingRequest) (ExternalOutcome, error)
	Projects(ctx context.Context) ([]ExternalProject, bool, error)
}

type CommandRunner interface {
	Run(ctx context.Context, argv []string) (code int, stdout string, stderr string, err error)
}

type ExternalMachine struct {
	Machine string
	Online  *bool
}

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

type ExternalPresence struct {
	Machine string
	Path    *string
	Online  *bool
}

type ExternalProjectAgent struct {
	Address string
	Name    *string
	Type    *string
	Machine *string
}

type ExternalProject struct {
	Name      string
	ID        any
	Title     *string
	Mission   *string
	Presences []ExternalPresence
	Agents    []ExternalProjectAgent
}

type ExternalOutcome struct {
	Candidates []RoutingCandidate
	OutOfScope []RoutingOutOfScope
	Queries    []string
	RouterName string
}

type RoutingOutOfScope struct {
	Repo    string  `json:"repo"`
	Mission *string `json:"mission"`
}

var routingSpacePattern = regexp.MustCompile(`\s+`)

func RoutingShortText(text string) string {
	cut := routingSpacePattern.ReplaceAllString(strings.TrimSpace(text), " ")
	runes := []rune(cut)
	if len(runes) > RoutingQueryMaxLength {
		runes = runes[:RoutingQueryMaxLength]
	}
	return strings.TrimSpace(string(runes))
}

// Empty means nothing to ask.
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

type externalBest struct {
	rank  int
	score float64
	query string
	match ExternalMatch
}

func externalMatchRank(kind string) int {
	for i, known := range RoutingMatchKinds {
		if kind == known {
			return i
		}
	}
	return 0
}

func indexExternalResponses(responses []RoutingQueryAnswer) (map[string]*externalBest, map[string]RoutingOutOfScope, []string) {
	bestByKey := map[string]*externalBest{}
	outByKey := map[string]RoutingOutOfScope{}
	outOrder := []string{}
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
			rank := externalMatchRank(match.MatchKind)
			current, seen := bestByKey[key]
			if !seen || rank < current.rank || (rank == current.rank && match.Score > current.score) {
				bestByKey[key] = &externalBest{rank: rank, score: match.Score, query: response.Query, match: match}
			}
		}
	}
	return bestByKey, outByKey, outOrder
}

func sortedExternalKeys(bestByKey map[string]*externalBest) []string {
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
	return keys
}

func externalMachineNames(presences []ExternalPresence, matchMachines []ExternalMachine) []string {
	presenceMachines := map[string]bool{}
	names := []string{}
	for _, p := range presences {
		presenceMachines[p.Machine] = true
		names = append(names, p.Machine)
	}
	for _, m := range matchMachines {
		if !presenceMachines[m.Machine] {
			names = append(names, m.Machine)
		}
	}
	return names
}

func buildExternalMachines(match ExternalMatch, presences []ExternalPresence, source string) ([]RoutingMachineOut, *string) {
	onlineByMachine := map[string]*bool{}
	for _, m := range match.Machines {
		onlineByMachine[m.Machine] = m.Online
	}
	names := externalMachineNames(presences, match.Machines)
	machines := []RoutingMachineOut{}
	var path *string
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
	return machines, path
}

func buildExternalNote(path *string, agents []RoutingAgentOut) (bool, *string) {
	qualified := path != nil && *path != "" && len(agents) > 0
	if qualified {
		return true, nil
	}
	gaps := []string{}
	if path == nil || *path == "" {
		gaps = append(gaps, "no path")
	}
	if len(agents) == 0 {
		gaps = append(gaps, "no agent")
	}
	n := RoutingQualifyNote(gaps)
	return false, &n
}

func buildExternalCandidate(entry *externalBest, projects []ExternalProject, routerName string) RoutingCandidate {
	match := entry.match
	project := externalProjectOf(match, projects)
	var presences []ExternalPresence
	var projectAgents []ExternalProjectAgent
	if project != nil {
		presences = project.Presences
		projectAgents = project.Agents
	}
	source := RoutingSourceObserved
	machines, path := buildExternalMachines(match, presences, source)
	agents := []RoutingAgentOut{}
	for _, a := range projectAgents {
		agents = append(agents, RoutingAgentOut{Address: &a.Address, Note: a.Type, Source: &source})
	}
	title, mission := match.Title, match.Mission
	if project != nil {
		if title == nil {
			title = project.Title
		}
		if mission == nil {
			mission = project.Mission
		}
	}
	qualified, note := buildExternalNote(path, agents)
	principal, others := PrincipalAgent(agents)
	reason := fmt.Sprintf("%s: %s for %q", routerName, match.MatchKind, entry.query)
	return RoutingCandidate{
		Repo: match.Name, Title: title, Mission: mission, MatchKind: &match.MatchKind,
		Score: int(match.Score), Path: path, Reason: reason, Reasons: []string{reason},
		Machines: machines, Agent: principal, OtherAgents: others, Qualified: qualified, Note: note,
		ReferredBy: match.ReferredBy,
	}
}

func ExternalCandidates(responses []RoutingQueryAnswer, projects []ExternalProject, routerName string) (ExternalOutcome, []RoutingOutOfScope) {
	bestByKey, outByKey, outOrder := indexExternalResponses(responses)
	keys := sortedExternalKeys(bestByKey)
	candidates := []RoutingCandidate{}
	kept := map[string]bool{}
	for _, key := range keys {
		kept[key] = true
		candidates = append(candidates, buildExternalCandidate(bestByKey[key], projects, routerName))
	}
	outOfScope := []RoutingOutOfScope{}
	for _, key := range outOrder {
		if !kept[key] {
			outOfScope = append(outOfScope, outByKey[key])
		}
	}
	return ExternalOutcome{Candidates: candidates, OutOfScope: outOfScope, RouterName: routerName}, outOfScope
}

type RoutingQueryAnswer struct {
	Query   string
	Matches []ExternalMatch
}
