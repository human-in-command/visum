// Strictly read-only: a view drops what has been settled since, without writing.
//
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

type SuiteEntry struct {
	MessageID  int64
	Title      *string
	Author     *string
	ToDo       *string
	Ticket     *string
	RetryLocal string
	Next       string
}

var suitesSQL = `WITH latest_suite(ligne_id, max_id) AS MATERIALIZED (
    SELECT ligne_id, MAX(id) FROM historique WHERE table_nom='message' AND champ='suite' GROUP BY ligne_id
)
SELECT m.id, m.canal_id, m.auteur_nom, m.echeance_relance, c.titre, j.titre AS a_faire, j.ticket
    FROM latest_suite ls CROSS JOIN historique h ON h.id=ls.max_id CROSS JOIN message m ON m.id=ls.ligne_id
    CROSS JOIN canal c ON c.id=m.canal_id CROSS JOIN journal j ON j.id=CAST(h.apres AS INTEGER)
    WHERE m.echeance_relance IS NOT NULL AND m.statut IN ('clos','ignore','envoye')
      AND ` + unsealedMessageCondition("m") + ` AND ` + unsealedJournalCondition("j") + ` ORDER BY m.echeance_relance, m.id`

type dueSuiteRow struct {
	entry   SuiteEntry
	channel *int64
	dueISO  string
}

func dueSuiteRows(ctx context.Context, c *sql.Conn, nowISO string, loc *time.Location, tr *core.Translator,
	scope *core.SpaceScope) ([]dueSuiteRow, error) {
	now, err := core.ParseUTC(nowISO)
	if err != nil {
		return nil, err
	}
	today := localDay(now, loc)
	rows, err := rowMap(ctx, c, suitesSQL)
	if err != nil {
		return nil, err
	}
	rows = scopedRows(rows, "canal_id", scope)
	out := make([]dueSuiteRow, 0, len(rows))
	for _, row := range rows {
		dueISO := rowString(row, "echeance_relance")
		dueAt, err := core.ParseUTC(dueISO)
		if err != nil {
			return nil, fmt.Errorf("read a follow-up day: %w", err)
		}
		if localDay(dueAt, loc) > today {
			continue
		}
		suiteID := mustInt(row, "id")
		entry := SuiteEntry{
			MessageID: suiteID, Title: textPtr(row, "titre"), Author: textPtr(row, "auteur_nom"),
			ToDo: textPtr(row, "a_faire"), Ticket: textPtr(row, "ticket"),
			RetryLocal: textValue(localPtr(dueISO, loc)),
			Next:       tr.M("msg.services_suite.next", core.IntParam("id", suiteID)),
		}
		out = append(out, dueSuiteRow{entry: entry, channel: intPtr(row, "canal_id"), dueISO: dueISO})
	}
	return out, nil
}

func suitesVue(ctx context.Context, c *sql.Conn, nowISO string, loc *time.Location, tr *core.Translator,
	scope *core.SpaceScope) ([]SuiteEntry, error) {
	rows, err := dueSuiteRows(ctx, c, nowISO, loc, tr, scope)
	if err != nil {
		return nil, err
	}
	out := make([]SuiteEntry, len(rows))
	for i, row := range rows {
		out[i] = row.entry
	}
	return out, nil
}

func localDay(at time.Time, loc *time.Location) string {
	zone := loc
	if zone == nil {
		zone = time.Local
	}
	local := at.In(zone)
	return fmt.Sprintf("%04d-%02d-%02d", local.Year(), int(local.Month()), local.Day())
}

type NoReplyEntry struct {
	MessageID     int64
	Conversation  int64
	Title         *string
	Author        *string
	ReceivedLocal string
	Ticket        *string
	Next          string
}

