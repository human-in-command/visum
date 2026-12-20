// The repository qualification write (ported from `depot_qualifier`, `_poser_poste`, `_poser_agent`
// and `_recalculer_statut` of `assistant/services_routage.py`): `repo qualify` sets a machine and/or
// an agent of a repository, versioned and protected once the owner stated it, then recomputes the
// routing status. The vocabulary lives in internal/core; this file holds the SQL.
//
//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"

	"github.com/human-in-command/visum/internal/core"
)

// DepotQualifyInput is one `repo qualify`: the repository reference, the optional machine and agent
// to set with their fields, and the stored source with the owner's approval when it demands it.
type DepotQualifyInput struct {
	DepotRef string
	// machine
	Poste     string
	Order     *int64
	Path      *string
	DirName   *string // nom_annuaire
	DirListed *int64  // coche_annuaire (0 or 1)
	Tool      *string
	Model     *string
	Note      *string
	// agent
	Address   string
	Role      *string
	Fil       *int64
	AgentNote *string
	// common
	Source   string
	ParoleID int64
	By       string
	Now      string
}

// DepotQualifyResult is the answer of `repo qualify`: the repository, the outcome of each posed
// line, the recomputed routing status and what still lacks.
type DepotQualifyResult struct {
	Depot         string
	Faits         []DepotFact
	StatutRoutage string
	Manque        []string
}

// DepotFact is the outcome of one posed machine or agent line.
type DepotFact struct {
	Quoi     string
	Resultat string
}

// DepotQualify is `depot_qualifier`: a machine and/or an agent are versioned, an owner-stated line
// is kept against any weaker source, and the routing status is recomputed, all in one transaction.
func (d *DB) DepotQualify(ctx context.Context, in DepotQualifyInput) (DepotQualifyResult, error) {
	var out DepotQualifyResult
	err := d.tx(ctx, func(c *sql.Conn) error {
		row, err := repoByRefOnConn(ctx, c, in.DepotRef)
		if err != nil {
			return err
		}
		depotID := mustInt(row, "id")
		out.Depot = rowString(row, "nom")
		if in.Poste != "" {
			res, err := d.depotPosteSetOnConn(ctx, c, depotID, in.Poste, in.Order, in.Path,
				in.DirName, in.DirListed, in.Tool, in.Model, in.Note, in.Source, in.ParoleID,
				in.Now, in.By)
			if err != nil {
				return err
			}
			out.Faits = append(out.Faits, DepotFact{Quoi: "poste " + in.Poste, Resultat: res})
		}
		if in.Address != "" {
			res, err := d.depotAgentSetOnConn(ctx, c, depotID, in.Address, in.Role, in.Fil,
				in.AgentNote, in.Source, in.ParoleID, in.Now, in.By)
			if err != nil {
				return err
			}
			out.Faits = append(out.Faits, DepotFact{Quoi: "agent " + in.Address, Resultat: res})
		}
		if len(out.Faits) == 0 {
			return nil
		}
		machines, err := routingMachinesOnConn(ctx, c, &depotID)
		if err != nil {
			return err
		}
		agents, err := routingAgentsOnConn(ctx, c, &depotID)
		if err != nil {
			return err
		}
		out.StatutRoutage = core.RoutingStatusOf(machines, agents)
		if _, err := d.updateOnConn(ctx, c, "depot", depotID, in.By, 0, // no parole: Python `_recalculer_statut` passes none
			Field{Name: "statut_routage", Value: out.StatutRoutage}); err != nil {
			return err
		}
		out.Manque = core.RoutingGaps(out.Depot, machines, agents)
		return nil
	})
	return out, err
}

// depotPosteSetOnConn is `_poser_poste`: one current machine version is closed and a new one opened,
// unless the current line is owner-stated and the new source is weaker.
func (d *DB) depotPosteSetOnConn(ctx context.Context, c *sql.Conn, depotID int64, poste string,
	order *int64, path, dirName *string, dirListed *int64, tool, model, note *string,
	source string, paroleID int64, now, by string) (string, error) {
	current, err := oneRow(ctx, c,
		"SELECT * FROM depot_poste WHERE depot_id=? AND poste=? AND valide_au IS NULL", depotID, poste)
	if err != nil {
		return "", err
	}
	if current != nil && !core.MayOverwrite(rowString(current, "source"), source) {
		return "conserve_dit_titulaire", nil
	}
	ordre := int64(1)
	coche := int64(0)
	var chemin, nomAnnuaire, outil, modele, nnote any
	if current != nil {
		if v, ok := mapInt(current, "ordre"); ok {
			ordre = v
		}
		if v, ok := mapInt(current, "coche_annuaire"); ok {
			coche = v
		}
		chemin = current["chemin"]
		nomAnnuaire = current["nom_annuaire"]
		outil = current["outil"]
		modele = current["modele"]
		nnote = current["note"]
	}
	if order != nil {
		ordre = *order
	}
	if path != nil {
		chemin = *path
	}
	if dirListed != nil {
		coche = *dirListed
	}
	if dirName != nil {
		nomAnnuaire = *dirName
	}
	if tool != nil {
		outil = *tool
	}
	if model != nil {
		modele = *model
	}
	if note != nil {
		nnote = *note
	}
	_, cree, err := d.versionOnConn(ctx, c, "depot_poste",
		[]Field{{Name: "depot_id", Value: depotID}, {Name: "poste", Value: poste}},
		[]Field{
			{Name: "ordre", Value: ordre},
			{Name: "chemin", Value: chemin},
			{Name: "coche_annuaire", Value: coche},
			{Name: "nom_annuaire", Value: nomAnnuaire},
			{Name: "outil", Value: outil},
			{Name: "modele", Value: modele},
			{Name: "note", Value: nnote},
			{Name: "source", Value: source},
			{Name: "parole_id", Value: nullInt64(paroleID)},
		}, now, by, paroleID)
	if err != nil {
		return "", err
	}
	if cree {
		return "ecrit", nil
	}
	return "inchange", nil
}

// depotAgentSetOnConn is `_poser_agent`: one current agent version is closed and a new one opened,
// unless the current line is owner-stated and the new source is weaker.
func (d *DB) depotAgentSetOnConn(ctx context.Context, c *sql.Conn, depotID int64, adresse string,
	role *string, fil *int64, note *string, source string, paroleID int64, now, by string) (string, error) {
	current, err := oneRow(ctx, c,
		"SELECT * FROM depot_agent WHERE depot_id=? AND adresse=? AND valide_au IS NULL", depotID, adresse)
	if err != nil {
		return "", err
	}
	if current != nil && !core.MayOverwrite(rowString(current, "source"), source) {
		return "conserve_dit_titulaire", nil
	}
	var roleV, filV, noteV any
	if current != nil {
		roleV = current["role"]
		filV = current["fil"]
		noteV = current["note"]
	}
	if role != nil {
		roleV = *role
	}
	if fil != nil {
		filV = *fil
	}
	if note != nil {
		noteV = *note
	}
	_, cree, err := d.versionOnConn(ctx, c, "depot_agent",
		[]Field{{Name: "depot_id", Value: depotID}, {Name: "adresse", Value: adresse}},
		[]Field{
			{Name: "role", Value: roleV},
			{Name: "fil", Value: filV},
			{Name: "note", Value: noteV},
			{Name: "source", Value: source},
			{Name: "parole_id", Value: nullInt64(paroleID)},
		}, now, by, paroleID)
	if err != nil {
		return "", err
	}
	if cree {
		return "ecrit", nil
	}
	return "inchange", nil
}
