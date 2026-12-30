//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

// Nil options fall back to the configured defaults handed in here, then to the built-in ones.
type LearningSignalOptions struct {
	NowISO            string
	WindowDays        *int
	Limit             *int // nil reads the default cap, 0 selects all
	Family            string
	IncludeMasked     bool
	DefaultWindowDays int
	DefaultCap        int
	IntervalDays      int
	EmbeddingModel    string
	Location          *time.Location
	Translator        *core.Translator
}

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

func (d *DB) LearningSignals(ctx context.Context, opts LearningSignalOptions) (LearningSignalsResult, error) {
	if err := checkLearningFamily(opts.Family); err != nil {
		return LearningSignalsResult{}, err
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
		var err error
		if signals, err = d.learningDetectOnConn(ctx, c, opts, nowISO, sinceISO, windowDays, tr); err != nil {
			return err
		}
		if err = learningTrackingOnConn(ctx, c, trackingByKey); err != nil {
			return err
		}
		lastMaintenance, err = learningMaintenanceCursorOnConn(ctx, c)
		return err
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

func (d *DB) learningDetectOnConn(ctx context.Context, c *sql.Conn, opts LearningSignalOptions,
	nowISO, sinceISO string, windowDays int, tr *core.Translator) ([]core.LearningSignal, error) {
	var signals []core.LearningSignal
	people, err := learningPeopleOnConn(ctx, c, sinceISO)
	if err != nil {
		return nil, err
	}
	signals = append(signals, core.DetectLearningPeople(people, windowDays,
		core.LearningPersonMessageThreshold, core.LearningPersonPreflightThreshold, tr)...)
	freeTopics, knownTopics, err := learningTopicsOnConn(ctx, c, sinceISO)
	if err != nil {
		return nil, err
	}
	signals = append(signals, core.DetectLearningTopics(freeTopics, knownTopics, windowDays,
		core.LearningTopicPreflightThreshold, core.LearningTopicDayThreshold, tr)...)
	cases, err := learningCasesOnConn(ctx, c)
	if err != nil {
		return nil, err
	}
	signals = append(signals, core.DetectLearningCases(cases, nowISO, core.LearningCaseInactiveDays, tr)...)
	candidates, err := d.learningMandateCandidatesOnConn(ctx, c, nowISO)
	if err != nil {
		return nil, err
	}
	signals = append(signals, core.DetectLearningMandates(candidates, core.LearningMandateValidations, tr)...)
	ruleSignals, err := learningRuleSignalsOnConn(ctx, c, nowISO, opts.EmbeddingModel, opts.Location, tr)
	if err != nil {
		return nil, err
	}
	signals = append(signals, ruleSignals...)
	return signals, nil
}

func learningTrackingOnConn(ctx context.Context, c *sql.Conn,
	trackingByKey map[string]core.LearningSignalTracking) error {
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
	return nil
}

func learningMaintenanceCursorOnConn(ctx context.Context, c *sql.Conn) (string, error) {
	lastRow, err := oneRow(ctx, c,
		"SELECT valeur FROM curseur WHERE systeme='apprentissage' AND compte_id=0 AND cle='"+"dernier_entre"+"tien'")
	if err != nil {
		return "", err
	}
	if lastRow == nil {
		return "", nil
	}
	return rowString(lastRow, "valeur"), nil
}

func checkLearningFamily(family string) error {
	if family == "" || containsString(core.LearningFamilies, family) {
		return nil
	}
	return fmt.Errorf("%w: %s", ErrUnknownLearningFamily, family)
}

func nonNilSignals(signals []core.LearningSignal) []core.LearningSignal {
	if signals == nil {
		return []core.LearningSignal{}
	}
	return signals
}
