package store

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/human-in-command/visum/internal/core"
)

func (d *DB) welcomeRulesAndPeople(ctx context.Context, opts WelcomeOptions, tr *core.Translator, result *WelcomeResult) error {
	var loaded []loadedRule
	err := d.readConn(ctx, func(c *sql.Conn) error {
		var err error
		loaded, err = loadRulesOnConn(ctx, c)
		return err
	})
	if err != nil {
		return fmt.Errorf("read the welcome rules: %w", err)
	}
	shown := core.WelcomeRules(storedRulesOf(loaded), opts.NowISO)
	byID := loadedRulesByID(loaded)
	entries := make([]loadedRule, 0, len(shown))
	for _, rule := range shown {
		if entry, ok := byID[rule.ID]; ok {
			entries = append(entries, entry)
		}
	}
	lines := ruleLinesOf(entries, loaded, opts.Location, tr)
	result.Rules = lines
	for _, line := range lines {
		if line.ToSort {
			result.RulesToSort++
		}
	}
	people, count, err := d.keyPeople(ctx, opts, tr)
	if err != nil {
		return err
	}
	result.KeyPeople = people
	result.KeyPeopleCount = count
	return nil
}

func keyPeopleSQL() string { //nolint:misspell // SQL schema names shared with Python
	return `WITH open_cases AS (
  SELECT dp.personne_id, COUNT(*) AS n
  FROM dossier_personne dp JOIN dossier d ON d.id=dp.dossier_id
  WHERE d.etat NOT IN ('clos','abandonne')
  GROUP BY dp.personne_id
), to_reply AS (
  SELECT +auteur_personne_id AS personne_id, COUNT(*) AS n
  FROM message
  WHERE statut='a_repondre' AND +auteur_personne_id IS NOT NULL
  GROUP BY +auteur_personne_id
), journal_last AS (
  SELECT personne_id, MAX(le) AS le FROM (
    SELECT personne_id, le FROM journal WHERE personne_id IS NOT NULL AND type='interaction'
    UNION ALL SELECT jp.personne_id, j.le FROM journal_personne jp JOIN journal j ON j.id=jp.journal_id
  ) GROUP BY personne_id
), recent_int AS (
  SELECT personne_id, MAX(le) AS le FROM (
    SELECT personne_id, le FROM journal_last WHERE le>=?
    UNION ALL SELECT m.auteur_personne_id, m.recu_le FROM canal c CROSS JOIN message m ON m.canal_id=c.id
      WHERE m.recu_le>=? AND m.auteur_personne_id IS NOT NULL
        AND COALESCE(m.emetteur,'') NOT IN ('assistant','assistant_presume')
  ) GROUP BY personne_id
), candidates AS (
  SELECT personne_id FROM open_cases
  UNION SELECT personne_id FROM to_reply
  UNION SELECT personne_id FROM recent_int
), ranked AS (
  SELECT p.id AS personne_id, p.slug, p.nom,
    COALESCE(oc.n, 0) AS dossiers_ouverts,
    COALESCE(tr.n, 0) AS a_repondre,
    COALESCE(ri.le, (SELECT MAX(le) FROM (
      SELECT jl.le AS le
      UNION ALL SELECT MAX(recu_le) FROM message
        WHERE auteur_personne_id=p.id AND ` + lastInteractionMessageFilter + `
    ))) AS derniere_interaction
  FROM candidates cand
  JOIN personne p ON p.id=cand.personne_id
  LEFT JOIN open_cases oc ON oc.personne_id=p.id
  LEFT JOIN to_reply tr ON tr.personne_id=p.id
  LEFT JOIN recent_int ri ON ri.personne_id=p.id
  LEFT JOIN journal_last jl ON jl.personne_id=p.id
  WHERE p.archive_le IS NULL AND p.nom IS NOT NULL AND p.est_titulaire<>1 AND p.scelle_le IS NULL
  ORDER BY dossiers_ouverts DESC, a_repondre DESC, derniere_interaction DESC, p.id ASC
  LIMIT ?
)
SELECT r.personne_id, r.slug, r.nom,
  (SELECT valeur FROM fait_personne f WHERE f.personne_id=r.personne_id AND f.attribut='fonction' AND f.valide_au IS NULL) AS fonction,
  (SELECT valeur FROM fait_personne f WHERE f.personne_id=r.personne_id AND f.attribut='organisation' AND f.valide_au IS NULL) AS organisation,
  (SELECT niveau FROM confiance c WHERE c.personne_id=r.personne_id AND c.valide_au IS NULL) AS confiance,
  r.dossiers_ouverts, r.a_repondre, r.derniere_interaction
FROM ranked r
ORDER BY r.dossiers_ouverts DESC, r.a_repondre DESC, r.derniere_interaction DESC, r.personne_id ASC`
}