const (
	noReplyTicketSQL = `COALESCE((SELECT j.ticket FROM journal j WHERE j.ticket IS NOT NULL AND (j.message_id=m.id OR j.dossier_id=m.dossier_id) ORDER BY j.id DESC LIMIT 1),
    (SELECT l.valeur FROM lien l WHERE l.systeme IN ('tracker','forge') AND ((l.objet_table='message' AND l.objet_id=m.id) OR (l.objet_table='dossier' AND l.objet_id=m.dossier_id)) ORDER BY l.id DESC LIMIT 1))`
	noReplyAnyTicketSQL = `SELECT EXISTS (SELECT 1 FROM journal WHERE ticket IS NOT NULL) OR EXISTS (SELECT 1 FROM lien WHERE systeme IN ('tracker','forge'))`
)

// The instant is bound twice: messages with a status since then are found first, so the conditions
// are not read for every closed message (#892).
func noReplySQL() string {
	replyM := strings.ReplaceAll(triageReplySQL, "%s", "m")
	replyR := strings.ReplaceAll(triageReplySQL, "%s", "r")
	return `SELECT m.id, m.canal_id, m.recu_le, m.auteur_nom, c.titre, ` + noReplyTicketSQL + ` AS ticket
    FROM message m JOIN canal c ON c.id=m.canal_id JOIN personne pe ON pe.id=m.auteur_personne_id
    JOIN message_statut s ON s.id=(SELECT s2.id FROM message_statut s2 WHERE s2.message_id=m.id
                                   ORDER BY s2.le DESC, s2.id DESC LIMIT 1)
    WHERE m.id IN (SELECT message_id FROM message_statut WHERE le>=?) AND m.statut='clos' AND s.le>=? AND c.type IN ('chat_1a1','conversation_mail') AND pe.nature='humain' AND pe.est_titulaire=0
      AND NOT ` + replyM + `
      AND COALESCE(s.raison,'')<>? AND ticket IS NOT NULL
      AND ` + unsealedMessageCondition("m") + `
      AND NOT EXISTS (SELECT 1 FROM message r WHERE r.canal_id=m.canal_id AND r.recu_le>=m.recu_le AND ` + replyR + `)
      AND NOT EXISTS (SELECT 1 FROM envoi e WHERE e.canal_id=m.canal_id AND e.simule=0 AND e.le>=m.recu_le AND (e.http
                      IS NULL OR e.http<300))
      AND NOT EXISTS (SELECT 1 FROM message_reaction x WHERE x.message_id=m.id AND x.emetteur='titulaire' AND
                      x.retiree_le IS NULL)
      AND NOT EXISTS (SELECT 1 FROM message d JOIN message_statut n ON n.message_id=d.id WHERE d.canal_id=m.canal_id AND
                      d.recu_le>=m.recu_le AND n.raison LIKE 'no_reply_needed%')
      AND NOT EXISTS (SELECT 1 FROM message d WHERE d.canal_id=m.canal_id AND d.recu_le>=m.recu_le AND d.echeance_relance
                      IS NOT NULL AND (SELECT h.apres FROM historique h WHERE h.table_nom='message' AND h.ligne_id=d.id
                      AND h.champ='suite' ORDER BY h.id DESC LIMIT 1) IS NOT NULL)
    ORDER BY m.recu_le, m.id`
}

func closedNoReplyVue(ctx context.Context, c *sql.Conn, nowISO string, loc *time.Location, tr *core.Translator,
	scope *core.SpaceScope) ([]NoReplyEntry, error) {
	now, err := core.ParseUTC(nowISO)
	if err != nil {
		return nil, err
	}
	var ticketed bool
	if err := c.QueryRowContext(ctx, noReplyAnyTicketSQL).Scan(&ticketed); err != nil {
		return nil, fmt.Errorf("check for tickets: %w", err)
	}
	if !ticketed {
		return []NoReplyEntry{}, nil
	}
	since := core.ToUTCISO(now.AddDate(0, 0, -7))
	rows, err := rowMap(ctx, c, noReplySQL(), since, since, core.ReadingSeenReason)
	if err != nil {
		return nil, err
	}
	byChannel := map[int64]map[string]any{}
	for _, row := range scopedRows(rows, "canal_id", scope) {
		byChannel[mustInt(row, "canal_id")] = row
	}
	kept := make([]map[string]any, 0, len(byChannel))
	for _, row := range byChannel {
		kept = append(kept, row)
	}
	sortRowsByReceived(kept)
	out := make([]NoReplyEntry, 0, len(kept))
	for _, row := range kept {
		id := mustInt(row, "id")
		out = append(out, NoReplyEntry{
			MessageID: id, Conversation: mustInt(row, "canal_id"), Title: textPtr(row, "titre"),
			Author: textPtr(row, "auteur_nom"), ReceivedLocal: textValue(localPtr(rowString(row, "recu_le"), loc)),
			Ticket: textPtr(row, "ticket"),
			Next:   tr.M("msg.services_sans_reponse.next", core.IntParam("id", id)),
		})
	}
	return out, nil
}

