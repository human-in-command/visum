// Collecting the learning-signal inputs (ported from `_donnees_personnes`, `_donnees_sujets` and
// `_donnees_dossiers` of `assistant/services_apprentissage.py`): recent activity per person, the free
// topics of recent pre-flights, and the open cases. Strictly read-only.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/human-in-command/visum/internal/core"
)

// learningReceivedSQL counts the messages received from other people, sealed messages excluded (#695).
func learningReceivedSQL() string {
	return `
		SELECT m.auteur_personne_id AS pid, substr(m.recu_le, 1, 10) AS j
		FROM message m JOIN canal c ON c.id=m.canal_id
		WHERE c.type IN ('conversation_mail','chat_1a1','chat_groupe','canal_equipe')
		  AND m.recu_le >= ? AND m.auteur_personne_id IS NOT NULL AND m.auteur_personne_id <> ?
		  AND COALESCE(m.emetteur,'autrui') = 'autrui' AND ` + unsealedMessageCondition("m")
}

// learningSentMailsSQL counts the owner's sent mails by recipient, sealed messages excluded (#695).
func learningSentMailsSQL() string {
	return `
		SELECT md.personne_id AS pid, substr(m.recu_le, 1, 10) AS j
		FROM message m JOIN canal c ON c.id=m.canal_id
		JOIN message_destinataire md ON md.message_id=m.id
		WHERE c.type='conversation_mail' AND m.recu_le >= ?
		  AND COALESCE(m.emetteur, CASE WHEN m.de_titulaire=1 THEN 'titulaire' ELSE 'autrui' END) = 'titulaire'
		  AND md.personne_id IS NOT NULL AND md.personne_id <> ? AND md.` + addressedRoles + ` AND ` + unsealedMessageCondition("m")
}

// learningSentChatsSQL counts the owner's sent one-to-one chats by member, sealed messages excluded (#695).
func learningSentChatsSQL() string {
	return `
		SELECT cm.personne_id AS pid, substr(m.recu_le, 1, 10) AS j
		FROM message m JOIN canal c ON c.id=m.canal_id
		JOIN canal_membre cm ON cm.canal_id=c.id AND cm.parti_le IS NULL
		WHERE c.type='chat_1a1' AND m.recu_le >= ?
		  AND COALESCE(m.emetteur, CASE WHEN m.de_titulaire=1 THEN 'titulaire' ELSE 'autrui' END) = 'titulaire'
		  AND cm.personne_id IS NOT NULL AND cm.personne_id <> ? AND ` + unsealedMessageCondition("m")
}

// learningPreflightRecipientsSQL reads the recipients of the recent pre-flights, sealed targets excluded
// (#695): their counts must not feed the signals.
func learningPreflightRecipientsSQL() string {
	return "SELECT destinataires FROM preflight WHERE cree_le >= ? AND " + unsealedPreflightCondition("preflight")
}

// learningPersonStylesSQL reads the open per-person style rows, sealed scopes excluded (#695).
func learningPersonStylesSQL() string {
	return "SELECT id, personne_id, statut FROM style_titulaire WHERE valide_au IS NULL AND personne_id IS NOT NULL AND " +
		unsealedStyleCondition("style_titulaire") + " ORDER BY id"
}

// learningPeopleRowsSQL reads the human person rows, sealed persons excluded (#695): their signals are
// nobody's business once sealed.
func learningPeopleRowsSQL() string {
	return "SELECT id, slug, nom FROM personne WHERE nature='humain' AND est_titulaire=0 AND archive_le IS NULL " +
		"AND id NOT IN (" + sealedPersonIDsSQL + ") ORDER BY id"
}

// learningFreeTopicsSQL reads the free-topic pre-flight subjects, sealed targets excluded (#695).
func learningFreeTopicsSQL() string {
	return "SELECT sujet_texte, substr(cree_le, 1, 10) AS jour FROM preflight WHERE sujet_id IS NULL AND cree_le >= ? AND " +
		unsealedPreflightCondition("preflight")
}

// learningCasesSQL reads the open cases with their last activity, sealed-only cases excluded (#695).
func learningCasesSQL() string {
	return `
		SELECT d.id, d.titre, d.etat, d.echeance, d.ouvert_le, d.cree_le,
		       (SELECT MAX(recu_le) FROM message WHERE dossier_id=d.id) AS dernier_msg,
		       (SELECT MAX(le) FROM journal WHERE dossier_id=d.id) AS dernier_journal
		FROM dossier d WHERE d.etat NOT IN ('clos','abandonne') AND ` + unsealedCaseCondition("d") + ` ORDER BY d.id`
}