func (d *DB) keyPeople(ctx context.Context, opts WelcomeOptions, tr *core.Translator) ([]WelcomeKeyPerson, int, error) {
	now, err := core.ParseUTC(opts.NowISO)
	if err != nil {
		return nil, 0, err
	}
	since := core.ToUTCISO(now.AddDate(0, 0, -14))
	var rows []map[string]any
	err = d.readConn(ctx, func(c *sql.Conn) error {
		var err error
		rows, err = rowMap(ctx, c, keyPeopleSQL(), since, since, 15)
		return err
	})
	if err != nil {
		return nil, 0, fmt.Errorf("read the key people: %w", err)
	}
	out := make([]WelcomeKeyPerson, 0, len(rows))
	ids := make([]int64, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, mustInt(row, "personne_id"))
	}
	history := map[int64]map[string]string{}
	if !opts.Short {
		history, err = d.PersonHistoryMarkers(ctx, ids, []string{"fonction", "organisation"}) //nolint:misspell // stored fact attributes, shared with Python
		if err != nil {
			return nil, 0, err
		}
	}
	hidden := map[int64]bool{}
	err = d.readConn(ctx, func(c *sql.Conn) error {
		var err error
		hidden, err = d.hiddenTrustOnConn(ctx, c)
		return err
	})
	if err != nil {
		return nil, 0, err
	}
	for _, row := range rows {
		trust := rowString(row, "confiance")
		if trust == "" && !hidden[mustInt(row, "personne_id")] {
			trust = "a_qualifier" //nolint:misspell // stored trust level, shared with Python
		}
		person := WelcomeKeyPerson{
			Name: textPtr(row, "nom"), Slug: textPtr(row, "slug"),
			Function: textPtr(row, "fonction"), Organization: textPtr(row, "organisation"),
			Trust: trust, OpenCases: mustInt(row, "dossiers_ouverts"), ToReply: mustInt(row, "a_repondre"),
			LastInteraction: localPtr(rowString(row, "derniere_interaction"), opts.Location),
		}
		if !opts.Short {
			if markers, ok := history[mustInt(row, "personne_id")]; ok {
				person.History = markers
			}
		}
		out = append(out, person)
	}
	return out, len(rows), nil
}

func (d *DB) welcomeLearning(ctx context.Context, opts WelcomeOptions, tr *core.Translator, result *WelcomeResult) (core.LearningProactiveBlock, error) {
	signals, err := d.LearningSignals(ctx, LearningSignalOptions{
		NowISO: opts.NowISO, WindowDays: opts.LearningWindow, Limit: opts.LearningLimit,
		DefaultWindowDays: opts.LearningWindowDays, DefaultCap: opts.LearningCap,
		IntervalDays: opts.LearningIntervalDays, EmbeddingModel: opts.EmbeddingModel,
		Location: opts.Location, Translator: tr,
	})
	if err != nil {
		return core.LearningProactiveBlock{}, err
	}
	lastISO, err := d.learningLastMaintenance(ctx)
	if err != nil {
		return core.LearningProactiveBlock{}, err
	}
	result.LearningLastISO = lastISO
	interval := signals.IntervalDays
	selection := core.LearningSelection{
		Active:    make([]core.LearningSignal, signals.ActiveTotal),
		Masked:    make([]core.LearningSignal, signals.MaskedTotal),
		Selection: signals.Signals,
		ByFamily:  signals.ByFamily,
	}
	block := core.LearningProactiveBlockFor(selection, lastISO, signals.LastMaintenanceLocal, opts.NowISO, interval, tr)
	if opts.Short {
		block.Signals = nil
	}
	return block, nil
}

// "" when never done.
func (d *DB) learningLastMaintenance(ctx context.Context) (string, error) {
	var value string
	err := d.readConn(ctx, func(c *sql.Conn) error {
		row, err := oneRow(ctx, c,
			"SELECT valeur FROM curseur WHERE systeme='apprentissage' AND compte_id=0 AND cle='"+"dernier_entre"+"tien'")
		if err != nil {
			return err
		}
		if row != nil {
			value = rowString(row, "valeur")
		}
		return nil
	})
	if err != nil {
		return "", fmt.Errorf("read the last learning maintenance: %w", err)
	}
	return value, nil
}
