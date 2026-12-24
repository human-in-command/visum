//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"os"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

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

type DepotCompleteInput struct {
	Plan core.RepoFillPlan
	Home string
	By   string
	Now  string
}

type DepotCompleteDetail struct {
	Depot         string
	New           bool
	RoutingStatus string
}

type DepotCompleteResult struct {
	Created   int
	Machines  int
	Agents    int
	Unchanged int
	Conserved int
	Detail    []DepotCompleteDetail
}

// A machine or an agent absent from the real world is never deleted: it is left exactly as it stands.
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