func sortRowsByReceived(rows []map[string]any) {
	for i := 1; i < len(rows); i++ {
		for j := i; j > 0; j-- {
			a, b := rows[j-1], rows[j]
			less := rowString(a, "recu_le") < rowString(b, "recu_le") ||
				(rowString(a, "recu_le") == rowString(b, "recu_le") && mustInt(a, "id") < mustInt(b, "id"))
			if less {
				break
			}
			rows[j-1], rows[j] = b, a
		}
	}
}

type DeferredContact struct {
	Name        string
	Identifier  string
	PersonID    *int64
	Occurrences int
	Repeated    bool
}

type DeferredSubject struct {
	Name       string
	Identifier string
}

type DeferredQualification struct {
	Contacts     []DeferredContact
	Subjects     []DeferredSubject
	NextCommands []string
}

type deferredRow struct {
	rowID      int64
	typ        string
	identifier string
	libelle    *string
	personID   *int64
	slug       *string
	sendID     *int64
}

// The debts of the pre-flights the call may read, but for those on a person who is sealed or out of its reach (#695).
func deferredDebtsSQL() string {
	unseen := "(" + sealedCardsSQL + " UNION SELECT id FROM main.personne WHERE id NOT IN (SELECT id FROM personne))"
	return "SELECT q.* FROM qualification_differee q WHERE q.envoi_id IS NOT NULL AND q.levee_le IS NULL " +
		"AND EXISTS (SELECT 1 FROM preflight p WHERE p.id=q.preflight_id AND " + unsealedPreflightCondition("p") + ") " +
		"AND (q.type<>'personne' OR (COALESCE(q.personne_id,0) NOT IN " + unseen +
		" AND lower(q.identifiant) NOT IN (SELECT lower(valeur) FROM main.identite WHERE type='mail' AND " +
		"valeur IS NOT NULL AND personne_id IN " + unseen + ")" +
		" AND lower(q.identifiant) NOT IN (SELECT lower(slug) FROM main.personne WHERE id IN " + unseen + "))) " +
		"ORDER BY q.id"
}

// A debt naming a sealed person is hidden: neither its contact nor its send count stands (#695).
func deferredQualifications(ctx context.Context, c *sql.Conn, tr *core.Translator) (*DeferredQualification, error) {
	rows, err := rowMap(ctx, c, deferredDebtsSQL())
	if err != nil {
		return nil, err
	}
	remaining := []deferredRow{}
	for _, row := range rows {
		rest, err := deferredRestante(ctx, c, row)
		if err != nil {
			return nil, err
		}
		if rest != nil {
			remaining = append(remaining, *rest)
		}
	}
	if len(remaining) == 0 {
		return nil, nil
	}
	return summarizeDeferred(remaining, ruleTranslator(tr)), nil
}

