// Strictly read-only. The owner is identified only by `emetteur` / `de_titulaire` / `est_titulaire`,
// never by name.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

type InventoryOptions struct {
	Sort        string // "" reads volume
	Status      string // "" for every contact
	Nature      string // "" reads humain, the collection default
	MinMessages *int   // nil reads 1; 0 reads every known human
	Limit       *int   // nil reads 100; 0 lists all
	SummaryOnly bool
	Location    *time.Location
}

// "" keeps the collection default (every new sender is created `humain`). The tool never sorts senders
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

func inventoryOptionsWhere(opts InventoryOptions) (string, error) {
	if opts.Sort != "" && !containsString(core.InventorySorts, opts.Sort) {
		return "", fmt.Errorf("%w: --sort: %s", ErrInvalidInventorySort, strings.Join(core.InventorySorts, ", "))
	}
	if opts.Status != "" && !containsString(core.InventoryStatusTags, opts.Status) {
		return "", fmt.Errorf("%w: --status: %s", ErrInvalidInventoryStatus, strings.Join(core.InventoryStatusTags, ", "))
	}
	return InventoryNatureWhere(opts.Nature)
}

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
	facts.MailRecipients, err = idListMap(ctx, c, inventoryMailRecipientsSQL())
	if err != nil {
		return err
	}
	facts.ChannelMembers, err = idListMap(ctx, c,
		"SELECT canal_id, personne_id FROM canal_membre WHERE personne_id IS NOT NULL AND parti_le IS NULL")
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

func inventoryMailRecipientsSQL() string {
	return `
		WITH sent(id, canal_id) AS MATERIALIZED (
			SELECT m.id, m.canal_id FROM message m
			WHERE m.de_titulaire=1 AND (m.emetteur IS NULL OR +m.emetteur='titulaire')
			UNION ALL
			SELECT m.id, m.canal_id FROM message m
			WHERE m.emetteur='titulaire' AND COALESCE(m.de_titulaire,0)<>1
		)
		SELECT md.message_id, md.personne_id
		FROM sent
		CROSS JOIN canal c ON c.id=sent.canal_id
		CROSS JOIN message_destinataire md ON md.message_id=sent.id
		WHERE c.type='conversation_mail' AND md.personne_id IS NOT NULL AND md.` + addressedRoles
}

func inventoryMessagesSQL() string {
	return `SELECT m.id, m.canal_id, c.type AS canal_type, m.auteur_personne_id,
		m.emetteur, m.de_titulaire, m.recu_le, m.sujet_id, m.dossier_id
		FROM message m CROSS JOIN canal c ON c.id=m.canal_id
		WHERE c.type IN ('conversation_mail','chat_1a1','chat_groupe','canal_equipe')
		  AND COALESCE(m.emetteur,'') NOT IN ('assistant','assistant_presume') AND ` + unsealedMessageCondition("m")
}

func readInventoryMessages(ctx context.Context, c *sql.Conn) (messages []core.InventoryMessage, err error) {
	rows, err := c.QueryContext(ctx, inventoryMessagesSQL())
	if err != nil {
		return nil, err
	}
	defer func() {
		if cerr := rows.Close(); cerr != nil {
			err = errors.Join(err, cerr)
		}
	}()
	messages = []core.InventoryMessage{}
	for rows.Next() {
		var (
			id, channelID       int64
			channelType         sql.NullString
			author, deTitulaire sql.NullInt64
			sender, receivedAt  sql.NullString
			topicID, caseID     sql.NullInt64
		)
		if err := rows.Scan(&id, &channelID, &channelType, &author, &sender, &deTitulaire, &receivedAt, &topicID, &caseID); err != nil {
			return nil, err
		}
		messages = append(messages, core.InventoryMessage{
			ID: id, ChannelID: channelID, ChannelType: channelType.String,
			AuthorPersonID: author.Int64,
			Sender:         sender.String, SenderKnown: sender.Valid,
			FromOwner:  deTitulaire.Valid && deTitulaire.Int64 != 0,
			ReceivedAt: receivedAt.String,
			TopicID:    topicID.Int64, TopicKnown: topicID.Valid,
			CaseID: caseID.Int64, CaseKnown: caseID.Valid,
		})
	}
	return messages, rows.Err()
}

func (d *DB) readInventoryKnowledge(ctx context.Context, c *sql.Conn, natureWhere string, facts *core.InventoryFacts) error {
	var err error
	if facts.People, err = readInventoryPeople(ctx, c, natureWhere); err != nil {
		return err
	}
	if facts.TopicLabels, err = labelMap(ctx, c, "SELECT id, libelle FROM sujet"); err != nil {
		return err
	}
	if facts.CaseTitles, err = labelMap(ctx, c, "SELECT id, titre FROM dossier WHERE "+unsealedCaseCondition("dossier")); err != nil {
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
		"SELECT ps.personne_id, s.libelle AS label FROM personne_sujet ps JOIN sujet s ON s.id=ps.sujet_id WHERE ps.valide_au IS NULL AND "+d.reachTopicListed("s")); err != nil {
		return err
	}
	if facts.PersonCases, err = multiLabelMap(ctx, c,
		"SELECT dp.personne_id, d.titre AS label FROM dossier_personne dp JOIN dossier d ON d.id=dp.dossier_id WHERE "+unsealedCaseCondition("d")); err != nil {
		return err
	}
	if facts.PersonLinks, err = multiLabelMap(ctx, c,
		"SELECT objet_id, libelle AS label FROM lien WHERE objet_table='personne' AND libelle IS NOT NULL"); err != nil {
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

// The order the base answers in is kept on ties by the sort.
func readInventoryPeople(ctx context.Context, c *sql.Conn, natureWhere string) (people []core.InventoryPerson, err error) {
	rows, err := c.QueryContext(ctx, "SELECT id, slug, nom FROM personne WHERE "+natureWhere+" AND est_titulaire=0 AND archive_le IS NULL")
	if err != nil {
		return nil, err
	}
	defer func() {
		if cerr := rows.Close(); cerr != nil {
			err = errors.Join(err, cerr)
		}
	}()
	people = []core.InventoryPerson{}
	for rows.Next() {
		var id int64
		var slug, name sql.NullString
		if err := rows.Scan(&id, &slug, &name); err != nil {
			return nil, err
		}
		people = append(people, core.InventoryPerson{ID: id, Slug: slug.String, Name: name.String})
	}
	return people, rows.Err()
}

// The latest trust row wins.
func readInventoryCards(ctx context.Context, c *sql.Conn, facts *core.InventoryFacts) (err error) {
	// that there is a fact, not what it says: a card with one the key is not shown is not called empty
	rows, err := c.QueryContext(ctx, "SELECT DISTINCT personne_id FROM main.fait_personne WHERE valide_au IS NULL AND personne_id IS NOT NULL")
	if err != nil {
		return err
	}
	facts.HasFacts = map[int64]bool{}
	for rows.Next() {
		var pid sql.NullInt64
		if err := rows.Scan(&pid); err != nil {
			return errors.Join(err, rows.Close())
		}
		if pid.Valid && pid.Int64 != 0 {
			facts.HasFacts[pid.Int64] = true
		}
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	facts.Trust, err = labelMap(ctx, c, "SELECT personne_id, niveau FROM confiance WHERE valide_au IS NULL ORDER BY id")
	return err
}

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
