// Deterministic memory prompts at the end of `wakeup close` (ported from
// `assistant/services_memory_prompts.py`): reads people qualification, recent durable facts/notes,
// unlinked topics and waiting messages without dated follow-ups. Strictly read-only.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"

	"github.com/human-in-command/visum/internal/core"
)

var (
	memoryPromptWaitStatuses = []string{"a_repondre", "envoye"} //nolint:misspell // stored statuses, shared with Python
	memoryPromptOpenCases    = []string{"ouvert", "attente_titulaire", "attente_tiers"}
)

// MemoryPromptsForWakeup computes the trailing `memory_prompts` block of `wakeup close`
// (`pour_reveil`). Returns (empty, false, nil) when nothing is prompted (dry run, `nothing`
// follow-up, `ignored` message status, or no promptable items).
func (d *DB) MemoryPromptsForWakeup(ctx context.Context, wakeupID int64, followUp, msgStatus string,
	dryRun bool, tr *core.Translator) (core.OrderedObject, bool, error) {
	if dryRun || msgStatus == "ignore" || msgStatus == "ignored" || followUp == "rien" || followUp == "nothing" {
		return core.OrderedObject{}, false, nil
	}
	translator := ruleTranslator(tr)
	var out core.OrderedObject
	var hasBlock bool
	err := d.readConn(ctx, func(c *sql.Conn) error {
		rows, err := rowMap(ctx, c,
			"SELECT m.*, c.type AS canal_type FROM reveil_message rm JOIN message m ON m.id=rm.message_id "+
				"JOIN canal c ON c.id=m.canal_id WHERE rm.reveil_id=? AND "+unsealedMessageCondition("m")+" ORDER BY m.recu_le, m.id", wakeupID)
		if err != nil {
			return err
		}
		if len(rows) == 0 {
			return nil
		}
		since := earliestReceivedAt(rows)
		personIDs := authorPersonIDs(rows)
		unqualified, durable, err := memoryPromptPeopleLines(ctx, c, personIDs, since, translator)
		if err != nil {
			return err
		}
		unlinked, err := d.memoryPromptUnlinkedTopicLines(ctx, c, rows, translator)
		if err != nil {
			return err
		}
		var followUps []string
		if followUp == "agi" || followUp == "acted" { //nolint:misspell // stored follow-up value, shared with Python
			followUps, err = memoryPromptFollowUpLines(ctx, c, rows, translator)
			if err != nil {
				return err
			}
		}
		out, hasBlock = core.AssembleMemoryPrompts(unqualified, durable, unlinked, followUps)
		return nil
	})
	return out, hasBlock, err
}

func earliestReceivedAt(rows []map[string]any) string {
	earliest := ""
	for _, row := range rows {
		at := rowString(row, "recu_le")
		if at != "" && (earliest == "" || at < earliest) {
			earliest = at
		}
	}
	return earliest
}

