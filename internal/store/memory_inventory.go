// `person inventory` (ported from `assistant/services_inventaire.py`): every contact of the
// owner, their volumes both ways, and what is known of them. Strictly read-only. The owner
// is identified only by `emetteur` / `de_titulaire` / `est_titulaire`, never by name. This
// file holds only the SQL reads into typed rows; the aggregation, each line, the filter, the
// order and the summary are the pure core (`core.BuildInventory`).

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

// InventoryOptions is the read of `person inventory`.
type InventoryOptions struct {
	Sort        string // volume | recent | nom ("" reads volume)
	Status      string // one of core.InventoryStatusTags, "" for every contact
	Nature      string // one of core.PersonNatures ("" reads humain, the collection default)
	MinMessages *int   // nil reads 1; 0 reads every known human
	Limit       *int   // nil reads 100; 0 lists all
	SummaryOnly bool   // counts by status only
	Location    *time.Location
}

// InventoryNatureWhere is the pure SQL condition on `personne.nature` of the inventory read
// (`person inventory --nature`): "" keeps the collection default (every new sender is created
// `humain`), a known nature filters on it, anything else is refused. The tool never sorts senders
// by itself (#355): the agent lists the candidates, the owner decides with `person nature`.
func InventoryNatureWhere(nature string) (string, error) {
	if nature == "" {
		return "nature='humain'", nil
	}
	if !containsString(core.PersonNatures, nature) {
		return "", fmt.Errorf("%w: --nature: %s", ErrInvalidInventoryNature, strings.Join(core.PersonNatures, ", "))
	}
	return "nature='" + nature + "'", nil
}

// inventoryOptionsWhere checks the options of `person inventory` before any read: a sort outside
// core.InventorySorts, a status outside core.InventoryStatusTags or an unknown nature is refused
// ("" reads the default of each); it answers the SQL condition on the nature.
func inventoryOptionsWhere(opts InventoryOptions) (string, error) {
	if opts.Sort != "" && !containsString(core.InventorySorts, opts.Sort) {
		return "", fmt.Errorf("%w: --sort: %s", ErrInvalidInventorySort, strings.Join(core.InventorySorts, ", "))
	}
	if opts.Status != "" && !containsString(core.InventoryStatusTags, opts.Status) {
		return "", fmt.Errorf("%w: --status: %s", ErrInvalidInventoryStatus, strings.Join(core.InventoryStatusTags, ", "))
	}
	return InventoryNatureWhere(opts.Nature)
}

// PersonInventory is `person inventory` (services_inventaire.cmd_inventaire): the options are
// checked, the rows read in one read connection, and the answer decided by the pure core
// (`core.BuildInventory`).
func (d *DB) PersonInventory(ctx context.Context, opts InventoryOptions) (core.InventoryResult, error) {
	natureWhere, err := inventoryOptionsWhere(opts)
	if err != nil {
		return core.InventoryResult{}, err
	}
	// a key lists by the nature it is shown: one left out reads as the default
	natureWhere = strings.Replace(natureWhere, "nature", "("+d.shownColumn("nature", "id", "'humain'")+")", 1)
	var facts core.InventoryFacts
	err = d.readConn(ctx, func(c *sql.Conn) error {
		if err := readInventoryActivity(ctx, c, &facts); err != nil {
			return err
		}
		return d.readInventoryKnowledge(ctx, c, natureWhere, &facts)
	})
	if err != nil {
		return core.InventoryResult{}, err
	}
	return core.BuildInventory(facts, core.InventoryView{
		Sort: opts.Sort, Status: opts.Status, Nature: opts.Nature, MinMessages: opts.MinMessages,
		Limit: opts.Limit, SummaryOnly: opts.SummaryOnly, Location: opts.Location,
	}), nil
}

