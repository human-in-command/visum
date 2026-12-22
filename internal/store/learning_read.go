// Reading the learning signals (ported from `evaluer` and `cmd_signaux` of
// `assistant/services_apprentissage.py`): `learning signals`, strictly read-only — marking a pass,
// snoozing or ignoring are the writes of a later unit.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

// LearningSignalOptions is the read of `learning signals`. NowISO is the injected now; the window,
// cap and maintenance interval fall back to the configured defaults handed in here (the router reads
// the configuration), then to the built-in defaults.
type LearningSignalOptions struct {
	NowISO            string
	WindowDays        *int // the `--window` argument
	Limit             *int // the `--limit` argument; nil reads the default cap, 0 selects all
	Family            string
	IncludeMasked     bool
	DefaultWindowDays int
	DefaultCap        int
	IntervalDays      int
	EmbeddingModel    string
	Location          *time.Location
	Translator        *core.Translator
}

// LearningSignalsResult is the answer of `learning signals`.
type LearningSignalsResult struct {
	Due                  bool                  `json:"due"`
	LastMaintenanceLocal *string               `json:"last_maintenance_local"`
	IntervalDays         int                   `json:"interval_days"`
	WindowDays           int                   `json:"window_days"`
	Cap                  int                   `json:"cap"`
	ActiveTotal          int                   `json:"active_total"`
	MaskedTotal          int                   `json:"total_masked"`
	ByFamily             map[string]int        `json:"by_family"`
	Signals              []core.LearningSignal `json:"signals"`
}

func learningResolvedWindow(opts LearningSignalOptions) int {
	if opts.WindowDays != nil {
		return *opts.WindowDays
	}
	if opts.DefaultWindowDays != 0 {
		return opts.DefaultWindowDays
	}
	return core.LearningWindowDays
}

func learningResolvedCap(opts LearningSignalOptions) int {
	if opts.Limit != nil {
		return *opts.Limit
	}
	if opts.DefaultCap != 0 {
		return opts.DefaultCap
	}
	return core.LearningDefaultCap
}

func learningResolvedInterval(opts LearningSignalOptions) int {
	if opts.IntervalDays != 0 {
		return opts.IntervalDays
	}
	return core.LearningMaintenanceIntervalDays
}

// LearningSignals is `learning signals` (cmd_signaux).
func (d *DB) LearningSignals(ctx context.Context, opts LearningSignalOptions) (LearningSignalsResult, error) {
	if opts.Family != "" {
		found := false
		for _, family := range core.LearningFamilies {
			if family == opts.Family {
				found = true
			}
		}
		if !found {
			return LearningSignalsResult{}, fmt.Errorf("%w: %s", ErrUnknownLearningFamily, opts.Family)
		}
	}
	nowISO := opts.NowISO
	if nowISO == "" {
		nowISO = d.nowISO()
	}
	tr := ruleTranslator(opts.Translator)
	windowDays := learningResolvedWindow(opts)
	cap := learningResolvedCap(opts)
	intervalDays := learningResolvedInterval(opts)
	now, err := core.ParseUTC(nowISO)
	if err != nil {
		return LearningSignalsResult{}, fmt.Errorf("read the current instant for the learning signals: %w", err)
	}
	sinceISO := core.ToUTCISO(now.AddDate(0, 0, -windowDays))
	var signals []core.LearningSignal
	var lastMaintenance string
	trackingByKey := map[string]core.LearningSignalTracking{}
	err = d.readConn(ctx, func(c *sql.Conn) error {
		people, err := learningPeopleOnConn(ctx, c, sinceISO)
		if err != nil {
			return err
		}
		signals = append(signals, core.DetectLearningPeople(people, windowDays,
			core.LearningPersonMessageThreshold, core.LearningPersonPreflightThreshold, tr)...)
		freeTopics, knownTopics, err := learningTopicsOnConn(ctx, c, sinceISO)
		if err != nil {
			return err
		}
		signals = append(signals, core.DetectLearningTopics(freeTopics, knownTopics, windowDays,
			core.LearningTopicPreflightThreshold, core.LearningTopicDayThreshold, tr)...)
		cases, err := learningCasesOnConn(ctx, c)
		if err != nil {
			return err
		}
		signals = append(signals, core.DetectLearningCases(cases, nowISO, core.LearningCaseInactiveDays, tr)...)
		candidates, err := d.learningMandateCandidatesOnConn(ctx, c, nowISO)
		if err != nil {
			return err
		}
		signals = append(signals, core.DetectLearningMandates(candidates, core.LearningMandateValidations, tr)...)
		ruleSignals, err := learningRuleSignalsOnConn(ctx, c, nowISO, opts.EmbeddingModel, opts.Location, tr)
		if err != nil {
			return err
		}
		signals = append(signals, ruleSignals...)
		trackingRows, err := rowMap(ctx, c, "SELECT cle, etat, jusqu_a, raison, emis_le FROM signal_apprentissage")
		if err != nil {
			return err
		}
		for _, row := range trackingRows {
			trackingByKey[rowString(row, "cle")] = core.LearningSignalTracking{
				State: rowString(row, "etat"), Until: textPtr(row, "jusqu_a"),
				Reason: textPtr(row, "raison"), IssuedAt: textPtr(row, "emis_le"),
			}
		}
		lastRow, err := oneRow(ctx, c,
			"SELECT valeur FROM curseur WHERE systeme='apprentissage' AND compte_id=0 AND cle='"+"dernier_entre"+"tien'")
		if err != nil {
			return err
		}
		if lastRow != nil {
			lastMaintenance = rowString(lastRow, "valeur")
		}
		return nil
	})
	if err != nil {
		return LearningSignalsResult{}, err
	}
	selection := core.SelectLearningSignals(signals, trackingByKey, nowISO, cap, opts.Family, opts.IncludeMasked)
	return LearningSignalsResult{
		Due:                  len(selection.Active) > 0 && core.LearningMaintenanceDue(lastMaintenance, nowISO, intervalDays),
		LastMaintenanceLocal: localPtr(lastMaintenance, opts.Location),
		IntervalDays:         intervalDays, WindowDays: windowDays, Cap: cap,
		ActiveTotal: len(selection.Active), MaskedTotal: len(selection.Masked),
		ByFamily: selection.ByFamily, Signals: nonNilSignals(selection.Selection),
	}, nil
}

func nonNilSignals(signals []core.LearningSignal) []core.LearningSignal {
	if signals == nil {
		return []core.LearningSignal{}
	}
	return signals
}
