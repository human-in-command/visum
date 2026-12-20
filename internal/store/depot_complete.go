// The repository fill write (ported from `depot_completer` of `assistant/services_routage.py`): the
// plan made of the real world is applied — repositories created, machine and agent lines versioned
// with `referentiel` and `observe` sources, the routing status recomputed per repository. The plan
// itself lives in internal/core; a machine absent from the real world is never deleted here.
//
//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"os"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

// RepoSeeds answers the standing repositories as the planner sees them (`nom`, `chemin`).
func (d *DB) RepoSeeds(ctx context.Context) ([]core.RepoSeed, error) {
	seeds := []core.RepoSeed{}
	err := d.readConn(ctx, func(c *sql.Conn) error {
		rows, err := rowMap(ctx, c, "SELECT nom, chemin FROM depot WHERE valide_au IS NULL")
		if err != nil {
			return err
		}
		for _, row := range rows {
			seeds = append(seeds, core.RepoSeed{Name: rowString(row, "nom"), Path: textPtr(row, "chemin")})
		}
		return nil
	})
	return seeds, err
}

// DepotCompleteInput is one `repo complete` run: the plan to apply, the home folder the stored paths
// shorten to `~`, and who writes when.
type DepotCompleteInput struct {
	Plan core.RepoFillPlan
	Home string
	By   string
	Now  string
}

// DepotCompleteDetail is what happened to one repository of the plan.
type DepotCompleteDetail struct {
	Depot         string
	New           bool
	RoutingStatus string
}

// DepotCompleteResult is the answer of the write: what was counted, repository by repository.
type DepotCompleteResult struct {
	Created   int
	Machines  int
	Agents    int
	Unchanged int
	Conserved int
	Detail    []DepotCompleteDetail
}

// DepotComplete applies the plan (`depot_completer` without `a_sec`): each repository of the plan is
// created or its path stored, its machine and agent lines versioned, its routing status recomputed.
// A machine or an agent absent from the real world is left exactly as it stands.
func (d *DB) DepotComplete(ctx context.Context, in DepotCompleteInput) (DepotCompleteResult, error) {
	var out DepotCompleteResult
	out.Detail = []DepotCompleteDetail{}
	err := d.tx(ctx, func(c *sql.Conn) error {
		for _, entry := range in.Plan.Entries {
			detail, counts, err := d.depotCompleteEntryOnConn(ctx, c, entry, in)
			if err != nil {
				return err
			}
			out.Created += counts.created
			out.Machines += counts.machines
			out.Agents += counts.agents
			out.Unchanged += counts.unchanged
			out.Conserved += counts.conserved
			out.Detail = append(out.Detail, detail)
		}
		return nil
	})
	return out, err
}

type completeCounts struct{ created, machines, agents, unchanged, conserved int }

// depotCompleteEntryOnConn applies one repository of the plan and answers its detail line.
func (d *DB) depotCompleteEntryOnConn(ctx context.Context, c *sql.Conn, entry core.PlanEntry,
	in DepotCompleteInput) (DepotCompleteDetail, completeCounts, error) {
	var counts completeCounts
	detail := DepotCompleteDetail{Depot: entry.Name, New: entry.New}
	row, err := oneRow(ctx, c, "SELECT * FROM depot WHERE nom=? AND valide_au IS NULL", entry.Name)
	if err != nil {
		return detail, counts, err
	}
	depotPath := tildeShorten(entry.DepotPath, in.Home)
	depotID := int64(0)
	if row == nil {
		depotID, err = d.insertOnConn(ctx, c, "depot", in.By, 0, true,
			Field{Name: "nom", Value: entry.Name}, Field{Name: "chemin", Value: ptrAny(depotPath)},
			Field{Name: "valide_du", Value: in.Now})
		if err != nil {
			return detail, counts, err
		}
		counts.created = 1
	} else {
		depotID = mustInt(row, "id")
		if depotPath != nil && row["chemin"] == nil {
			if _, err := d.updateOnConn(ctx, c, "depot", depotID, in.By, 0,
				Field{Name: "chemin", Value: *depotPath}); err != nil {
				return detail, counts, err
			}
		}
	}
	for _, machine := range entry.Machines {
		res, err := d.depotPosteSetOnConn(ctx, c, depotID, machine.Name, int64PtrOf(machine.Order),
			machine.Path, machine.DirectoryName, boolIntPtr64(machine.DirectoryListed), machine.Tool,
			nil, &machine.Note, core.RoutingSourceReference, 0, in.Now, in.By)
		if err != nil {
			return detail, counts, err
		}
		counts = tallyMachine(counts, res)
	}
	for _, agent := range entry.Agents {
		res, err := d.depotAgentSetOnConn(ctx, c, depotID, agent.Address, agent.Role, nil,
			agent.Note, core.RoutingSourceObserved, 0, in.Now, in.By)
		if err != nil {
			return detail, counts, err
		}
		counts = tallyAgent(counts, res)
	}
	detail.RoutingStatus, err = d.recomputeRoutingStatusOnConn(ctx, c, depotID, in.By)
	return detail, counts, err
}

func tallyMachine(counts completeCounts, res string) completeCounts {
	switch res {
	case "ecrit":
		counts.machines++
	case "conserve_dit_titulaire":
		counts.conserved++
	default:
		counts.unchanged++
	}
	return counts
}

func tallyAgent(counts completeCounts, res string) completeCounts {
	switch res {
	case "ecrit":
		counts.agents++
	case "conserve_dit_titulaire":
		counts.conserved++
	default:
		counts.unchanged++
	}
	return counts
}

// recomputeRoutingStatusOnConn is `_recalculer_statut`: the routing status of one repository from
// its standing machines and agents, stored back on the row.
func (d *DB) recomputeRoutingStatusOnConn(ctx context.Context, c *sql.Conn, depotID int64, by string) (string, error) {
	machines, err := routingMachinesOnConn(ctx, c, &depotID)
	if err != nil {
		return "", err
	}
	agents, err := routingAgentsOnConn(ctx, c, &depotID)
	if err != nil {
		return "", err
	}
	status := core.RoutingStatusOf(machines, agents)
	if _, err := d.updateOnConn(ctx, c, "depot", depotID, by, 0, // no parole: Python passes none
		Field{Name: "statut_routage", Value: status}); err != nil {
		return "", err
	}
	return status, nil
}

// tildeShorten replaces the home prefix of a stored path by `~`, as Python shortens `chemin_depot`.
func tildeShorten(path *string, home string) *string {
	if path == nil || home == "" {
		return path
	}
	if rest, ok := strings.CutPrefix(*path, home+string(os.PathSeparator)); ok {
		short := "~/" + rest
		return &short
	}
	return path
}

func ptrAny(v *string) any {
	if v == nil {
		return nil
	}
	return *v
}

func int64PtrOf(v int) *int64 {
	n := int64(v)
	return &n
}

func boolIntPtr64(v bool) *int64 {
	if v {
		n := int64(1)
		return &n
	}
	n := int64(0)
	return &n
}
