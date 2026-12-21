// The on-demand source reads of the agenda commands (ported from `lire_a_la_demande`,
// `trouver_evenement`, `_agendas`, `_compte_demande` and the `--read-source` branch of
// `cmd_lister` of `assistant/services_agenda.py`, issue #485): one event and its day reread
// read-only at the account of the event, or a whole window reread before the listing. A source
// that reads no calendar is refused, or the local row of the event is used and said possibly stale.

package main

import (
	"context"
	"errors"
	"io"
	"slices"
	"strings"

	"github.com/human-in-command/visum/internal/connectors/demo"
	"github.com/human-in-command/visum/internal/connectors/gmail"
	"github.com/human-in-command/visum/internal/connectors/imap"
	"github.com/human-in-command/visum/internal/connectors/m365"
	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// agendaSource is the system and the account a source read goes through (`source` of the
// reference, without the team-channel choice): Native false says that system opens no account that reads a calendar.
type agendaSource struct {
	System  string
	Account *core.Compte
	Native  bool
}

// agendaSourceAccountOf resolves the account a source read of `system` goes through, from the
// stored slug and provider of the account when one is stored.
func agendaSourceAccountOf(ctx context.Context, native nativeRead, system, slug, provider string,
) (agendaSource, error) {
	spaces, err := core.ReadSpaces(native.conf)
	if err != nil {
		return agendaSource{System: system}, &core.AppError{Code: "config_invalide", Reason: err.Error()} //nolint:misspell // internal error code
	}
	if system == "" {
		system = activeSystemOf(native.conf)
	}
	trial, _, err := native.db.Setting(ctx, demoMarkerKey)
	if err != nil {
		return agendaSource{System: system}, err
	}
	switch {
	case trial == "1" && system == demo.Name:
		choice, chooseErr := core.ChooseSource(spaces.Accounts, system, slug, provider, demo.Name, native.rt.tr)
		if chooseErr != nil {
			return agendaSource{System: system}, chooseErr
		}
		return agendaSource{System: system, Account: choice.Account, Native: true}, nil
	case trial != "1" && (system == imap.Name || system == gmail.Name || system == m365.Name):
		choice, chooseErr := core.ChooseSource(spaces.Accounts, system, slug, provider,
			activeSystemOf(native.conf), native.rt.tr)
		if chooseErr != nil {
			return agendaSource{System: system}, chooseErr
		}
		return agendaSource{System: system, Account: choice.Account, Native: true}, nil
	case trial != "1" && slices.Contains(routedConnectors, system):
		account := core.AccountFor(spaces.Accounts, system, slug)
		return agendaSource{System: system, Account: account, Native: account != nil}, nil
	default:
		return agendaSource{System: system, Native: false}, nil
	}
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
func agendaRereadEventAtSource(ctx context.Context, native nativeRead, v *leafValues, internal string,
	ref string, ligne *core.AgendaEvent, wantJSON bool, stdout, stderr io.Writer) ([]string, int, bool) {
	source, err := agendaSourceAccount(ctx, native, ligne)
	if err != nil {
		return nil, failUsage(native, internal, err.Error(), wantJSON, stdout, stderr), true
	}
	if !source.Native {
		return agendaSourceUnreadable(ctx, native, internal, source.System,
			"lire_evenement", ligne, wantJSON, stdout, stderr) //nolint:misspell // catalogue key
	}
	conn, err := openNamedConnector(native, source.System, source.Account)
	if err != nil {
		return nil, failUsage(native, internal, err.Error(), wantJSON, stdout, stderr), true
	}
	reader, ok := conn.(core.ConnectorCalendarRead)
	if !ok {
		return agendaRereadFailure(native, internal, agendaCalendarRefusal(native, conn), ligne,
			"msg.services_agenda.event_read_failed", wantJSON, stdout, stderr) //nolint:misspell // internal message key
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

// agendaSourceUnreadable answers a read at the source of a system that reads no calendar: the refusal of a system no
// connector answers to, or else the ability it lacks. With a local row the event is used and said possibly stale.
func agendaSourceUnreadable(ctx context.Context, native nativeRead, internal, system, ability string,
	ligne *core.AgendaEvent, wantJSON bool, stdout, stderr io.Writer) ([]string, int, bool) {
	trial, _, err := native.db.Setting(ctx, demoMarkerKey)
	if err != nil {
		return nil, failUsage(native, internal, err.Error(), wantJSON, stdout, stderr), true
	}
	if system == "" {
		system = activeSystemOf(native.conf)
	}
	if err := unusableConnector(native, system, trial == "1"); err != nil {
		return nil, writeAppFailure(native, internal, err, wantJSON, stdout, stderr), true
	}
	missing := core.CalendarCapabilityMissing(system, ability, native.rt.tr)
	if ligne == nil {
		return nil, writeAppFailure(native, internal, missing, wantJSON, stdout, stderr), true
	}
	warning := native.rt.tr.T("msg.services_agenda.stale_row_used", //nolint:misspell // internal message key and param name
		core.StringParam("detail", missing.Error()))
	return []string{warning}, 0, false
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

// agendaReadSourceWindow is the `--read-source` branch of `cmd_lister`: the window is reread
// read-only at the account the filters keep (the default account without a filter) and stored
// silently, with its warning. The second answer is the exit code already written when the third
// says the call was answered.
func agendaReadSourceWindow(ctx context.Context, native nativeRead, v *leafValues, internal string,
	start, end string, wantJSON bool, stdout, stderr io.Writer) ([]string, int, bool) {
	source, code, done := agendaAccountOfArgs(ctx, native, v, internal, wantJSON, stdout, stderr)
	if done {
		return nil, code, true
	}
	if !source.Native {
		return agendaSourceUnreadable(ctx, native, internal, source.System,
			"lire_agenda", nil, wantJSON, stdout, stderr) //nolint:misspell // catalogue key
	}
	conn, err := openNamedConnector(native, source.System, source.Account)
	if err != nil {
		return nil, failUsage(native, internal, err.Error(), wantJSON, stdout, stderr), true
	}
	reader, ok := conn.(core.ConnectorCalendarRead)
	if !ok {
		return nil, agendaExternalFailure(native, internal, agendaCalendarRefusal(native, conn),
			"msg.services_agenda.calendar_read_failed", wantJSON, stdout, stderr), true //nolint:misspell // internal message key
	}
	events, truncated, err := reader.ReadCalendar(ctx, core.TimeSpan{Start: start, End: end},
		agendaCalendars(conn, source.Account, native))
	if err != nil {
		return nil, agendaExternalFailure(native, internal, err,
			"msg.services_agenda.calendar_read_failed", wantJSON, stdout, stderr), true //nolint:misspell // internal message key
	}
	var warnings []string
	if len(events) > 0 {
		n, err := agendaImportOnDemand(ctx, native, events, source.System, source.Account)
		if err != nil {
			return nil, writeAppFailure(native, internal, err, wantJSON, stdout, stderr), true
		}
		trunc := ""
		if truncated {
			trunc = native.rt.tr.T("msg.services_agenda.window_truncated")
		}
		warnings = append(warnings, native.rt.tr.T("msg.services_agenda.window_read", //nolint:misspell // internal message key
			core.IntParam("n", int64(n)), core.StringParam("truncated", trunc)))
	}
	return warnings, 0, false
}

// agendaAccountOfArgs is `_compte_demande` with `compte_de_objet`: the account the CLI filters
// keep and its system, the default account without a filter. Several matching accounts are
// refused with `reference_ambigue`.
func agendaAccountOfArgs(ctx context.Context, native nativeRead, v *leafValues, internal string,
	wantJSON bool, stdout, stderr io.Writer) (agendaSource, int, bool) {
	filter := core.AccountFilter{
		Space: v.text("espace"), Category: v.text("categorie"), //nolint:misspell // internal dest names
		Account: v.text("compte"), Tool: v.text("outil"), Connector: v.text("connecteur"), //nolint:misspell // internal dest names
	}
	demande := strings.TrimSpace(v.text("compte")) //nolint:misspell // internal dest name
	if demande == "" {
		demande = strings.TrimSpace(v.text("connecteur")) //nolint:misspell // internal dest name
	}
	if demande == "" {
		source, err := agendaSourceAccountOf(ctx, native, "", "", "")
		if err != nil {
			return agendaSource{}, failUsage(native, internal, err.Error(), wantJSON, stdout, stderr), true
		}
		return source, 0, false
	}
	spaces, err := core.ReadSpaces(native.conf)
	if err != nil {
		return agendaSource{}, failUsage(native, internal, err.Error(), wantJSON, stdout, stderr), true
	}
	bySlug := map[string]core.Espace{}
	for _, space := range spaces.Spaces {
		bySlug[space.Slug] = space
	}
	filtered := core.FilterAccounts(spaces.Accounts, bySlug, filter, false)
	if len(filtered) > 1 {
		slugs := make([]string, 0, len(filtered))
		for _, entry := range filtered {
			slugs = append(slugs, entry.Slug)
		}
		reason := native.rt.tr.T("msg.connecteurs.several_accounts_match", //nolint:misspell // internal message key
			core.StringParam("accounts", strings.Join(slugs, ", ")))
		return agendaSource{}, failCode(native, internal, "reference_ambigue", reason, //nolint:misspell // internal error code
			wantJSON, stdout, stderr), true
	}
	slug, provider := "", ""
	system := demande
	if len(filtered) == 1 {
		slug, provider, system = filtered[0].Slug, filtered[0].Provider, filtered[0].Provider
	}
	source, err := agendaSourceAccountOf(ctx, native, system, slug, provider)
	if err != nil {
		return agendaSource{}, failUsage(native, internal, err.Error(), wantJSON, stdout, stderr), true
	}
	return source, 0, false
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

// agendaExternalFailure is the `ErreurExterne` of a failed on-demand read: the sentence of its
// message key, with the detail, carrying the code and the retry delay of the connector error.
func agendaExternalFailure(native nativeRead, internal string, err error, key string,
	wantJSON bool, stdout, stderr io.Writer) int {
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
	return writeAppFailure(native, internal, failure, wantJSON, stdout, stderr)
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
// options, at most 62 days, reread read-only at the account the filters keep and stored silently.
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
