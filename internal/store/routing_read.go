// Repository and routing-coverage reads (ported from `depot_lister`, `depot_voir` and
// `routage_couverture` of `assistant/services_routage.py`): repositories, their machines and agents,
// their topics, and what is missing where. Strictly read-only.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

// ErrRepoNotFound refuses a repository reference that resolves to nobody (`repo_not_found`).
var ErrRepoNotFound = errors.New("repository not found")

// RepoLine is one repository as `repo list` shows it (`_resume_depot`).
type RepoLine struct {
	ID            int64    `json:"id"`
	Name          string   `json:"name"`
	RoutingStatus string   `json:"routing_status"`
	Path          *string  `json:"path"`
	Machines      []string `json:"machines"`
	Agents        []string `json:"agents"`
	Missing       []string `json:"missing"`
	Pseudo        bool     `json:"pseudo"`
}

// RepoListResult is the answer of `repo list`.
type RepoListResult struct {
	Repos     []RepoLine `json:"repos"`
	Qualified int        `json:"qualified"`
	ToQualify int        `json:"to_qualify"`
}

// RepoShowLine is the repository itself as `repo show` shows it.
type RepoShowLine struct {
	ID            int64   `json:"id"`
	Name          string  `json:"name"`
	Path          *string `json:"path"`
	Handled       *string `json:"handled"`
	Hints         *string `json:"hints"`
	RoutingStatus string  `json:"routing_status"`
}

// RepoTopicLine is one topic linked to a repository.
type RepoTopicLine struct {
	Slug   string  `json:"slug"`
	Rank   int64   `json:"rank"`
	Reason *string `json:"reason"`
	Source string  `json:"source"`
}

// RepoShowResult is the answer of `repo show`.
type RepoShowResult struct {
	Repo     RepoShowLine             `json:"repo"`
	Machines []core.RoutingMachineOut `json:"machines"`
	Agents   []core.RoutingAgentOut   `json:"agents"`
	Topics   []RepoTopicLine          `json:"topics"`
	Missing  []string                 `json:"missing"`
}

// CoverageTopicLine is one topic without a repository.
type CoverageTopicLine struct {
	Slug  string `json:"slug"`
	Label string `json:"label"`
	Scope string `json:"scope"`
}

// RoutingCoverageTopics is the coverage of the topics.
type RoutingCoverageTopics struct {
	Total       int                 `json:"total"`
	WithRepo    int                 `json:"with_repo"`
	WithoutRepo []CoverageTopicLine `json:"without_repo"`
}

// RoutingCoverageRepos is the coverage of the repositories.
type RoutingCoverageRepos struct {
	Total          int      `json:"total"`
	Qualified      int      `json:"qualified"`
	WithoutMachine []string `json:"without_machine"`
	WithoutAgent   []string `json:"without_agent"`
	WithoutTopic   []string `json:"without_topic"`
}

// RoutingCoverageResult is the answer of `routing coverage`.
type RoutingCoverageResult struct {
	Router   string                `json:"router"`
	Fallback *string               `json:"fallback"`
	Topics   RoutingCoverageTopics `json:"topics"`
	Repos    RoutingCoverageRepos  `json:"repos"`
}

func routingMachineOfRow(row map[string]any) core.RoutingMachine {
	source := rowString(row, "source")
	return core.RoutingMachine{
		RepoID: mustInt(row, "depot_id"), Machine: rowString(row, "poste"), Order: intPtr(row, "ordre"),
		Path: textPtr(row, "chemin"), DirectoryListed: mustInt(row, "coche_annuaire") != 0,
		DirectoryName: textPtr(row, "nom_annuaire"), Tool: textPtr(row, "outil"),
		Model: textPtr(row, "modele"), Source: source,
	}
}

func routingAgentOfRow(row map[string]any) core.RoutingAgent {
	return core.RoutingAgent{
		RepoID: mustInt(row, "depot_id"), Role: textPtr(row, "role"), Address: textPtr(row, "adresse"),
		Thread: intPtr(row, "fil"), Note: textPtr(row, "note"), Source: rowString(row, "source"),
	}
}

func routingMachineOutOf(m core.RoutingMachine) core.RoutingMachineOut {
	var source *string
	if m.Source != "" {
		source = &m.Source
	}
	return core.RoutingMachineOut{
		Machine: m.Machine, Order: m.Order, Path: m.Path, DirectoryListed: m.DirectoryListed,
		DirectoryName: m.DirectoryName, Tool: m.Tool, Model: m.Model, Source: source,
	}
}