// readInventoryActivity reads what the aggregation folds: the owner card, the messages of the
// inventory channel types, their known recipients, the current channel members, and the
// unattached members of the one-to-one chats.
func readInventoryActivity(ctx context.Context, c *sql.Conn, facts *core.InventoryFacts) error {
	ownerRow, err := oneRow(ctx, c, "SELECT id FROM personne WHERE est_titulaire=1 ORDER BY id LIMIT 1")
	if err != nil {
		return err
	}
	if ownerRow != nil {
		facts.OwnerID, _ = mapInt(ownerRow, "id")
	}
	if facts.Messages, err = readInventoryMessages(ctx, c); err != nil {
		return err
	}
	facts.MailRecipients, err = idListMap(ctx, c,
		"SELECT message_id, personne_id FROM message_destinataire WHERE personne_id IS NOT NULL AND "+addressedRoles,
		"message_id", "personne_id")
	if err != nil {
		return err
	}
	facts.ChannelMembers, err = idListMap(ctx, c,
		"SELECT canal_id, personne_id FROM canal_membre WHERE personne_id IS NOT NULL AND parti_le IS NULL", "canal_id", "personne_id")
	if err != nil {
		return err
	}
	addresses, err := ownerAddresses(ctx, c)
	if err != nil {
		return err
	}
	members, err := readUnattachedMembers(ctx, c)
	if err != nil {
		return err
	}
	facts.FreeMembers = core.CountFreeMembers(members, addresses)
	return nil
}

// readInventoryMessages reads the messages of the inventory channel types, as the aggregation
// reads them.
func readInventoryMessages(ctx context.Context, c *sql.Conn) ([]core.InventoryMessage, error) {
	rows, err := rowMap(ctx, c, `SELECT m.id, m.canal_id, c.type AS canal_type, m.auteur_personne_id,
		m.emetteur, m.de_titulaire, m.recu_le, m.sujet_id, m.dossier_id
		FROM message m JOIN canal c ON c.id=m.canal_id
		WHERE c.type IN ('conversation_mail','chat_1a1','chat_groupe','canal_equipe') AND `+unsealedMessageCondition("m"))
	if err != nil {
		return nil, err
	}
	messages := make([]core.InventoryMessage, 0, len(rows))
	for _, row := range rows {
		author, _ := mapInt(row, "auteur_personne_id")
		msg := core.InventoryMessage{
			ID: mustInt(row, "id"), ChannelID: mustInt(row, "canal_id"), ChannelType: rowString(row, "canal_type"),
			AuthorPersonID: author,
			FromOwner:      mustInt(row, "de_titulaire") != 0,
			ReceivedAt:     rowString(row, "recu_le"),
		}
		msg.Sender, msg.SenderKnown = mapText(row, "emetteur")
		msg.TopicID, msg.TopicKnown = mapInt(row, "sujet_id")
		msg.CaseID, msg.CaseKnown = mapInt(row, "dossier_id")
		messages = append(messages, msg)
	}
	return messages, nil
}

// readInventoryKnowledge reads what is known of each contact: the people of the nature read,
// the labels of topics, cases and channels, cards, trust, mandates, follow-up rules, attached
// topics, cases and links, the proofs of presentation, the styles and the groups.
func (d *DB) readInventoryKnowledge(ctx context.Context, c *sql.Conn, natureWhere string, facts *core.InventoryFacts) error {
	var err error
	if facts.People, err = readInventoryPeople(ctx, c, natureWhere); err != nil {
		return err
	}
	if facts.TopicLabels, err = labelMap(ctx, c, "SELECT id, libelle FROM sujet"); err != nil {
		return err
	}
	if facts.CaseTitles, err = labelMap(ctx, c, "SELECT id, titre FROM dossier"); err != nil {
		return err
	}
	if facts.ChannelTitles, err = labelMap(ctx, c, "SELECT id, titre FROM canal"); err != nil {
		return err
	}
	if err = readInventoryCards(ctx, c, facts); err != nil {
		return err
	}
	if facts.TrustHidden, err = d.hiddenTrustOnConn(ctx, c); err != nil {
		return err
	}
	if err = d.readInventoryRules(ctx, c, facts); err != nil {
		return err
	}
	if facts.PersonTopics, err = multiLabelMap(ctx, c,
		"SELECT ps.personne_id, s.libelle AS label FROM personne_sujet ps JOIN sujet s ON s.id=ps.sujet_id WHERE ps.valide_au IS NULL AND "+d.reachTopicListed("s"), "personne_id", "label"); err != nil {
		return err
	}
	if facts.PersonCases, err = multiLabelMap(ctx, c,
		"SELECT dp.personne_id, d.titre AS label FROM dossier_personne dp JOIN dossier d ON d.id=dp.dossier_id", "personne_id", "label"); err != nil {
		return err
	}
	if facts.PersonLinks, err = multiLabelMap(ctx, c,
		"SELECT objet_id, libelle AS label FROM lien WHERE objet_table='personne' AND libelle IS NOT NULL", "objet_id", "label"); err != nil {
		return err
	}
	if facts.Presentations, err = presentationReasons(ctx, c); err != nil {
		return err
	}
	if facts.Styles, err = readInventoryStyles(ctx, c); err != nil {
		return err
	}
	facts.GroupsOf, err = readGroupsOf(ctx, c)
	return err
}

