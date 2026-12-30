// Strictly read-only.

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

var ErrRepoNotFound = errors.New("repository not found")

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

type RepoListResult struct {
	Repos     []RepoLine `json:"repos"`
	Qualified int        `json:"qualified"`
	ToQualify int        `json:"to_qualify"`
}

type RepoShowLine struct {
	ID            int64   `json:"id"`
	Name          string  `json:"name"`
	Path          *string `json:"path"`
	Handled       *string `json:"handled"`
	Hints         *string `json:"hints"`
	RoutingStatus string  `json:"routing_status"`
}

type RepoTopicLine struct {
	Slug   string  `json:"slug"`
	Rank   int64   `json:"rank"`
	Reason *string `json:"reason"`
	Source string  `json:"source"`
}

type RepoShowResult struct {
	Repo     RepoShowLine             `json:"repo"`
	Machines []core.RoutingMachineOut `json:"machines"`
	Agents   []core.RoutingAgentOut   `json:"agents"`
	Topics   []RepoTopicLine          `json:"topics"`
	Missing  []string                 `json:"missing"`
}

type CoverageTopicLine struct {
	Slug  string `json:"slug"`
	Label string `json:"label"`
	Scope string `json:"scope"`
}

type RoutingCoverageTopics struct {
	Total       int                 `json:"total"`
	WithRepo    int                 `json:"with_repo"`
	WithoutRepo []CoverageTopicLine `json:"without_repo"`
}

type RoutingCoverageRepos struct {
	Total          int      `json:"total"`
	Qualified      int      `json:"qualified"`
	WithoutMachine []string `json:"without_machine"`
	WithoutAgent   []string `json:"without_agent"`
	WithoutTopic   []string `json:"without_topic"`
}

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

// Lets a caller refuse an unknown repository before any other check.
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
		if err := routingTopicCoverageOnConn(ctx, c, links, &result.Topics); err != nil {
			return err
		}
		return routingRepoCoverageOnConn(ctx, c, links, &result.Repos)
	})
	if err != nil {
		return RoutingCoverageResult{}, err
	}
	return result, nil
}

func routingTopicCoverageOnConn(ctx context.Context, c *sql.Conn, links []core.TopicRepoLink, out *RoutingCoverageTopics) error {
	linkedTopics := map[int64]bool{}
	linkedSlugs := map[string]bool{}
	for _, link := range links {
		linkedTopics[link.TopicID] = true
		linkedSlugs[link.Slug] = true
	}
	topicRows, err := rowMap(ctx, c, "SELECT slug, libelle, perimetre FROM sujet ORDER BY slug")
	if err != nil {
		return err
	}
	for _, row := range topicRows {
		if linkedSlugs[rowString(row, "slug")] {
			continue
		}
		out.WithoutRepo = append(out.WithoutRepo, CoverageTopicLine{
			Slug: rowString(row, "slug"), Label: rowString(row, "libelle"), Scope: rowString(row, "perimetre"),
		})
	}
	out.WithRepo = len(linkedTopics)
	out.Total = out.WithRepo + len(out.WithoutRepo)
	return nil
}

func routingRepoCoverageOnConn(ctx context.Context, c *sql.Conn, links []core.TopicRepoLink, out *RoutingCoverageRepos) error {
	linkedRepos := map[int64]bool{}
	for _, link := range links {
		linkedRepos[link.RepoID] = true
	}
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
		out.Total++
		if rowString(row, "statut_routage") == core.RoutingStatusQualified {
			out.Qualified++
		}
		if !withMachine[id] {
			out.WithoutMachine = append(out.WithoutMachine, name)
		}
		if !withAgent[id] {
			out.WithoutAgent = append(out.WithoutAgent, name)
		}
		if !linkedRepos[id] {
			out.WithoutTopic = append(out.WithoutTopic, name)
		}
	}
	return nil
}