func routingAgentOutOf(a core.RoutingAgent) core.RoutingAgentOut {
	var source *string
	if a.Source != "" {
		source = &a.Source
	}
	return core.RoutingAgentOut{Role: a.Role, Address: a.Address, Thread: a.Thread, Note: a.Note, Source: source}
}

// routingMachinesOnConn is every standing machine, optionally for one repository (`postes_en_cours`).
func routingMachinesOnConn(ctx context.Context, c *sql.Conn, repoID *int64) ([]core.RoutingMachine, error) {
	query := "SELECT * FROM depot_poste WHERE valide_au IS NULL"
	args := []any{}
	if repoID != nil {
		query += " AND depot_id=?"
		args = append(args, *repoID)
	}
	query += " ORDER BY depot_id, ordre, poste"
	rows, err := rowMap(ctx, c, query, args...)
	if err != nil {
		return nil, err
	}
	out := make([]core.RoutingMachine, 0, len(rows))
	for _, row := range rows {
		out = append(out, routingMachineOfRow(row))
	}
	return out, nil
}

// routingAgentsOnConn is every standing agent, optionally for one repository (`agents_en_cours`).
func routingAgentsOnConn(ctx context.Context, c *sql.Conn, repoID *int64) ([]core.RoutingAgent, error) {
	query := "SELECT * FROM depot_agent WHERE valide_au IS NULL"
	args := []any{}
	if repoID != nil {
		query += " AND depot_id=?"
		args = append(args, *repoID)
	}
	query += " ORDER BY depot_id, adresse"
	rows, err := rowMap(ctx, c, query, args...)
	if err != nil {
		return nil, err
	}
	out := make([]core.RoutingAgent, 0, len(rows))
	for _, row := range rows {
		out = append(out, routingAgentOfRow(row))
	}
	return out, nil
}

// topicRepoLinksOnConn is every standing topic-to-repository link with its names (`sujets_depots`).
func topicRepoLinksOnConn(ctx context.Context, c *sql.Conn) ([]core.TopicRepoLink, error) {
	rows, err := rowMap(ctx, c,
		"SELECT sd.sujet_id, s.slug, s.libelle, sd.depot_id, d.nom AS depot, d.chemin, "+
			"d.statut_routage, sd.rang, sd.raison, sd.source "+
			"FROM sujet_depot sd JOIN sujet s ON s.id=sd.sujet_id JOIN depot d ON d.id=sd.depot_id "+
			"WHERE sd.valide_au IS NULL AND d.valide_au IS NULL ORDER BY s.slug, sd.rang")
	if err != nil {
		return nil, err
	}
	out := make([]core.TopicRepoLink, 0, len(rows))
	for _, row := range rows {
		out = append(out, core.TopicRepoLink{
			TopicID: mustInt(row, "sujet_id"), Slug: rowString(row, "slug"), Label: rowString(row, "libelle"),
			RepoID: mustInt(row, "depot_id"), Repo: rowString(row, "depot"), Path: textPtr(row, "chemin"),
			RoutingStatus: rowString(row, "statut_routage"), Rank: mustInt(row, "rang"),
			Reason: textPtr(row, "raison"), Source: rowString(row, "source"),
		})
	}
	return out, nil
}

// repoByRefOnConn resolves a repository by id, exact name, or folded name (`_depot_par_nom`).
func repoByRefOnConn(ctx context.Context, c *sql.Conn, ref string) (map[string]any, error) {
	ref = strings.TrimSpace(ref)
	var row map[string]any
	var err error
	if isDigits(ref) {
		id, _ := strconv.ParseInt(ref, 10, 64)
		row, err = oneRow(ctx, c, "SELECT * FROM depot WHERE valide_au IS NULL AND id=?", id)
	} else {
		row, err = oneRow(ctx, c, "SELECT * FROM depot WHERE valide_au IS NULL AND nom=?", ref)
	}
	if err != nil {
		return nil, err
	}
	if row != nil {
		return row, nil
	}
	rows, err := rowMap(ctx, c, "SELECT * FROM depot WHERE valide_au IS NULL")
	if err != nil {
		return nil, err
	}
	for _, candidate := range rows {
		if core.RepoKey(rowString(candidate, "nom")) == core.RepoKey(ref) {
			return candidate, nil
		}
	}
	return nil, fmt.Errorf("%w: %s (see `visum repo list`)", ErrRepoNotFound, ref)
}