// readInventoryPeople reads the contacts of the nature read, owner and archived excluded, in the
// order the base answers them (the sort keeps it on ties).
func readInventoryPeople(ctx context.Context, c *sql.Conn, natureWhere string) ([]core.InventoryPerson, error) {
	rows, err := rowMap(ctx, c, "SELECT * FROM personne WHERE "+natureWhere+" AND est_titulaire=0 AND archive_le IS NULL")
	if err != nil {
		return nil, err
	}
	people := make([]core.InventoryPerson, 0, len(rows))
	for _, row := range rows {
		people = append(people, core.InventoryPerson{ID: mustInt(row, "id"), Slug: rowString(row, "slug"), Name: rowString(row, "nom")})
	}
	return people, nil
}

// readInventoryCards reads who has a current fact and the current trust level of each person,
// the latest row winning.
func readInventoryCards(ctx context.Context, c *sql.Conn, facts *core.InventoryFacts) error {
	// that there is a fact, not what it says: a card with one the key is not shown is not called empty
	faitRows, err := rowMap(ctx, c, "SELECT personne_id FROM main.fait_personne WHERE valide_au IS NULL")
	if err != nil {
		return err
	}
	facts.HasFacts = map[int64]bool{}
	for _, row := range faitRows {
		if value, ok := mapInt(row, "personne_id"); ok && value != 0 {
			facts.HasFacts[value] = true
		}
	}
	confRows, err := rowMap(ctx, c, "SELECT personne_id, niveau FROM confiance WHERE valide_au IS NULL ORDER BY id")
	if err != nil {
		return err
	}
	facts.Trust = map[int64]string{}
	for _, row := range confRows {
		if pid, ok := mapInt(row, "personne_id"); ok {
			facts.Trust[pid] = rowString(row, "niveau")
		}
	}
	return nil
}

// readInventoryRules reads the mode-matrix rows and the current sender follow-up rules of each
// person.
func (d *DB) readInventoryRules(ctx context.Context, c *sql.Conn, facts *core.InventoryFacts) error {
	matrixRows, err := rowMap(ctx, c, "SELECT v.id, v.personne_id, v.envoi, v.marque, v.mandat_id, "+
		"m.client_key_id AS mandat_client_key_id FROM v_matrice v LEFT JOIN mandat m ON m.id=v.mandat_id "+
		"WHERE v.personne_id IS NOT NULL")
	if err != nil {
		return err
	}
	facts.Mandates = map[int64][]core.MandateRef{}
	for _, row := range d.heldModeLines(matrixRows) {
		if pid, ok := mapInt(row, "personne_id"); ok {
			facts.Mandates[pid] = append(facts.Mandates[pid], core.MandateRef{
				Rule: mustInt(row, "id"), Send: rowString(row, "envoi"), Mark: rowString(row, "marque"),
				Mandate: intPtr(row, "mandat_id"),
			})
		}
	}
	followRows, err := rowMap(ctx, c, "SELECT id, personne_id, niveau FROM follow_rule WHERE valide_au IS NULL AND client_key_id IS NULL AND axe='sender' AND personne_id IS NOT NULL "+
		"AND NOT EXISTS (SELECT 1 FROM follow_condition fc WHERE fc.rule_id=follow_rule.id AND (fc.clause>0 OR fc.fact<>'person'))")
	if err != nil {
		return err
	}
	facts.FollowUp = map[int64][]core.FollowRef{}
	for _, row := range followRows {
		if pid, ok := mapInt(row, "personne_id"); ok {
			facts.FollowUp[pid] = append(facts.FollowUp[pid], core.FollowRef{Rule: mustInt(row, "id"), Level: rowString(row, "niveau")})
		}
	}
	return nil
}