func deferredRestante(ctx context.Context, c *sql.Conn, row map[string]any) (*deferredRow, error) {
	out := deferredRow{
		rowID: mustInt(row, "id"), typ: rowString(row, "type"),
		identifier: rowString(row, "identifiant"), libelle: textPtr(row, "libelle"),
		personID: intPtr(row, "personne_id"), sendID: intPtr(row, "envoi_id"),
	}
	if out.typ == "sujet" {
		names := map[string]bool{}
		for _, name := range []string{out.identifier, textValue(out.libelle)} {
			if folded := strings.ToLower(strings.TrimSpace(name)); folded != "" {
				names[folded] = true
			}
		}
		subjects, err := rowMap(ctx, c, "SELECT slug, libelle FROM sujet")
		if err != nil {
			return nil, err
		}
		for _, subject := range subjects {
			for _, name := range []string{rowString(subject, "slug"), rowString(subject, "libelle")} {
				if names[strings.ToLower(strings.TrimSpace(name))] {
					return nil, nil
				}
			}
		}
		return &out, nil
	}
	personID, slug, found, sealed, err := deferredPerson(ctx, c, out.personID, out.identifier)
	if err != nil {
		return nil, err
	}
	if !found {
		_ = slug
		return &out, nil
	}
	if sealed {
		// The debt names a sealed person: nothing of it is owed in view (#695).
		return nil, nil
	}
	qualified, err := deferredQualified(ctx, c, personID)
	if err != nil {
		return nil, err
	}
	if qualified {
		return nil, nil
	}
	out.personID = &personID
	out.slug = &slug
	return &out, nil
}

// Follows merges, so the seal is read on the person the debt stands on now (#695).
func deferredPerson(ctx context.Context, c *sql.Conn, personID *int64, identifier string) (int64, string, bool, bool, error) {
	pid := int64(0)
	if personID != nil {
		pid = *personID
	} else if strings.Contains(identifier, "@") {
		row, err := oneRow(ctx, c,
			"SELECT personne_id FROM identite WHERE type='mail' AND lower(valeur)=lower(?) AND valide_au IS NULL ORDER BY id DESC LIMIT 1",
			identifier)
		if err != nil {
			return 0, "", false, false, err
		}
		if row == nil {
			return 0, "", false, false, nil
		}
		pid = mustInt(row, "personne_id")
	} else {
		row, err := oneRow(ctx, c, "SELECT id FROM personne WHERE slug=?", identifier)
		if err != nil {
			return 0, "", false, false, err
		}
		if row == nil {
			return 0, "", false, false, nil
		}
		pid = mustInt(row, "id")
	}
	seen := map[int64]bool{}
	for pid != 0 && !seen[pid] {
		seen[pid] = true
		row, err := oneRow(ctx, c,
			"SELECT id, slug, scelle_le, fusionnee_dans_id FROM personne WHERE id=?", pid)
		if err != nil {
			return 0, "", false, false, err
		}
		if row == nil {
			return 0, "", false, false, nil
		}
		next := intPtr(row, "fusionnee_dans_id")
		if next == nil || *next == 0 {
			return pid, rowString(row, "slug"), true, textPtr(row, "scelle_le") != nil, nil
		}
		pid = *next
	}
	return 0, "", false, false, nil
}

func deferredQualified(ctx context.Context, c *sql.Conn, personID int64) (bool, error) {
	row, err := oneRow(ctx, c,
		"SELECT nature, est_titulaire, archive_le FROM personne WHERE id=?", personID)
	if err != nil || row == nil {
		return false, err
	}
	if textPtr(row, "archive_le") != nil {
		return true, nil
	}
	if mustInt(row, "est_titulaire") != 0 {
		return true, nil
	}
	nature := rowString(row, "nature")
	if nature == "machine" || nature == "liste" { //nolint:misspell // stored person natures, shared with Python
		return true, nil
	}
	confRow, err := oneRow(ctx, c,
		"SELECT niveau FROM main.confiance WHERE personne_id=? AND valide_au IS NULL ORDER BY id DESC LIMIT 1", personID)
	if err != nil {
		return false, err
	}
	conf := ""
	if confRow != nil {
		conf = strings.ToLower(strings.TrimSpace(rowString(confRow, "niveau")))
	}
	if conf == "" || conf == "a_qualifier" { //nolint:misspell // stored trust level, shared with Python
		return false, nil
	}
	viewRow, err := oneRow(ctx, c,
		"SELECT fonction, organisation FROM main.v_index WHERE personne_id=?", personID)
	if err != nil {
		return false, err
	}
	if viewRow != nil && (rowString(viewRow, "fonction") != "" || rowString(viewRow, "organisation") != "") {
		return true, nil
	}
	factRows, err := rowMap(ctx, c,
		"SELECT attribut FROM main.fait_personne WHERE personne_id=? AND valide_au IS NULL", personID)
	if err != nil {
		return false, err
	}
	for _, fact := range factRows {
		switch rowString(fact, "attribut") {
		case "lien_titulaire", "role", "fonction", "relation", "organisation": //nolint:misspell // stored fact attributes, shared with Python
			return true, nil
		}
	}
	return false, nil
}

