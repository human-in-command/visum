// The on-demand source reads of the agenda commands (ported from `lire_a_la_demande`,
// `trouver_evenement`, `_agendas`, `_compte_demande` and the `--read-source` branch of
// `cmd_lister` of `assistant/services_agenda.py`, issue #485): one event and its day reread
// read-only at the account of the event, or a whole window reread before the listing. Unknown,
// trial-locked, or non-calendar connectors are refused natively.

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

// agendaSource is the system and the account a source read goes through (`source` of the reference).
type agendaSource struct {
	System  string
	Account *core.Compte
}

// agendaSourceAccountOf resolves the account a source read of `system` goes through, from the
// stored slug and provider of the account when one is stored.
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

// agendaSourceAccount resolves the account a source read of `ligne` goes through: the system of
// its channel, its own account id or the channel's, or the default account without either.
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

// agendaCalendars is `_agendas`: the agendas a connector that filters them reads, "*" when none is
// chosen.
func agendaCalendars(conn core.ConnectorRead, account *core.Compte, native nativeRead) string {
	if !conn.Capabilities().CalendarFilter || account == nil {
		return ""
	}
	if account.Agendas != "" {
		return account.Agendas
	}
	return gmailCalendars(native.conf)
}

// agendaRereadEventAtSource is `lire_a_la_demande` under `trouver_evenement`: the event `ref` AND
// the events of its day, reread read-only at the account of `ligne` and stored silently. The
// second answer is the exit code already written when the third says the call was answered.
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

// agendaRereadFailure is a failed on-demand reread: the whole call fails when no local row stands,
// otherwise the row is used and said possibly stale.
func agendaRereadFailure(native nativeRead, internal string, err error, ligne *core.AgendaEvent,
	key string, wantJSON bool, stdout, stderr io.Writer) ([]string, int, bool) {
	if ligne == nil {
		return nil, agendaExternalFailure(native, internal, err, key, wantJSON, stdout, stderr), true
	}
	warning := native.rt.tr.T("msg.services_agenda.stale_row_used", //nolint:misspell // internal message key and param name
		core.StringParam("detail", agendaExternalReason(native, err, key)))
	return []string{warning}, 0, false
}

// agendaDayNeighbours is the day of the reread events, read together with them: the conflicts are
// evaluated on the day whole.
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

// agendaReadSourceWindow is the `--read-source` branch of `cmd_lister`: the window is reread read-only at every
// account the filters keep that reads a calendar (#646) and stored silently, each account's events under it, with
// one warning per account. The second answer is the exit code already written when the third says the call was
// answered.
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
	var reads core.AccountReads
	var refusal error
	var warnings []string
	for _, source := range sources {
		name := source.System
		if source.Account != nil {
			name = source.Account.Slug
		}
		conn, err := openTrialConnector(ctx, native, source.System, source.Account)
		if err != nil {
			reads.Fail(name, err)
			continue
		}
		reader, ok := conn.(core.ConnectorCalendarRead)
		if !ok {
			if refusal == nil {
				refusal = agendaCalendarRefusal(native, conn)
			}
			continue
		}
		events, truncated, err := reader.ReadCalendar(ctx, core.TimeSpan{Start: start, End: end},
			agendaCalendars(conn, source.Account, native))
		if err != nil {
			reads.Fail(name, agendaExternalError(native, err,
				"msg.services_agenda.calendar_read_failed")) //nolint:misspell // internal message key
			continue
		}
		reads.Succeed()
		n := 0
		if len(events) > 0 {
			if n, err = agendaImportOnDemand(ctx, native, events, source.System, source.Account); err != nil {
				return nil, writeAppFailure(native, internal, err, wantJSON, stdout, stderr), true
			}
		}
		trunc := ""
		if truncated {
			trunc = native.rt.tr.T("msg.services_agenda.window_truncated")
		}
		switch {
		case len(sources) > 1:
			warnings = append(warnings, native.rt.tr.T("msg.services_agenda.window_read_account", //nolint:misspell // internal message key
				core.StringParam("account", name), core.IntParam("n", int64(n)), core.StringParam("truncated", trunc)))
		case len(events) > 0:
			warnings = append(warnings, native.rt.tr.T("msg.services_agenda.window_read", //nolint:misspell // internal message key
				core.IntParam("n", int64(n)), core.StringParam("truncated", trunc)))
		}
	}
	if reads.NoneCapable() && refusal != nil {
		return nil, writeAppFailure(native, internal, refusal, wantJSON, stdout, stderr), true
	}
	if err := reads.Failure(native.rt.tr); err != nil {
		return nil, writeAppFailure(native, internal, err, wantJSON, stdout, stderr), true
	}
	return append(warnings, accountReadWarnings(native, reads)...), 0, false
}

// agendaSourcesOfArgs is the accounts a window reread visits. `--account` and `--connector` name one account, read
// as `_compte_demande` with `compte_de_objet` did; otherwise every active account the other filters keep (#646).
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

// agendaCalendarRefusal is `registre.capacite` of the reference: the connector does not read
// events on demand.
func agendaCalendarRefusal(native nativeRead, conn core.ConnectorRead) error {
	tr := native.rt.tr
	return &core.AppError{Code: "externe", //nolint:misspell // internal error code
		Reason: tr.T("msg.registre.capability_missing", //nolint:misspell // internal message key and param names
			core.StringParam("connector", conn.Capabilities().Label),
			core.StringParam("capability", tr.T("label.capacite.defaut")))} //nolint:misspell // internal message key
}

// agendaExternalReason is the reason of the `ErreurExterne` of a failed on-demand read: the
// sentence of its message key, with the detail of the connector error.
func agendaExternalReason(native nativeRead, err error, key string) string {
	detail := err.Error()
	var cerr *core.ConnectorError
	if errors.As(err, &cerr) {
		detail = cerr.Reason
	}
	return native.rt.tr.T(key, core.StringParam("detail", detail))
}

// agendaExternalError is the `ErreurExterne` of a failed on-demand read: the sentence of its
// message key, with the detail, carrying the code and the retry delay of the connector error.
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

// agendaExternalFailure writes agendaExternalError.
func agendaExternalFailure(native nativeRead, internal string, err error, key string,
	wantJSON bool, stdout, stderr io.Writer) int {
	return writeAppFailure(native, internal, agendaExternalError(native, err, key), wantJSON, stdout, stderr)
}

// agendaImportOnDemand is `importer_depuis_connecteur` behind a source read: the events are stored
// silently, and the answer is how many were stored.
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

// readSourceMaxDays is the widest window an on-demand source read may cover (62 days at most).
const readSourceMaxDays = 62

// agendaDecisionsEventOnDemand is the on-demand reread of `agenda decisions --event` under
// `trouver_evenement`: the local row of `ref`, reread at its source when it is absent or stale
// (`a_relire`), read-only. The listing that follows resolves the reference again, as Python does.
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

// agendaReadSourceWindowOf is the `--read-source` branch under `agenda list`: the window of the
// options, at most 62 days, reread read-only at the accounts the filters keep and stored silently.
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
