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

func (d *DB) keyPeople(ctx context.Context, opts WelcomeOptions, tr *core.Translator) ([]WelcomeKeyPerson, int, error) {
	now, err := core.ParseUTC(opts.NowISO)
	if err != nil {
		return nil, 0, err
	}
	since := core.ToUTCISO(now.AddDate(0, 0, -14))
	var rows []map[string]any
	err = d.readConn(ctx, func(c *sql.Conn) error {
		var err error
		rows, err = rowMap(ctx, c, `SELECT * FROM v_index WHERE nom IS NOT NULL AND (dossiers_ouverts>0 OR a_repondre>0
        OR derniere_interaction>=?) AND personne_id NOT IN (SELECT id FROM personne WHERE est_titulaire=1 OR scelle_le IS NOT NULL) ORDER BY dossiers_ouverts DESC, a_repondre DESC,
        derniere_interaction DESC LIMIT ?`, since, 15)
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
