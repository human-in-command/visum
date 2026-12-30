// The on-demand reads of the agenda commands are read-only at the source (#485).

package main

import (
	"context"
	"errors"
	"io"
	"strings"

	"github.com/human-in-command/visum/internal/connectors/demo"
	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

type agendaSource struct {
	System  string
	Account *core.Compte
}

func agendaSourceAccountOf(ctx context.Context, native nativeRead, system, slug, provider string,
) (agendaSource, error) {
	spaces, err := readSpacesOrConfigError(native.conf)
	if err != nil {
		return agendaSource{}, err
	}
	trial, _, err := native.db.Setting(ctx, demoMarkerKey)
	if err != nil {
		return agendaSource{}, err
	}
	defaultSystem := activeSystemOf(native.conf)
	if trial == "1" {
		defaultSystem = demo.Name
	}
	if system == "" {
		system = defaultSystem
	}
	choice, chooseErr := core.ChooseSource(spaces.Accounts, system, slug, provider, defaultSystem, native.rt.tr)
	if chooseErr != nil {
		return agendaSource{}, chooseErr
	}
	return agendaSource{System: choice.Provider, Account: choice.Account}, nil
}

func agendaSourceAccount(ctx context.Context, native nativeRead,
	ligne *core.AgendaEvent) (agendaSource, error) {
	system, slug, provider := "", "", ""
	if ligne != nil {
		if ligne.AccountID != nil {
			var found bool
			var err error
			slug, provider, found, err = native.db.AccountOfID(ctx, *ligne.AccountID)
			if err != nil || !found {
				return agendaSource{}, err
			}
		}
		if ligne.ChannelID != nil {
			channel, err := native.db.PreflightChannelOf(ctx, *ligne.ChannelID)
			if err != nil {
				return agendaSource{}, err
			}
			if channel != nil {
				system = channel.System
				if slug == "" && channel.AccountID != nil {
					slug, provider, _, err = native.db.AccountOfID(ctx, *channel.AccountID)
					if err != nil {
						return agendaSource{}, err
					}
				}
			}
		}
	}
	return agendaSourceAccountOf(ctx, native, system, slug, provider)
}

// "*" means no calendar is chosen.
func agendaCalendars(conn core.ConnectorRead, account *core.Compte, native nativeRead) string {
	if !conn.Capabilities().CalendarFilter || account == nil {
		return ""
	}
	return core.CalendarsOf(*account, gmailCalendars(native.conf))
}

func agendaRereadEventAtSource(ctx context.Context, native nativeRead, _ *leafValues, internal string,
	ref string, ligne *core.AgendaEvent, wantJSON bool, stdout, stderr io.Writer) ([]string, int, bool) {
	source, err := agendaSourceAccount(ctx, native, ligne)
	if err != nil {
		return nil, writeAppFailure(native, internal, err, wantJSON, stdout, stderr), true
	}
	conn, err := openTrialConnector(ctx, native, source.System, source.Account)
	if err != nil {
		return nil, writeAppFailure(native, internal, err, wantJSON, stdout, stderr), true
	}
	reader, ok := conn.(core.ConnectorCalendarRead)
	if !ok {
		refusal := agendaCalendarRefusal(native, conn)
		if ligne == nil {
			return nil, writeAppFailure(native, internal, refusal, wantJSON, stdout, stderr), true
		}
		warning := native.rt.tr.T("msg.services_agenda.stale_row_used", //nolint:misspell // internal message key and param name
			core.StringParam("detail", refusal.Error()))
		return []string{warning}, 0, false
	}
	lookup := strings.TrimSpace(ref)
	if ligne != nil {
		lookup = ligne.Ref
	}
	cal := agendaCalendars(conn, source.Account, native)
	evs, err := reader.ReadEvent(ctx, lookup, cal)
	if err != nil {
		return agendaRereadFailure(native, internal, err, ligne,
			"msg.services_agenda.event_read_failed", wantJSON, stdout, stderr) //nolint:misspell // internal message key
	}
	if len(evs) == 0 {
		return nil, 0, false
	}
	tous, err := agendaDayNeighbours(ctx, native, reader, cal, evs)
	if err != nil {
		return agendaRereadFailure(native, internal, err, ligne,
			"msg.services_agenda.event_read_failed", wantJSON, stdout, stderr) //nolint:misspell // internal message key
	}
	n, err := agendaImportOnDemand(ctx, native, tous, source.System, source.Account)
	if err != nil {
		return nil, writeAppFailure(native, internal, err, wantJSON, stdout, stderr), true
	}
	return []string{native.rt.tr.T("msg.services_agenda.event_read_on_demand", //nolint:misspell // internal message key
		core.IntParam("n", int64(n)))}, 0, false
}

// A failed reread is swallowed when a local row stands: the row is used and said possibly stale.
func agendaRereadFailure(native nativeRead, internal string, err error, ligne *core.AgendaEvent,
	key string, wantJSON bool, stdout, stderr io.Writer) ([]string, int, bool) {
	if ligne == nil {
		return nil, agendaExternalFailure(native, internal, err, key, wantJSON, stdout, stderr), true
	}
	warning := native.rt.tr.T("msg.services_agenda.stale_row_used", //nolint:misspell // internal message key and param name
		core.StringParam("detail", agendaExternalReason(native, err, key)))
	return []string{warning}, 0, false
}

// The whole day is reread with the events: conflicts are evaluated on the day whole.
func agendaDayNeighbours(ctx context.Context, native nativeRead, reader core.ConnectorCalendarRead,
	cal string, evs []core.SourceEvent) ([]core.SourceEvent, error) {
	tous := append([]core.SourceEvent(nil), evs...)
	seen := map[string]bool{}
	for _, ev := range evs {
		if ev.Start == "" || seen[ev.Start] {
			continue
		}
		seen[ev.Start] = true
		start, end, err := core.DayWindowOf(ev.Start, native.rt.loc)
		if err != nil {
			return nil, err
		}
		neighbours, _, err := reader.ReadCalendar(ctx, core.TimeSpan{Start: start, End: end}, cal)
		if err != nil {
			return nil, err
		}
		tous = append(tous, neighbours...)
	}
	return tous, nil
}

type agendaWindowRead struct {
	reads    core.AccountReads
	refusal  error
	warnings []string
}

func (window *agendaWindowRead) readSource(ctx context.Context, native nativeRead, source agendaSource,
	span core.TimeSpan, several bool) error {
	name := source.System
	if source.Account != nil {
		name = source.Account.Slug
	}
	conn, err := openTrialConnector(ctx, native, source.System, source.Account)
	if err != nil {
		window.reads.Fail(name, err)
		return nil
	}
	reader, ok := conn.(core.ConnectorCalendarRead)
	if !ok {
		if window.refusal == nil {
			window.refusal = agendaCalendarRefusal(native, conn)
		}
		return nil
	}
	events, truncated, err := reader.ReadCalendar(ctx, span,
		agendaCalendars(conn, source.Account, native))
	if err != nil {
		window.reads.Fail(name, agendaExternalError(native, err,
			"msg.services_agenda.calendar_read_failed")) //nolint:misspell // internal message key
		return nil
	}
	window.reads.Succeed()
	n := 0
	if len(events) > 0 {
		if n, err = agendaImportOnDemand(ctx, native, events, source.System, source.Account); err != nil {
			return err
		}
	}
	trunc := ""
	if truncated {
		trunc = native.rt.tr.T("msg.services_agenda.window_truncated")
	}
	switch {
	case several:
		window.warnings = append(window.warnings, native.rt.tr.T("msg.services_agenda.window_read_account", //nolint:misspell // internal message key
			core.StringParam("account", name), core.IntParam("n", int64(n)), core.StringParam("truncated", trunc)))
	case len(events) > 0:
		window.warnings = append(window.warnings, native.rt.tr.T("msg.services_agenda.window_read", //nolint:misspell // internal message key
			core.IntParam("n", int64(n)), core.StringParam("truncated", trunc)))
	}
	return nil
}

func agendaReadSourceWindow(ctx context.Context, native nativeRead, v *leafValues, internal string,
	start, end string, wantJSON bool, stdout, stderr io.Writer) ([]string, int, bool) {
	sources, err := agendaSourcesOfArgs(ctx, native, v)
	if err != nil {
		return nil, writeAppFailure(native, internal, err, wantJSON, stdout, stderr), true
	}
	// an account never collected has no row yet: its events would be stored without it
	spaces, err := readSpacesOrConfigError(native.conf)
	if err != nil {
		return nil, writeAppFailure(native, internal, err, wantJSON, stdout, stderr), true
	}
	if _, err := native.db.SyncSpaceAccounts(ctx, spaces); err != nil {
		return nil, writeAppFailure(native, internal, err, wantJSON, stdout, stderr), true
	}
	var window agendaWindowRead
	for _, source := range sources {
		if err := window.readSource(ctx, native, source, core.TimeSpan{Start: start, End: end}, len(sources) > 1); err != nil {
			return nil, writeAppFailure(native, internal, err, wantJSON, stdout, stderr), true
		}
	}
	if window.reads.NoneCapable() && window.refusal != nil {
		return nil, writeAppFailure(native, internal, window.refusal, wantJSON, stdout, stderr), true
	}
	if err := window.reads.Failure(native.rt.tr); err != nil {
		return nil, writeAppFailure(native, internal, err, wantJSON, stdout, stderr), true
	}
	return append(window.warnings, accountReadWarnings(native, window.reads)...), 0, false
}

func agendaSourcesOfArgs(ctx context.Context, native nativeRead, v *leafValues) ([]agendaSource, error) {
	filter := core.AccountFilter{
		Space: v.text("espace"), Category: v.text("categorie"), //nolint:misspell // internal dest names
		Account: v.text("compte"), Tool: v.text("outil"), Connector: v.text("connecteur"), //nolint:misspell // internal dest names
	}
	targets, err := sourceReadTargets(ctx, native, filter)
	if err != nil {
		return nil, err
	}
	sources := make([]agendaSource, len(targets))
	for i, target := range targets {
		sources[i] = agendaSource{System: target.Provider, Account: target.Account}
	}
	if filter.Account == "" && filter.Connector == "" {
		return sources, nil
	}
	slug, provider := "", ""
	if account := targets[0].Account; account != nil {
		slug, provider = account.Slug, account.Provider
	}
	source, err := agendaSourceAccountOf(ctx, native, targets[0].Provider, slug, provider)
	if err != nil {
		return nil, err
	}
	return []agendaSource{source}, nil
}

func agendaCalendarRefusal(native nativeRead, conn core.ConnectorRead) error {
	return &core.AppError{
		Code:   core.CodeUnsupportedCapability,
		Reason: core.CapabilityMissingReason(conn.Capabilities().Label, "", native.rt.tr),
	}
}

func agendaExternalReason(native nativeRead, err error, key string) string {
	detail := err.Error()
	var cerr *core.ConnectorError
	if errors.As(err, &cerr) {
		detail = cerr.Reason
	}
	return native.rt.tr.T(key, core.StringParam("detail", detail))
}

func agendaExternalError(native nativeRead, err error, key string) error {
	failure := &core.AppError{Code: "externe", Reason: agendaExternalReason(native, err, key)} //nolint:misspell // internal error code
	var cerr *core.ConnectorError
	if errors.As(err, &cerr) {
		code := cerr.Code
		if code == "" {
			code = core.CodeExternal //nolint:misspell // internal error code
		}
		failure = &core.AppError{Code: code, Reason: agendaExternalReason(native, err, key),
			RetryAfter: cerr.RetryAfter}
	}
	return failure
}

func agendaExternalFailure(native nativeRead, internal string, err error, key string,
	wantJSON bool, stdout, stderr io.Writer) int {
	return writeAppFailure(native, internal, agendaExternalError(native, err, key), wantJSON, stdout, stderr)
}

func agendaImportOnDemand(ctx context.Context, native nativeRead, events []core.SourceEvent,
	system string, account *core.Compte) (int, error) {
	var accountID, spaceID *int64
	if account != nil {
		var err error
		accountID, spaceID, err = native.db.AccountRowBySlug(ctx, account.Slug)
		if err != nil {
			return 0, err
		}
	}
	opts := store.IngestOptions{
		System: system, AccountID: accountID, SpaceID: spaceID,
		Now:        nowISO(native),
		Location:   native.rt.loc,
		Translator: native.rt.tr,
	}
	result, err := native.db.ImportEventsOnDemand(ctx, events, opts, native.rt.loc)
	if err != nil {
		return 0, err
	}
	return result.Count, nil
}

const readSourceMaxDays = 62

func agendaDecisionsEventOnDemand(native nativeRead, v *leafValues, internal, ref string,
	ctx context.Context, wantJSON bool, stdout, stderr io.Writer) ([]string, int, bool) {
	ligne, err := native.db.AgendaEventLookup(ctx, ref)
	if err != nil {
		return nil, agendaFailure(native, internal, err, wantJSON, stdout, stderr), true
	}
	if !core.NeedsAgendaReread(ligne, nowISO(native), 0, 0, native.rt.loc) {
		return nil, 0, false
	}
	return agendaRereadEventAtSource(ctx, native, v, internal, ref, ligne, wantJSON, stdout, stderr)
}

func agendaReadSourceWindowOf(native nativeRead, v *leafValues, internal string,
	opts store.AgendaListOptions, wantJSON bool, stdout, stderr io.Writer) ([]string, int, bool) {
	start, end, err := store.AgendaWindowOf(opts)
	if err != nil {
		return nil, agendaFailure(native, internal, err, wantJSON, stdout, stderr), true
	}
	days, err := core.CalendarDaysBetween(start, end)
	if err != nil {
		return nil, failUsage(native, internal, err.Error(), wantJSON, stdout, stderr), true
	}
	if days > readSourceMaxDays {
		reason := native.rt.tr.T("msg.services_agenda.read_source_max") //nolint:misspell // internal message key
		return nil, failUsage(native, internal, reason, wantJSON, stdout, stderr), true
	}
	return agendaReadSourceWindow(context.Background(), native, v, internal, start, end,
		wantJSON, stdout, stderr)
}
