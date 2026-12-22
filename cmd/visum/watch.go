// The native `visum watch` command (from `cmd_veiller` in `services_collecte.py`): the portable polling daemon. It
// runs one `collect` pass per round, a full one every `--interval` seconds and, with `--with-teams`, a Teams one every
// `--teams-interval` seconds in between, applies the stored settings before each, and isolates the failure of one
// round from the next. Each pass is the one `collect` runs (collect.go); the loop only schedules them.
package main

import (
	"context"
	"errors"
	"io"
	"math"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/core"
)

// watchSleepStep is the longest sleep between two checks of the stop flag.
const watchSleepStep = 500 * time.Millisecond

// watchIdle is the pause of a round that did nothing while the next one is already due.
const watchIdle = 50 * time.Millisecond

// watchDecl declares `watch [--interval S] [--with-teams] [--teams-interval S] [--turns N]` and the options of collect.
func watchDecl() verbDecl {
	// Everything but --teams.
	filters := withHelp(collectDecl().decl.options[1:], map[string]string{"--shadow": "arg.ombre", "--force": "arg.watch.force"})
	options := []optDecl{
		{flag: "--interval", dest: "intervalle", kind: optText, convert: floatArg, help: "arg.veiller.intervalle"},                   //nolint:misspell // internal dest name
		{flag: "--with-teams", dest: "avec_teams", kind: optFlag, help: "arg.veiller.avec-teams"},                                    //nolint:misspell // internal dest name
		{flag: "--teams-interval", dest: "intervalle_teams", kind: optText, convert: floatArg, help: "arg.veiller.intervalle-teams"}, //nolint:misspell // internal dest name
		{flag: "--turns", dest: "tours", kind: optInt, help: "arg.veiller.tours"},                                                    //nolint:misspell // internal dest name
	}
	return verbDecl{
		internal: "veiller", //nolint:misspell // internal command name, translated at the boundary
		decl:     commandDecl{options: append(options, filters...)},
		native:   watchVerb,
	}
}

// floatArg is the `type=float` of the reference parser: the text stands when it reads as a number.
func floatArg(text string) (string, error) {
	if _, err := strconv.ParseFloat(strings.TrimSpace(text), 64); err != nil {
		return "", errors.New("invalid float value: " + core.PythonRepr(text))
	}
	return text, nil
}

// watchSeconds is a duration option in seconds, `fallback` when it did not stand; never negative.
func watchSeconds(v *leafValues, dest string, fallback float64) float64 {
	text := strings.TrimSpace(v.text(dest))
	if text == "" {
		return fallback
	}
	seconds, err := strconv.ParseFloat(text, 64)
	if err != nil || math.IsNaN(seconds) || seconds < 0 {
		return 0
	}
	return seconds
}

// watchLoop is one watch: its options, its schedule and what it has counted.
type watchLoop struct {
	native    nativeRead
	v         *leafValues
	internal  string
	interval  float64
	teamsEach float64
	withTeams bool
	maxTurns  int64
	turns     int
	failures  int
	last      core.Value
	warnings  []string
}

// watchVerb answers `watch` (`cmd_veiller`).
func watchVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	w := &watchLoop{native: native, v: v, internal: internal, interval: watchSeconds(v, "intervalle", 300),
		teamsEach: watchSeconds(v, "intervalle_teams", 60), withTeams: v.flag("avec_teams"), last: core.NullValue()} //nolint:misspell // internal dest names
	w.maxTurns, _ = v.intValue("tours") //nolint:misspell // internal dest name
	if err := checkWatchStartup(context.Background(), native); err != nil {
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(signals)
	var caught atomic.Int64
	go func() {
		select {
		case sig := <-signals:
			if number, ok := sig.(syscall.Signal); ok {
				caught.Store(int64(number))
			}
			stop()
		case <-ctx.Done():
		}
	}()
	w.run(ctx)
	signalName := core.NullValue()
	if number := caught.Load(); number != 0 {
		signalName = core.IntValue(number)
	}
	data := objectOf(
		fld("tours", core.IntValue(int64(w.turns))),      //nolint:misspell // internal key, translated at the boundary
		fld("erreurs", core.IntValue(int64(w.failures))), //nolint:misspell // internal key, translated at the boundary
		fld("intervalle_s", core.FloatValue(w.interval)), //nolint:misspell // internal key, translated at the boundary
		fld("avec_teams", core.BoolValue(w.withTeams)),   //nolint:misspell // internal key, translated at the boundary
		fld("arret_signal", signalName),                  //nolint:misspell // internal key, translated at the boundary
		fld("dernier", w.last),                           //nolint:misspell // internal key, translated at the boundary
	)
	return succeed(w.native, internal, data, w.warnings, wantJSON, stdout, stderr)
}

