//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/human-in-command/visum/internal/core"
)

// Sealed messages are excluded (#695).
func learningReceivedSQL() string {
	return `
		SELECT m.auteur_personne_id AS pid, substr(m.recu_le, 1, 10) AS j
		FROM message m JOIN canal c ON c.id=m.canal_id
		WHERE c.type IN ('conversation_mail','chat_1a1','chat_groupe','canal_equipe')
		  AND m.recu_le >= ? AND m.auteur_personne_id IS NOT NULL AND m.auteur_personne_id <> ?
		  AND COALESCE(m.emetteur,'autrui') = 'autrui' AND ` + unsealedMessageCondition("m")
}

// Sealed messages are excluded (#695).
func learningSentMailsSQL() string {
	return `
		WITH sent(id) AS MATERIALIZED (
			SELECT m.id FROM message m
			WHERE m.de_titulaire=1 AND m.recu_le >= ? AND (m.emetteur IS NULL OR +m.emetteur='titulaire')
			UNION ALL
			SELECT m.id FROM message m
			WHERE m.emetteur='titulaire' AND COALESCE(m.de_titulaire,0)<>1 AND m.recu_le >= ?
		)
		SELECT md.personne_id AS pid, substr(m.recu_le, 1, 10) AS j
		FROM sent CROSS JOIN message m ON m.id=sent.id
		CROSS JOIN canal c ON c.id=m.canal_id
		CROSS JOIN message_destinataire md ON md.message_id=m.id
		WHERE c.type='conversation_mail'
		  AND md.personne_id IS NOT NULL AND md.personne_id <> ? AND md.` + addressedRoles + ` AND ` + unsealedMessageCondition("m")
}

// Sealed messages are excluded (#695).
func learningSentChatsSQL() string {
	return `
		SELECT cm.personne_id AS pid, substr(m.recu_le, 1, 10) AS j
		FROM message m JOIN canal c ON c.id=m.canal_id
		JOIN canal_membre cm ON cm.canal_id=c.id AND cm.parti_le IS NULL
		WHERE c.type='chat_1a1' AND m.recu_le >= ?
		  AND COALESCE(m.emetteur, CASE WHEN m.de_titulaire=1 THEN 'titulaire' ELSE 'autrui' END) = 'titulaire'
		  AND cm.personne_id IS NOT NULL AND cm.personne_id <> ? AND ` + unsealedMessageCondition("m")
}

// Sealed targets are excluded: their counts must not feed the signals (#695).
func learningPreflightRecipientsSQL() string {
	return "SELECT destinataires FROM preflight WHERE cree_le >= ? AND " + unsealedPreflightCondition("preflight")
}

// Sealed scopes are excluded (#695).
func learningPersonStylesSQL() string {
	return "SELECT id, personne_id, statut FROM style_titulaire WHERE valide_au IS NULL AND personne_id IS NOT NULL AND " +
		unsealedStyleCondition("style_titulaire") + " ORDER BY id"
}

// Sealed persons are excluded: their signals are nobody's business (#695).
func learningPeopleRowsSQL() string {
	return "SELECT id, slug, nom FROM personne WHERE nature='humain' AND est_titulaire=0 AND archive_le IS NULL " +
		"AND id NOT IN (" + sealedPersonIDsSQL + ") ORDER BY id"
}

// Sealed targets are excluded (#695).
func learningFreeTopicsSQL() string {
	return "SELECT sujet_texte, substr(cree_le, 1, 10) AS jour FROM preflight WHERE sujet_id IS NULL AND cree_le >= ? AND " +
		unsealedPreflightCondition("preflight")
}

// Sealed-only cases are excluded (#695).
func learningCasesSQL() string {
	return `
		SELECT d.id, d.titre, d.etat, d.echeance, d.ouvert_le, d.cree_le,
		       (SELECT MAX(recu_le) FROM message WHERE dossier_id=d.id) AS dernier_msg,
		       (SELECT MAX(le) FROM journal WHERE dossier_id=d.id) AS dernier_journal
		FROM dossier d WHERE d.etat NOT IN ('clos','abandonne') AND ` + unsealedCaseCondition("d") + ` ORDER BY d.id`
}

func learningPeopleOnConn(ctx context.Context, c *sql.Conn, sinceISO string) ([]core.LearningPerson, error) {
	titulaireID, err := learningOwnerIDOnConn(ctx, c)
	if err != nil {
		return nil, err
	}
	activity, err := learningActivityOnConn(ctx, c, sinceISO, titulaireID)
	if err != nil {
		return nil, err
	}
	preflights, err := learningPreflightCountsOnConn(ctx, c, sinceISO, titulaireID)
	if err != nil {
		return nil, err
	}
	trusts, err := learningTrustsOnConn(ctx, c)
	if err != nil {
		return nil, err
	}
	factCounts, assumedFacts, err := learningFactsOnConn(ctx, c)
	if err != nil {
		return nil, err
	}
	validatedStyles, proposedStyles, err := learningStylesOnConn(ctx, c)
	if err != nil {
		return nil, err
	}
	signals := learningPeopleSignals{
		activity: activity, preflights: preflights, trusts: trusts, factCounts: factCounts,
		assumedFacts: assumedFacts, validatedStyles: validatedStyles, proposedStyles: proposedStyles,
	}
	peopleRows, err := rowMap(ctx, c, learningPeopleRowsSQL())
	if err != nil {
		return nil, err
	}
	people := []core.LearningPerson{}
	for _, row := range peopleRows {
		if person, ok := signals.personOf(row); ok {
			people = append(people, person)
		}
	}
	return people, nil
}