func repoLineOf(row map[string]any, machines []core.RoutingMachine, agents []core.RoutingAgent) RepoLine {
	machineLabels := make([]string, 0, len(machines))
	for _, m := range machines {
		order := int64(0)
		if m.Order != nil {
			order = *m.Order
		}
		machineLabels = append(machineLabels, fmt.Sprintf("%d:%s", order, m.Machine))
	}
	addresses := make([]string, 0, len(agents))
	for _, a := range agents {
		if a.Address != nil {
			addresses = append(addresses, *a.Address)
		}
	}
	name := rowString(row, "nom")
	return RepoLine{
		ID: mustInt(row, "id"), Name: name, RoutingStatus: rowString(row, "statut_routage"),
		Path: textPtr(row, "chemin"), Machines: machineLabels, Agents: addresses,
		Missing: core.RoutingGaps(name, machines, agents), Pseudo: core.IsPseudoRepo(name),
	}
}

// RepoResolveRef answers the standing repository a reference names (`_depot_par_nom`), so a caller
// can honor the Python error precedence (an unknown repository is refused before any other check).
func (d *DB) RepoResolveRef(ctx context.Context, ref string) (string, error) {
	var name string
	err := d.readConn(ctx, func(c *sql.Conn) error {
		row, err := repoByRefOnConn(ctx, c, ref)
		if err != nil {
			return err
		}
		name = rowString(row, "nom")
		return nil
	})
	return name, err
}

// RepoList is `repo list` (`depot_lister`), optionally filtered by routing status.
func (d *DB) RepoList(ctx context.Context, statusFilter string) (RepoListResult, error) {
	result := RepoListResult{Repos: []RepoLine{}}
	err := d.readConn(ctx, func(c *sql.Conn) error {
		machines, err := routingMachinesOnConn(ctx, c, nil)
		if err != nil {
			return err
		}
		agents, err := routingAgentsOnConn(ctx, c, nil)
		if err != nil {
			return err
		}
		rows, err := rowMap(ctx, c, "SELECT * FROM depot WHERE valide_au IS NULL ORDER BY nom")
		if err != nil {
			return err
		}
		for _, row := range rows {
			id := mustInt(row, "id")
			line := repoLineOf(row, routingMachinesOfID(machines, id), routingAgentsOfID(agents, id))
			if statusFilter != "" && line.RoutingStatus != statusFilter {
				continue
			}
			result.Repos = append(result.Repos, line)
		}
		for _, line := range result.Repos {
			if line.RoutingStatus == core.RoutingStatusQualified {
				result.Qualified++
			} else {
				result.ToQualify++
			}
		}
		return nil
	})
	if err != nil {
		return RepoListResult{}, err
	}
	return result, nil
}

func routingMachinesOfID(machines []core.RoutingMachine, repoID int64) []core.RoutingMachine {
	out := []core.RoutingMachine{}
	for _, m := range machines {
		if m.RepoID == repoID {
			out = append(out, m)
		}
	}
	return out
}

func routingAgentsOfID(agents []core.RoutingAgent, repoID int64) []core.RoutingAgent {
	out := []core.RoutingAgent{}
	for _, a := range agents {
		if a.RepoID == repoID {
			out = append(out, a)
		}
	}
	return out
}