func authorPersonIDs(rows []map[string]any) []int64 {
	seen := map[int64]bool{}
	ids := []int64{}
	for _, row := range rows {
		if id, ok := mapInt(row, "auteur_personne_id"); ok && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	return ids
}

func memoryPromptPeopleLines(ctx context.Context, c *sql.Conn, personIDs []int64, since string,
	tr *core.Translator) ([]string, []string, error) {
	unqualified := []string{}
	durable := []string{}
	for _, pid := range personIDs {
		pe, err := oneRow(ctx, c, "SELECT * FROM personne WHERE id=?", pid)
		if err != nil {
			return nil, nil, err
		}
		if pe == nil || mustInt(pe, "est_titulaire") != 0 || rowString(pe, "archive_le") != "" {
			continue
		}
		nature := rowString(pe, "nature")
		if nature == "machine" || nature == "liste" {
			continue
		}
		qualified, err := isMemoryPromptPersonQualified(ctx, c, pe)
		if err != nil {
			return nil, nil, err
		}
		name := rowString(pe, "nom")
		slug := rowString(pe, "slug")
		if !qualified {
			unqualified = append(unqualified, core.UnqualifiedPersonLine(tr, pid, name, slug))
		}
		noRecent, err := hasNoRecentFactOrNote(ctx, c, pid, since)
		if err != nil {
			return nil, nil, err
		}
		if noRecent {
			durable = append(durable, core.DurableFactLine(tr, pid, name, slug))
		}
	}
	return unqualified, durable, nil
}

func isMemoryPromptPersonQualified(ctx context.Context, c *sql.Conn, pe map[string]any) (bool, error) {
	pid := mustInt(pe, "id")
	idx, err := oneRow(ctx, c, "SELECT fonction, organisation FROM main.v_index WHERE personne_id=?", pid)
	if err != nil {
		return false, err
	}
	conf, err := oneRow(ctx, c, "SELECT niveau FROM main.confiance WHERE personne_id=? AND valide_au IS NULL ORDER BY id DESC LIMIT 1", pid)
	if err != nil {
		return false, err
	}
	factRows, err := rowMap(ctx, c, "SELECT attribut, valeur FROM main.fait_personne WHERE personne_id=? AND valide_au IS NULL", pid)
	if err != nil {
		return false, err
	}
	facts := make([]core.QualificationFact, 0, len(factRows))
	for _, f := range factRows {
		facts = append(facts, core.QualificationFact{
			Attribute: rowString(f, "attribut"),
			Value:     rowString(f, "valeur"),
		})
	}
	card := core.PersonCard{
		Nature:       rowString(pe, "nature"),
		IsOwner:      mustInt(pe, "est_titulaire") != 0,
		Facts:        facts,
		Function:     rowString(idx, "fonction"),
		Organization: rowString(idx, "organisation"),
		Trust:        rowString(conf, "niveau"),
	}
	return core.IsPersonQualified(card), nil
}

func hasNoRecentFactOrNote(ctx context.Context, c *sql.Conn, personID int64, since string) (bool, error) {
	if since == "" {
		return true, nil
	}
	queries := []string{
		"SELECT MAX(cree_le) AS le FROM fait_personne WHERE personne_id=? AND valide_au IS NULL",
		"SELECT MAX(cree_le) AS le FROM note WHERE objet_table='personne' AND objet_id=? AND valide_au IS NULL",
	}
	for _, q := range queries {
		row, err := oneRow(ctx, c, q, personID)
		if err != nil {
			return false, err
		}
		if row != nil {
			if le := rowString(row, "le"); le != "" && le >= since {
				return false, nil
			}
		}
	}
	return true, nil
}

func (d *DB) memoryPromptUnlinkedTopicLines(ctx context.Context, c *sql.Conn, rows []map[string]any, tr *core.Translator) ([]string, error) {
	lines := []string{}
	for _, m := range rows {
		if m["sujet_id"] != nil {
			continue
		}
		sender := textPtr(m, "emetteur")
		if sender != nil && *sender != "autrui" { //nolint:misspell // stored sender value, shared with Python
			continue
		}
		status := rowString(m, "statut")
		if status == "ignore" || status == "clos" || rowString(m, "canal_type") == "notes" {
			continue
		}
		known, err := d.knownTopicsForMessage(ctx, c, intPtr(m, "canal_id"), intPtr(m, "auteur_personne_id"))
		if err != nil {
			return nil, err
		}
		lines = append(lines, core.UnlinkedTopicLine(tr, mustInt(m, "id"), known))
	}
	return lines, nil
}

func (d *DB) knownTopicsForMessage(ctx context.Context, c *sql.Conn, channelID, authorID *int64) ([]string, error) {
	seen := map[string]bool{}
	slugs := []string{}
	addSlug := func(slug string) {
		if slug != "" && !seen[slug] && len(slugs) < 4 {
			seen[slug] = true
			slugs = append(slugs, slug)
		}
	}
	if channelID != nil {
		rows, err := rowMap(ctx, c,
			"SELECT s.slug FROM message mm JOIN sujet s ON s.id=mm.sujet_id WHERE mm.canal_id=? AND "+d.reachTopicListed("s")+" "+
				"GROUP BY s.id ORDER BY MAX(mm.recu_le) DESC", *channelID)
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			addSlug(rowString(r, "slug"))
		}
	}
	if authorID != nil && len(slugs) < 4 {
		rows, err := rowMap(ctx, c,
			"SELECT s.slug FROM personne_sujet ps JOIN sujet s ON s.id=ps.sujet_id "+
				"WHERE ps.personne_id=? AND ps.valide_au IS NULL AND "+d.reachTopicListed("s")+" ORDER BY ps.id", *authorID)
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			addSlug(rowString(r, "slug"))
		}
	}
	return slugs, nil
}

func memoryPromptFollowUpLines(ctx context.Context, c *sql.Conn, rows []map[string]any, tr *core.Translator) ([]string, error) {
	lines := []string{}
	for _, m := range rows {
		status := rowString(m, "statut")
		if !containsString(memoryPromptWaitStatuses, status) {
			continue
		}
		has, err := messageHasFollowUp(ctx, c, m)
		if err != nil {
			return nil, err
		}
		if !has {
			lines = append(lines, core.DatedFollowUpLine(tr, mustInt(m, "id"), tr.Name(core.CategoryValues, status)))
		}
	}
	return lines, nil
}

func messageHasFollowUp(ctx context.Context, c *sql.Conn, m map[string]any) (bool, error) {
	if rowString(m, "echeance_relance") != "" {
		return true, nil
	}
	mid := mustInt(m, "id")
	hist, err := oneRow(ctx, c,
		"SELECT apres FROM historique WHERE table_nom='message' AND ligne_id=? AND champ='suite' ORDER BY id DESC LIMIT 1", mid)
	if err != nil {
		return false, err
	}
	if hist != nil && rowString(hist, "apres") != "" {
		return true, nil
	}
	if caseID := intPtr(m, "dossier_id"); caseID != nil {
		d, err := oneRow(ctx, c, "SELECT etat, echeance FROM dossier WHERE id=?", *caseID)
		if err != nil {
			return false, err
		}
		if d != nil && containsString(memoryPromptOpenCases, rowString(d, "etat")) && rowString(d, "echeance") != "" {
			return true, nil
		}
	}
	return false, nil
}