// learningPeopleOnConn is `_donnees_personnes`.
func learningPeopleOnConn(ctx context.Context, c *sql.Conn, sinceISO string) ([]core.LearningPerson, error) {
	titulaireRow, err := oneRow(ctx, c, "SELECT id FROM personne WHERE est_titulaire=1 ORDER BY id LIMIT 1")
	if err != nil {
		return nil, err
	}
	titulaireID := int64(-1)
	if titulaireRow != nil {
		titulaireID = mustInt(titulaireRow, "id")
	}
	received := map[int64]int{}
	sent := map[int64]int{}
	days := map[int64]map[string]bool{}
	addDays := func(pid int64, day string) {
		if days[pid] == nil {
			days[pid] = map[string]bool{}
		}
		if day != "" {
			days[pid][day] = true
		}
	}
	// Received messages from other people on the four conversation types.
	rows, err := rowMap(ctx, c, learningReceivedSQL(), sinceISO, titulaireID)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		pid, _ := mapInt(row, "pid")
		received[pid]++
		addDays(pid, rowString(row, "j"))
	}
	// Sent mails: the recipients of the owner's conversation_mail messages.
	rows, err = rowMap(ctx, c, learningSentMailsSQL(), sinceISO, titulaireID)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		pid, _ := mapInt(row, "pid")
		sent[pid]++
		addDays(pid, rowString(row, "j"))
	}
	// Sent one-to-one chats: the other member of the owner's chat_1a1 messages.
	rows, err = rowMap(ctx, c, learningSentChatsSQL(), sinceISO, titulaireID)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		pid, _ := mapInt(row, "pid")
		sent[pid]++
		addDays(pid, rowString(row, "j"))
	}
	// Pre-flights: one count per recipient named in each recent pre-flight.
	preflights := map[int64]int{}
	rows, err = rowMap(ctx, c, learningPreflightRecipientsSQL(), sinceISO)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		text := rowString(row, "destinataires")
		if text == "" {
			continue
		}
		var dests []struct {
			PersonID *int64 `json:"personne_id"`
		}
		if err := json.Unmarshal([]byte(text), &dests); err != nil {
			continue
		}
		for _, dest := range dests {
			if dest.PersonID != nil && *dest.PersonID != 0 && *dest.PersonID != titulaireID {
				preflights[*dest.PersonID]++
			}
		}
	}
	trusts := map[int64]string{}
	rows, err = rowMap(ctx, c, "SELECT personne_id, niveau FROM confiance WHERE valide_au IS NULL")
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		if pid, ok := mapInt(row, "personne_id"); ok {
			trusts[pid] = rowString(row, "niveau")
		}
	}
	factCounts := map[int64]int{}
	assumedFacts := map[int64][]string{}
	rows, err = rowMap(ctx, c, "SELECT personne_id, attribut, source FROM fait_personne WHERE valide_au IS NULL ORDER BY attribut")
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		pid, _ := mapInt(row, "personne_id")
		factCounts[pid]++
		source := rowString(row, "source")
		if source == "suppose" || source == "deduit" {
			assumedFacts[pid] = append(assumedFacts[pid], rowString(row, "attribut"))
		}
	}
	validatedStyles := map[int64]bool{}
	proposedStyles := map[int64][]int64{}
	rows, err = rowMap(ctx, c, learningPersonStylesSQL())
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		pid, _ := mapInt(row, "personne_id")
		switch rowString(row, "statut") {
		case core.StyleStatusValidated:
			validatedStyles[pid] = true
		case core.StyleStatusProposed:
			proposedStyles[pid] = append(proposedStyles[pid], mustInt(row, "id"))
		}
	}
	peopleRows, err := rowMap(ctx, c, learningPeopleRowsSQL())
	if err != nil {
		return nil, err
	}
	people := []core.LearningPerson{}
	for _, row := range peopleRows {
		pid := mustInt(row, "id")
		messages := received[pid] + sent[pid]
		pfCount := preflights[pid]
		if messages == 0 && pfCount == 0 {
			continue
		}
		styleStatus := core.StyleValidationNone
		if validatedStyles[pid] {
			styleStatus = core.StyleStatusValidated
		} else if len(proposedStyles[pid]) > 0 {
			styleStatus = core.StyleStatusProposed
		}
		var trust *string
		if value, ok := trusts[pid]; ok {
			trust = &value
		}
		assumed := assumedFacts[pid]
		if assumed == nil {
			assumed = []string{}
		}
		styleIDs := proposedStyles[pid]
		if styleIDs == nil {
			styleIDs = []int64{}
		}
		people = append(people, core.LearningPerson{
			ID: pid, Slug: rowString(row, "slug"), Name: rowString(row, "nom"),
			Messages: messages, Preflights: pfCount, Days: len(days[pid]),
			Trust: trust, FactCount: factCounts[pid], AssumedFacts: assumed,
			StyleStatus: styleStatus, StyleIDs: styleIDs,
		})
	}
	return people, nil
}

// learningTopicsOnConn is `_donnees_sujets`: the free-topic pre-flights and the known topics.
func learningTopicsOnConn(ctx context.Context, c *sql.Conn, sinceISO string) ([]core.LearningFreeTopic, []string, error) {
	rows, err := rowMap(ctx, c, learningFreeTopicsSQL(), sinceISO)
	if err != nil {
		return nil, nil, err
	}
	items := make([]core.LearningFreeTopic, 0, len(rows))
	for _, row := range rows {
		items = append(items, core.LearningFreeTopic{Text: rowString(row, "sujet_texte"), Day: rowString(row, "jour")})
	}
	knownRows, err := rowMap(ctx, c, "SELECT slug, libelle FROM sujet")
	if err != nil {
		return nil, nil, err
	}
	known := []string{}
	for _, row := range knownRows {
		if slug := rowString(row, "slug"); slug != "" {
			known = append(known, slug)
		}
		if label := rowString(row, "libelle"); label != "" {
			known = append(known, label)
		}
	}
	return items, known, nil
}

// learningCasesOnConn is `_donnees_dossiers`.
func learningCasesOnConn(ctx context.Context, c *sql.Conn) ([]core.LearningCase, error) {
	rows, err := rowMap(ctx, c, learningCasesSQL())
	if err != nil {
		return nil, err
	}
	cases := make([]core.LearningCase, 0, len(rows))
	for _, row := range rows {
		last := ""
		for _, key := range []string{"dernier_msg", "dernier_journal", "ouvert_le", "cree_le"} {
			if value := rowString(row, key); value > last {
				last = value
			}
		}
		cases = append(cases, core.LearningCase{
			ID: mustInt(row, "id"), Title: rowString(row, "titre"), State: rowString(row, "etat"),
			Deadline: rowString(row, "echeance"), LastActivity: last,
		})
	}
	return cases, nil
}