func learningOwnerIDOnConn(ctx context.Context, c *sql.Conn) (int64, error) {
	titulaireRow, err := oneRow(ctx, c, "SELECT id FROM personne WHERE est_titulaire=1 ORDER BY id LIMIT 1")
	if err != nil {
		return 0, err
	}
	if titulaireRow == nil {
		return -1, nil
	}
	return mustInt(titulaireRow, "id"), nil
}

type learningActivity struct {
	received map[int64]int
	sent     map[int64]int
	days     map[int64]map[string]bool
}

func (a learningActivity) scanSource(ctx context.Context, c *sql.Conn, counts map[int64]int,
	query string, args ...any) (err error) {
	rows, err := c.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer func() {
		if cerr := rows.Close(); cerr != nil {
			err = errors.Join(err, cerr)
		}
	}()
	for rows.Next() {
		var pid int64
		var day sql.NullString
		if err := rows.Scan(&pid, &day); err != nil {
			return err
		}
		counts[pid]++
		if a.days[pid] == nil {
			a.days[pid] = map[string]bool{}
		}
		if day.Valid && day.String != "" {
			a.days[pid][day.String] = true
		}
	}
	return rows.Err()
}

func learningActivityOnConn(ctx context.Context, c *sql.Conn, sinceISO string, titulaireID int64) (learningActivity, error) {
	activity := learningActivity{received: map[int64]int{}, sent: map[int64]int{}, days: map[int64]map[string]bool{}}
	sources := []struct {
		query  string
		counts map[int64]int
		args   []any
	}{
		{learningReceivedSQL(), activity.received, []any{sinceISO, titulaireID}},
		{learningSentMailsSQL(), activity.sent, []any{sinceISO, sinceISO, titulaireID}},
		{learningSentChatsSQL(), activity.sent, []any{sinceISO, titulaireID}},
	}
	for _, source := range sources {
		if err := activity.scanSource(ctx, c, source.counts, source.query, source.args...); err != nil {
			return learningActivity{}, err
		}
	}
	return activity, nil
}

func learningPreflightCountsOnConn(ctx context.Context, c *sql.Conn, sinceISO string, titulaireID int64) (map[int64]int, error) {
	preflights := map[int64]int{}
	rows, err := rowMap(ctx, c, learningPreflightRecipientsSQL(), sinceISO)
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
	return preflights, nil
}

func learningTrustsOnConn(ctx context.Context, c *sql.Conn) (map[int64]string, error) {
	trusts := map[int64]string{}
	rows, err := rowMap(ctx, c, "SELECT personne_id, niveau FROM confiance WHERE valide_au IS NULL")
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		if pid, ok := mapInt(row, "personne_id"); ok {
			trusts[pid] = rowString(row, "niveau")
		}
	}
	return trusts, nil
}

func learningFactsOnConn(ctx context.Context, c *sql.Conn) (factCounts map[int64]int, assumedFacts map[int64][]string, err error) {
	factCounts = map[int64]int{}
	assumedFacts = map[int64][]string{}
	rows, err := rowMap(ctx, c, "SELECT personne_id, attribut, source FROM fait_personne WHERE valide_au IS NULL ORDER BY attribut")
	if err != nil {
		return nil, nil, err
	}
	for _, row := range rows {
		pid, _ := mapInt(row, "personne_id")
		factCounts[pid]++
		source := rowString(row, "source")
		if source == "suppose" || source == "deduit" {
			assumedFacts[pid] = append(assumedFacts[pid], rowString(row, "attribut"))
		}
	}
	return factCounts, assumedFacts, nil
}

func learningStylesOnConn(ctx context.Context, c *sql.Conn) (validated map[int64]bool, proposed map[int64][]int64, err error) {
	validated = map[int64]bool{}
	proposed = map[int64][]int64{}
	rows, err := rowMap(ctx, c, learningPersonStylesSQL())
	if err != nil {
		return nil, nil, err
	}
	for _, row := range rows {
		pid, _ := mapInt(row, "personne_id")
		switch rowString(row, "statut") {
		case core.StyleStatusValidated:
			validated[pid] = true
		case core.StyleStatusProposed:
			proposed[pid] = append(proposed[pid], mustInt(row, "id"))
		}
	}
	return validated, proposed, nil
}

type learningPeopleSignals struct {
	activity        learningActivity
	preflights      map[int64]int
	trusts          map[int64]string
	factCounts      map[int64]int
	assumedFacts    map[int64][]string
	validatedStyles map[int64]bool
	proposedStyles  map[int64][]int64
}

func (s learningPeopleSignals) personOf(row map[string]any) (core.LearningPerson, bool) {
	pid := mustInt(row, "id")
	messages := s.activity.received[pid] + s.activity.sent[pid]
	pfCount := s.preflights[pid]
	if messages == 0 && pfCount == 0 {
		return core.LearningPerson{}, false
	}
	styleStatus := core.StyleValidationNone
	if s.validatedStyles[pid] {
		styleStatus = core.StyleStatusValidated
	} else if len(s.proposedStyles[pid]) > 0 {
		styleStatus = core.StyleStatusProposed
	}
	var trust *string
	if value, ok := s.trusts[pid]; ok {
		trust = &value
	}
	assumed := s.assumedFacts[pid]
	if assumed == nil {
		assumed = []string{}
	}
	styleIDs := s.proposedStyles[pid]
	if styleIDs == nil {
		styleIDs = []int64{}
	}
	return core.LearningPerson{
		ID: pid, Slug: rowString(row, "slug"), Name: rowString(row, "nom"),
		Messages: messages, Preflights: pfCount, Days: len(s.activity.days[pid]),
		Trust: trust, FactCount: s.factCounts[pid], AssumedFacts: assumed,
		StyleStatus: styleStatus, StyleIDs: styleIDs,
	}, true
}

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