// checkWatchStartup validates configuration and the active startup connector as `config.charger()` does before
// starting the watch loop.
func checkWatchStartup(ctx context.Context, native nativeRead) error {
	spaces, err := readSpacesOrConfigError(native.conf)
	if err != nil {
		return err
	}
	trial, _, err := native.db.Setting(ctx, demoMarkerKey)
	if err != nil {
		return err
	}
	if trial == "1" {
		return nil
	}
	premier := activeSystemOf(native.conf)
	if len(spaces.Accounts) > 0 {
		premier = spaces.Accounts[0].Provider
	}
	if core.IsBuiltInConnector(premier) {
		return nil
	}
	registry, err := newConnectorRegistry(native.rt.tr, false)
	if err != nil {
		return err
	}
	_, err = openConnector(native.db, registry, premier, nil, connectors.Environment{
		Config: native.conf, Clock: collectClock{}, Translator: native.rt.tr,
	})
	return err
}

// pass is the call of one round: the options of the watch, the stored settings laid over the configuration.
func (w *watchLoop) pass(teams bool) *collectCall {
	return &collectCall{native: w.native, v: w.v, internal: w.internal, capture: &collectCapture{},
		teams: teams, force: w.v.flag("force"), dryRun: w.v.flag("a_sec")} //nolint:misspell // internal dest name
}

// run schedules the rounds until a stop, or the number of turns asked.
func (w *watchLoop) run(ctx context.Context) {
	var nextFull, nextTeams time.Time
	for ctx.Err() == nil {
		now := time.Now()
		didTurn := false
		switch {
		case !now.Before(nextFull):
			w.turns++
			didTurn = true
			w.round(ctx, false)
			nextFull = time.Now().Add(seconds(w.interval))
		case w.withTeams && !now.Before(nextTeams):
			w.turns++
			didTurn = true
			w.round(ctx, true)
			nextTeams = time.Now().Add(seconds(w.teamsEach))
		}
		if (w.maxTurns > 0 && int64(w.turns) >= w.maxTurns) || ctx.Err() != nil {
			return
		}
		next := nextFull
		if w.withTeams && nextTeams.Before(next) {
			next = nextTeams
		}
		wait := time.Until(next)
		if !didTurn && wait <= 0 {
			wait = watchIdle
		}
		sleepUntilStop(ctx, wait)
	}
}

// seconds is a number of seconds as a duration, capped so that a huge interval never overflows.
func seconds(n float64) time.Duration {
	if n > float64(math.MaxInt64/int64(time.Second)) {
		return time.Duration(math.MaxInt64)
	}
	return time.Duration(n * float64(time.Second))
}

// sleepUntilStop sleeps in short steps and wakes at once when the watch is stopped.
func sleepUntilStop(ctx context.Context, wait time.Duration) {
	deadline := time.Now().Add(wait)
	for ctx.Err() == nil {
		left := time.Until(deadline)
		if left <= 0 {
			return
		}
		select {
		case <-ctx.Done():
		case <-time.After(min(watchSleepStep, left)):
		}
	}
}

// round runs one pass; its failure is counted and said, never fatal to the watch.
func (w *watchLoop) round(ctx context.Context, teams bool) {
	key := "msg.services_collecte.watch_full_failed"
	if teams {
		key = "msg.services_collecte.watch_teams_failed"
	}
	err := w.refresh(ctx)
	call := w.pass(teams)
	if err == nil {
		call.runPass(ctx)
		w.warnings = append(w.warnings, call.warnings...)
		err = call.capture.err
	}
	if err != nil {
		w.failures++
		message := core.TruncateRunesPrefix(err.Error(), 250)
		w.last = objectOf(fld("fait", core.BoolValue(false)), fld("erreur", core.StringValue(message))) //nolint:misspell // internal keys, translated at the boundary
		w.warnings = append(w.warnings, w.native.rt.tr.T(key, core.StringParam("erreur", message)))     //nolint:misspell // internal param name
		return
	}
	w.last = call.capture.data
}

// refresh lays the stored settings over the configuration again (`services_reglages.appliquer`) and takes the time of
// the round.
func (w *watchLoop) refresh(ctx context.Context) error {
	conf, err := effectiveConf(ctx, w.native.db, w.native.rt)
	if err != nil {
		return err
	}
	w.native.conf = conf
	w.native.now = time.Now()
	return nil
}