// RepoShow is `repo show` (`depot_voir`).
func (d *DB) RepoShow(ctx context.Context, ref string) (RepoShowResult, error) {
	result := RepoShowResult{
		Machines: []core.RoutingMachineOut{}, Agents: []core.RoutingAgentOut{}, Topics: []RepoTopicLine{},
	}
	err := d.readConn(ctx, func(c *sql.Conn) error {
		row, err := repoByRefOnConn(ctx, c, ref)
		if err != nil {
			return err
		}
		id := mustInt(row, "id")
		machines, err := routingMachinesOnConn(ctx, c, &id)
		if err != nil {
			return err
		}
		agents, err := routingAgentsOnConn(ctx, c, &id)
		if err != nil {
			return err
		}
		for _, m := range machines {
			result.Machines = append(result.Machines, routingMachineOutOf(m))
		}
		for _, a := range agents {
			result.Agents = append(result.Agents, routingAgentOutOf(a))
		}
		topicRows, err := rowMap(ctx, c,
			"SELECT s.slug, sd.rang, sd.raison, sd.source FROM sujet_depot sd JOIN sujet s ON s.id=sd.sujet_id "+
				"WHERE sd.depot_id=? AND sd.valide_au IS NULL ORDER BY s.slug", id)
		if err != nil {
			return err
		}
		for _, topic := range topicRows {
			result.Topics = append(result.Topics, RepoTopicLine{
				Slug: rowString(topic, "slug"), Rank: mustInt(topic, "rang"),
				Reason: textPtr(topic, "raison"), Source: rowString(topic, "source"),
			})
		}
		result.Repo = RepoShowLine{
			ID: id, Name: rowString(row, "nom"), Path: textPtr(row, "chemin"),
			Handled: textPtr(row, "traite"), Hints: textPtr(row, "indices"),
			RoutingStatus: rowString(row, "statut_routage"),
		}
		result.Missing = core.RoutingGaps(result.Repo.Name, machines, agents)
		return nil
	})
	if err != nil {
		return RepoShowResult{}, err
	}
	return result, nil
}

// RoutingCoverage is `routing coverage` (`routage_couverture`): the active router names are given by
// the caller; the counts are read locally.
func (d *DB) RoutingCoverage(ctx context.Context, routerName string, fallback *string) (RoutingCoverageResult, error) {
	result := RoutingCoverageResult{
		Router: routerName, Fallback: fallback,
		Topics: RoutingCoverageTopics{WithoutRepo: []CoverageTopicLine{}},
		Repos: RoutingCoverageRepos{
			WithoutMachine: []string{}, WithoutAgent: []string{}, WithoutTopic: []string{},
		},
	}
	err := d.readConn(ctx, func(c *sql.Conn) error {
		links, err := topicRepoLinksOnConn(ctx, c)
		if err != nil {
			return err
		}
		linkedTopics := map[int64]bool{}
		linkedSlugs := map[string]bool{}
		linkedRepos := map[int64]bool{}
		for _, link := range links {
			linkedTopics[link.TopicID] = true
			linkedSlugs[link.Slug] = true
			linkedRepos[link.RepoID] = true
		}
		topicRows, err := rowMap(ctx, c, "SELECT slug, libelle, perimetre FROM sujet ORDER BY slug")
		if err != nil {
			return err
		}
		for _, row := range topicRows {
			if linkedSlugs[rowString(row, "slug")] {
				continue
			}
			result.Topics.WithoutRepo = append(result.Topics.WithoutRepo, CoverageTopicLine{
				Slug: rowString(row, "slug"), Label: rowString(row, "libelle"), Scope: rowString(row, "perimetre"),
			})
		}
		result.Topics.WithRepo = len(linkedTopics)
		result.Topics.Total = result.Topics.WithRepo + len(result.Topics.WithoutRepo)
		machines, err := routingMachinesOnConn(ctx, c, nil)
		if err != nil {
			return err
		}
		agents, err := routingAgentsOnConn(ctx, c, nil)
		if err != nil {
			return err
		}
		withMachine := map[int64]bool{}
		for _, m := range machines {
			withMachine[m.RepoID] = true
		}
		withAgent := map[int64]bool{}
		for _, a := range agents {
			withAgent[a.RepoID] = true
		}
		repoRows, err := rowMap(ctx, c, "SELECT * FROM depot WHERE valide_au IS NULL ORDER BY nom")
		if err != nil {
			return err
		}
		for _, row := range repoRows {
			name := rowString(row, "nom")
			if core.IsPseudoRepo(name) {
				continue
			}
			id := mustInt(row, "id")
			result.Repos.Total++
			if rowString(row, "statut_routage") == core.RoutingStatusQualified {
				result.Repos.Qualified++
			}
			if !withMachine[id] {
				result.Repos.WithoutMachine = append(result.Repos.WithoutMachine, name)
			}
			if !withAgent[id] {
				result.Repos.WithoutAgent = append(result.Repos.WithoutAgent, name)
			}
			if !linkedRepos[id] {
				result.Repos.WithoutTopic = append(result.Repos.WithoutTopic, name)
			}
		}
		return nil
	})
	if err != nil {
		return RoutingCoverageResult{}, err
	}
	return result, nil
}