func summarizeDeferred(rows []deferredRow, tr *core.Translator) *DeferredQualification {
	sends := summarizeDeferredSends(rows)
	out := &DeferredQualification{}
	seenContacts := map[string]bool{}
	seenSubjects := map[string]bool{}
	seenCommands := map[string]bool{}
	for _, row := range rows {
		key := deferredContactKey(row)
		name := row.identifier
		if row.libelle != nil && *row.libelle != "" {
			name = *row.libelle
		}
		commands := deferredCommands(row, tr)
		if row.typ == "sujet" { //nolint:misspell // stored debt type, shared with Python
			if !seenSubjects[key] {
				seenSubjects[key] = true
				out.Subjects = append(out.Subjects, DeferredSubject{Name: name, Identifier: row.identifier})
			}
		} else if !seenContacts[key] {
			seenContacts[key] = true
			n := sends[key]
			if n == 0 {
				n = 1
			}
			out.Contacts = append(out.Contacts, DeferredContact{
				Name: name, Identifier: row.identifier, PersonID: row.personID,
				Occurrences: n, Repeated: n >= 2,
			})
		}
		for _, command := range commands {
			if !seenCommands[command] {
				seenCommands[command] = true
				out.NextCommands = append(out.NextCommands, command)
			}
		}
	}
	if len(out.Contacts) == 0 && len(out.Subjects) == 0 {
		return nil
	}
	return out
}

func summarizeDeferredSends(rows []deferredRow) map[string]int {
	sends := map[string]int{}
	seenSend := map[string]map[int64]bool{}
	for _, row := range rows {
		if row.typ != "personne" { //nolint:misspell // stored debt type, shared with Python
			continue
		}
		key := deferredContactKey(row)
		if seenSend[key] == nil {
			seenSend[key] = map[int64]bool{}
		}
		sendKey := int64(0)
		if row.sendID != nil {
			sendKey = *row.sendID
		}
		if !seenSend[key][sendKey] {
			seenSend[key][sendKey] = true
			sends[key]++
		}
	}
	return sends
}

func deferredContactKey(row deferredRow) string {
	if row.personID != nil {
		return fmt.Sprintf("person:%d", *row.personID)
	}
	return "addr:" + strings.ToLower(row.identifier)
}

func deferredCommands(row deferredRow, tr *core.Translator) []string {
	if row.typ == "sujet" { //nolint:misspell // stored debt type, shared with Python
		libelle := row.identifier
		if row.libelle != nil && *row.libelle != "" {
			libelle = *row.libelle
		}
		return []string{tr.M("msg.qualification.cmd_topic_add",
			core.StringParam("slug", row.identifier), core.StringParam("libelle", libelle))}
	}
	slug := row.identifier
	if row.slug != nil && *row.slug != "" {
		slug = *row.slug
	}
	level := tr.Name("values", "moyenne") //nolint:misspell // stored trust level, shared with Python
	return []string{
		tr.M("msg.qualification.cmd_trust", core.StringParam("slug", slug), core.StringParam("niveau", level)),
		tr.M("msg.qualification.cmd_fact", core.StringParam("slug", slug),
			core.StringParam("valeur", tr.T("msg.qualification.role_placeholder"))),
	}
}

func sourceUnreadByChannel(ctx context.Context, c *sql.Conn, ids []int64) (map[int64]bool, error) {
	out := map[int64]bool{}
	unique := []int64{}
	seen := map[int64]bool{}
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			unique = append(unique, id)
		}
	}
	if len(unique) == 0 {
		return out, nil
	}
	args := make([]any, len(unique))
	for i, id := range unique {
		args[i] = id
	}
	rows, err := rowMap(ctx, c,
		"SELECT objet_id, valeur FROM lien WHERE objet_table='canal' AND type='non_lu_source' "+
			"AND objet_id IN ("+placeHolders(len(unique))+") ORDER BY id", args...)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		out[mustInt(row, "objet_id")] = rowString(row, "valeur") == "1"
	}
	return out, nil
}

// Sealed proposals are hidden (#695).
func draftNotesSQL() string {
	return "SELECT id, canal_id, cree_le FROM proposition p WHERE p.canal_id=? AND p.etat='ouverte' AND p.action='propose' AND " +
		unsealedProposalCondition("p") + " ORDER BY p.id"
}

func draftNotes(ctx context.Context, c *sql.Conn, channelID int64, by core.KeyCaller, loc *time.Location,
	tr *core.Translator) ([]string, error) {
	props, err := rowMap(ctx, c, draftNotesSQL(), channelID)
	if err != nil {
		return nil, err
	}
	out := []string{}
	for _, prop := range props {
		line, err := brouillonNoteLine(ctx, c, prop, by, loc, tr)
		if err != nil {
			return nil, err
		}
		if line != "" {
			out = append(out, line)
		}
	}
	return out, nil
}

func brouillonNoteLine(ctx context.Context, c *sql.Conn, prop map[string]any, by core.KeyCaller, loc *time.Location,
	tr *core.Translator) (string, error) {
	created := rowString(prop, "cree_le")
	channelID := mustInt(prop, "canal_id")
	type reply struct {
		by string
		le string
	}
	replies := []reply{}
	messageRows, err := rowMap(ctx, c,
		"SELECT COALESCE(emetteur,'titulaire') AS par, MAX(recu_le) AS le FROM message WHERE canal_id=? "+
			"AND (emetteur IN ('titulaire','assistant','assistant_presume') OR (emetteur IS NULL AND de_titulaire=1)) GROUP BY 1",
		channelID)
	if err != nil {
		return "", err
	}
	for _, row := range messageRows {
		replies = append(replies, reply{by: rowString(row, "par"), le: rowString(row, "le")})
	}
	sendRows, err := rowMap(ctx, c,
		"SELECT 'assistant' AS par, le FROM envoi WHERE canal_id=? AND simule=0 AND type IN ('message','mail') "+
			"AND proposition_id IS NOT ? AND ((http IS NULL AND ref_message IS NOT NULL) OR http<300)",
		channelID, mustInt(prop, "id"))
	if err != nil {
		return "", err
	}
	for _, row := range sendRows {
		replies = append(replies, reply{by: rowString(row, "par"), le: rowString(row, "le")})
	}
	best := reply{}
	found := false
	for _, candidate := range replies {
		if candidate.le > created && (!found || candidate.le > best.le) {
			best = candidate
			found = true
		}
	}
	if !found {
		return "", nil
	}
	channelRow, err := oneRow(ctx, c, "SELECT type FROM canal WHERE id=?", channelID)
	if err != nil {
		return "", err
	}
	group := channelRow != nil && containsString([]string{"chat_groupe", "canal_equipe"}, rowString(channelRow, "type")) //nolint:misspell // stored channel types, shared with Python
	creator, _, err := creatorOnConn(ctx, c, core.Designation{Table: core.OwnedProposal, ID: mustInt(prop, "id")})
	if err != nil {
		return "", err
	}
	return core.OutdatedDraftLine(core.OutdatedDraft{ID: mustInt(prop, "id"), Creator: creator.KeyID, Group: group,
		By: tr.Value(best.by), At: textValue(localPtr(best.le, loc))}, by, tr), nil
}
