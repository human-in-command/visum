// lookup, validation and routing stay read-only: a call needing a remote read with no native reread here
// (m365, gmail) goes to Python before anything is written
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/human-in-command/visum/internal/connectors/caldav"
	"github.com/human-in-command/visum/internal/connectors/demo"
	"github.com/human-in-command/visum/internal/connectors/gmail"
	"github.com/human-in-command/visum/internal/connectors/m365"
	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

type agendaOpenPlan struct {
	operation      string
	answer         string
	event          *core.AgendaEvent
	fields         core.CalendarFields
	modifyFlags    *core.CalendarFields
	isMeeting      bool
	invitees       []core.CalendarInvitee
	inviteeDetails map[string]core.MailRecipientDetail
	partial        []core.MailRecipientDetail
	ownerDomains   []string
	outside        []core.CalendarInvitee
	provider       string
	accountCfg     *core.Compte
	spaces         core.SpaceAccounts
	needsReread    bool
	warnings       []string
	trialAccount   *core.ReachAccount
	trial          bool
}

type agendaOpenOutcome struct {
	channel  *store.PreflightChannelFull
	prepared core.AgendaOpenPrepared
	warnings []string
}

func planAgendaOpen(ctx context.Context, native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) (agendaOpenPlan, int, bool) {
	tr := native.rt.tr
	op := v.choice("operation")
	if !slices.Contains(core.CalendarOperations, op) {
		ops := make([]string, len(core.CalendarOperations))
		for i, o := range core.CalendarOperations {
			ops[i] = tr.Value(o)
		}
		return agendaOpenPlan{}, writeAppFailure(native, internal, &core.AppError{Reason: tr.T("msg.services_agenda.operation_required",
			core.StringParam("operations", strings.Join(ops, "|")))}, wantJSON, stdout, stderr), true
	}
	ans := v.choice("reponse") //nolint:misspell // internal dest name
	if op == core.CalendarReply && !slices.Contains(core.CalendarAnswers, ans) {
		answers := make([]string, len(core.CalendarAnswers))
		for i, a := range core.CalendarAnswers {
			answers[i] = tr.Value(a)
		}
		return agendaOpenPlan{}, writeAppFailure(native, internal, &core.AppError{Reason: tr.T("msg.services_agenda.reply_requires_answer",
			core.StringParam("answers", strings.Join(answers, "|")))}, wantJSON, stdout, stderr), true
	}
	if err := validateAgendaOperationOptions(v, op, tr); err != nil {
		return agendaOpenPlan{}, writeAppFailure(native, internal, err, wantJSON, stdout, stderr), true
	}
	plan := agendaOpenPlan{operation: op, answer: ans, isMeeting: op == core.CalendarMeeting}
	if op == core.CalendarMeeting {
		if err := resolveAgendaMeetingInvitees(ctx, native, v, &plan); err != nil {
			return agendaOpenPlan{}, writeAppFailure(native, internal, err, wantJSON, stdout, stderr), true
		}
	} else if op != core.CalendarCreate {
		if code, done := lookupAgendaEventNative(ctx, native, v, internal, &plan, wantJSON, stdout, stderr); done {
			return agendaOpenPlan{}, code, true
		}
	}
	if err := parseAgendaOpenFields(v, native, op, &plan); err != nil {
		return agendaOpenPlan{}, writeAppFailure(native, internal, err, wantJSON, stdout, stderr), true
	}
	if err := routeAgendaAccount(ctx, native, v, &plan); err != nil {
		return agendaOpenPlan{}, writeAppFailure(native, internal, err, wantJSON, stdout, stderr), true
	}
	return plan, 0, false
}

func validateAgendaOperationOptions(v *leafValues, op string, tr *core.Translator) error {
	hasInvite := len(v.all("invite")) > 0
	hasOptional := len(v.all("facultatif")) > 0 //nolint:misspell // internal dest name
	hasNoTeams := v.flag("sans_teams")
	if op != core.CalendarCreate && op != core.CalendarMeeting && (hasInvite || hasOptional || hasNoTeams) {
		return &core.AppError{Reason: tr.T("msg.services_agenda.invitee_options_meeting_only")}
	}
	if op == core.CalendarCreate || op == core.CalendarMeeting {
		if strings.TrimSpace(v.text("evenement")) != "" { //nolint:misspell // internal dest name
			return &core.AppError{Reason: tr.T("msg.services_agenda.no_event_for_new",
				core.StringParam("operation", tr.Value(op)))}
		}
		if op == core.CalendarCreate && (hasInvite || hasOptional) {
			return &core.AppError{Reason: tr.T("msg.services_agenda.create_no_invitee")}
		}
		if op == core.CalendarMeeting {
			if strings.TrimSpace(v.text("journee")) != "" { //nolint:misspell // internal dest name
				return &core.AppError{Reason: tr.T("msg.services_agenda.block_only_option_pf",
					core.StringParam("option", tr.Name(core.CategoryOptions, "--journee")))} //nolint:misspell // internal option key
			}
			if v.flag("prive") { //nolint:misspell // internal dest name
				return &core.AppError{Reason: tr.T("msg.services_agenda.block_only_option_pf",
					core.StringParam("option", tr.Name(core.CategoryOptions, "--prive")))} //nolint:misspell // internal option key
			}
		}
		return nil
	}
	if strings.TrimSpace(v.text("evenement")) == "" { //nolint:misspell // internal dest name
		return &core.AppError{Reason: tr.T("msg.services_agenda.event_required")}
	}
	return nil
}

func resolveAgendaMeetingInvitees(ctx context.Context, native nativeRead, v *leafValues, plan *agendaOpenPlan) error {
	tr := native.rt.tr
	details := map[string]core.MailRecipientDetail{}
	var required, optional []string
	for _, group := range []struct {
		dest string
		out  *[]string
	}{{"invite", &required}, {"facultatif", &optional}} { //nolint:misspell // internal dest name
		for _, ref := range v.all(group.dest) {
			rec, err := native.db.ResolveMailRecipient(ctx, ref, tr)
			if err != nil {
				return err
			}
			if err := addPartialInvitee(ctx, native.db, ref, rec, &plan.partial); err != nil {
				return err
			}
			details[rec.Address] = rec
			*group.out = append(*group.out, rec.Address)
		}
	}
	ownerAddrs, err := native.db.AgendaOwnerAddresses(ctx)
	if err != nil {
		return err
	}
	resolved := core.ResolveInvitees(required, optional, ownerAddrs, tr)
	if len(resolved.Errors) > 0 {
		return &core.AppError{Reason: tr.T("msg.services_agenda.invitees_errors",
			core.StringParam("errors", strings.Join(resolved.Errors, tr.ListSeparator())))}
	}
	plan.warnings = append(plan.warnings, resolved.Removed...)
	if len(ownerAddrs) == 0 {
		plan.warnings = append(plan.warnings, tr.T("msg.services_agenda.owner_address_unknown"))
	}
	domains := core.DomainsOf(ownerAddrs)
	plan.invitees = resolved.Invitees
	plan.inviteeDetails = details
	plan.ownerDomains = domains
	plan.outside = core.InviteesOutside(resolved.Invitees, domains)
	return nil
}

func lookupAgendaEventNative(ctx context.Context, native nativeRead, v *leafValues, internal string,
	plan *agendaOpenPlan, wantJSON bool, stdout, stderr io.Writer) (int, bool) {
	tr := native.rt.tr
	ref := strings.TrimSpace(v.text("evenement")) //nolint:misspell // internal dest name
	ev, err := native.db.FindAgendaEventByRef(ctx, ref, tr)
	if err != nil {
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr), true
	}
	plan.event = ev
	now := nowISO(native)
	if !core.NeedsAgendaReread(ev, now, core.AgendaCollectionDays, core.AgendaReadValidityMinutes, native.rt.loc) {
		return 0, false
	}
	plan.needsReread = true
	trial, _, err := native.db.Setting(ctx, demoMarkerKey)
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr), true
	}
	if trial == "1" {
		missing := core.CalendarCapabilityMissing(demo.Name, "lire_evenement", tr)
		if ev == nil {
			return writeAppFailure(native, internal, missing, wantJSON, stdout, stderr), true
		}
		plan.warnings = append(plan.warnings, tr.T("msg.services_agenda.stale_row_used",
			core.StringParam("detail", missing.Error())))
		return 0, false
	}
	if err := checkSpacesReadable(ctx, native); err != nil {
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr), true
	}
	_, err = agendaSourceAccount(ctx, native, ev)
	if err != nil {
		var appErr *core.AppError
		if ev != nil && errors.As(err, &appErr) && isSourceUnavailableAppError(appErr) {
			plan.warnings = append(plan.warnings, tr.T("msg.services_agenda.stale_row_used",
				core.StringParam("detail", appErr.Reason)))
			return 0, false
		}
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr), true
	}
	warnings, code, done := agendaRereadEventAtSource(ctx, native, v, internal, ref, ev, wantJSON, stdout, stderr)
	if done {
		return code, true
	}
	plan.warnings = append(plan.warnings, warnings...)
	refreshed, err := native.db.FindAgendaEventByRef(ctx, ref, tr)
	if err != nil {
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr), true
	}
	if refreshed == nil {
		short := []rune(ref)
		reason := tr.M("msg.services_agenda.event_not_found",
			core.StringParam("ref", string(short[:min(len(short), 30)])),
			core.StringParam("systeme", connectorLabel(native)))
		return failCode(native, internal, "evenement_introuvable", reason, wantJSON, stdout, stderr), true
	}
	plan.event = refreshed
	return 0, false
}

func parseAgendaOpenFields(v *leafValues, native nativeRead, op string, plan *agendaOpenPlan) error {
	tr := native.rt.tr
	var fields core.CalendarFields
	if err := checkAgendaFieldNames(v.text("champs")); err != nil { //nolint:misspell // internal dest name
		return &core.AppError{Reason: err.Error()}
	}
	if raw := v.text("debut"); raw != "" { //nolint:misspell // internal dest name
		iso, err := core.ParseAgendaTimeTranslated(raw, native.rt.loc, tr)
		if err != nil {
			return err
		}
		fields.Start = &iso
	}
	if raw := v.text("fin"); raw != "" {
		iso, err := core.ParseAgendaTimeTranslated(raw, native.rt.loc, tr)
		if err != nil {
			return err
		}
		fields.End = &iso
	}
	if raw := v.text("montre_comme"); raw != "" { //nolint:misspell // internal dest name
		if !slices.Contains(core.CalendarShownAs, raw) {
			return &core.AppError{Reason: tr.T("msg.services_agenda.shown_as_choices",
				core.StringParam("choices", strings.Join(core.CalendarShownAs, "|")))}
		}
		s := raw
		fields.ShownAs = &s
	}
	if rawDay := v.text("journee"); rawDay != "" { //nolint:misspell // internal dest name
		if fields.Start != nil || fields.End != nil {
			return &core.AppError{Reason: tr.T("msg.services_agenda.day_replaces_times_short")}
		}
		s, e, err := core.DayWindowTranslated(rawDay, native.rt.loc, 366, tr)
		if err != nil {
			return err
		}
		allDay := true
		fields.Start, fields.End, fields.AllDay = &s, &e, &allDay
	}
	if v.flag("prive") { //nolint:misspell // internal dest name
		priv := true
		fields.Private = &priv
	}
	if cal := strings.TrimSpace(v.text("agenda")); cal != "" {
		fields.Calendar = &cal
	}
	if op == core.CalendarModify {
		flags := core.AgendaModifyTimeFlags(v.text("champs")) //nolint:misspell // internal dest name
		plan.modifyFlags = &flags
	}
	if plan.isMeeting {
		teams := !v.flag("sans_teams")
		fields.Teams = &teams
		fields.Invitees = plan.invitees
	}
	plan.fields = fields
	return nil
}

func routeAgendaAccount(ctx context.Context, native nativeRead, v *leafValues, plan *agendaOpenPlan) error {
	tr := native.rt.tr
	trial, _, err := native.db.Setting(ctx, demoMarkerKey)
	if err != nil {
		return err
	}
	plan.trial = trial == "1"
	var spaces core.SpaceAccounts
	if native.conf != nil {
		sp, serr := readHeldSpaces(native, native.conf)
		if serr != nil {
			return &core.AppError{Code: core.CodeConfigInvalid, Reason: serr.Error()}
		}
		spaces = sp
	}
	plan.spaces = spaces
	bySlug := map[string]core.Espace{}
	for _, e := range spaces.Spaces {
		bySlug[e.Slug] = e
	}
	reqAcc := strings.TrimSpace(v.text("compte"))      //nolint:misspell // internal dest name
	reqConn := strings.TrimSpace(v.text("connecteur")) //nolint:misspell // internal dest name
	reqSpace := strings.TrimSpace(v.text("espace"))    //nolint:misspell // internal dest name
	if plan.event == nil && reqConn == "" {
		account, err := trialReachAccount(ctx, native, reqAcc)
		if err != nil || account != nil {
			plan.trialAccount, plan.provider = account, demo.Name
			return err
		}
	}
	if reqAcc != "" || reqConn != "" {
		return routeAgendaExplicitAccount(spaces.Accounts, bySlug, reqSpace, reqAcc, reqConn, plan, tr)
	}
	if plan.event != nil {
		if matched, err := routeAgendaFromEvent(ctx, native, spaces.Accounts, plan.event, plan); err != nil || matched {
			return err
		}
	}
	if reqSpace != "" && native.conf != nil {
		filter := core.AccountFilter{Space: reqSpace}
		filt := core.FilterAccounts(spaces.Accounts, bySlug, filter, true)
		if len(filt) == 0 {
			return core.NoActiveAccountError(spaces, filter, tr)
		}
		acc := filt[0]
		plan.provider, plan.accountCfg = acc.Provider, &acc
		return nil
	}
	if active := core.FilterAccounts(spaces.Accounts, bySlug, core.AccountFilter{}, true); len(active) > 0 {
		acc := active[0]
		plan.provider, plan.accountCfg = acc.Provider, &acc
		return nil
	}
	if trial == "1" {
		plan.provider = demo.Name
	} else {
		plan.provider = activeSystemOf(native.conf)
	}
	return nil
}

func routeAgendaExplicitAccount(accounts []core.Compte, bySlug map[string]core.Espace,
	reqSpace, reqAcc, reqConn string, plan *agendaOpenPlan, tr *core.Translator) error {
	filt := core.FilterAccounts(accounts, bySlug, core.AccountFilter{
		Space: reqSpace, Account: reqAcc, Connector: reqConn,
	}, false)
	if len(filt) == 1 {
		acc := filt[0]
		plan.provider, plan.accountCfg = acc.Provider, &acc
		return nil
	}
	if len(filt) > 1 {
		slugs := make([]string, len(filt))
		for i, a := range filt {
			slugs[i] = a.Slug
		}
		return &core.AppError{Code: "reference_ambigue",
			Reason: tr.T("msg.connecteurs.several_accounts_match", core.StringParam("accounts", strings.Join(slugs, ", ")))}
	}
	if reqAcc != "" {
		plan.provider = reqAcc
	} else {
		plan.provider = reqConn
	}
	return nil
}

func routeAgendaFromEvent(ctx context.Context, native nativeRead, accounts []core.Compte,
	ev *core.AgendaEvent, plan *agendaOpenPlan) (bool, error) {
	if ev.AccountID != nil {
		slug, prov, found, err := native.db.AccountOfID(ctx, *ev.AccountID)
		if err != nil {
			return false, err
		}
		if found {
			plan.provider = prov
			plan.accountCfg = core.AccountFor(accounts, prov, slug)
			return true, nil
		}
	}
	if ev.ChannelID != nil {
		ch, err := native.db.PreflightChannelFullOf(ctx, *ev.ChannelID)
		if err != nil {
			return false, err
		}
		if ch != nil && ch.System != "" {
			plan.provider = ch.System
			if ch.AccountID != nil {
				if slug, prov, found, err := native.db.AccountOfID(ctx, *ch.AccountID); err == nil && found {
					plan.accountCfg = core.AccountFor(accounts, prov, slug)
				}
			}
			return true, nil
		}
	}
	return false, nil
}

func refuseUnwritableCalendar(ctx context.Context, native nativeRead, v *leafValues,
	event *core.AgendaEvent) error {
	trial, err := trialDatabase(ctx, native)
	if err != nil || trial {
		return err
	}
	write := &agendaWriteCall{agendaCall: agendaCall{native: native, v: v}, event: event}
	system, _, err := write.routeProvider(ctx)
	if err == nil && system != m365.Name && system != gmail.Name && system != caldav.Name {
		return core.CalendarCapabilityMissing(system, "requete_agenda", native.rt.tr) //nolint:misspell // catalogue key
	}
	return nil
}

func executeAgendaOpen(ctx context.Context, native nativeRead, v *leafValues,
	plan agendaOpenPlan) (agendaOpenOutcome, error) {
	if err := refuseSealedCalendar(ctx, native, plan.operation, plan.event, plan.invitees); err != nil {
		return agendaOpenOutcome{}, err
	}
	tr := native.rt.tr
	now := nowISO(native)
	if err := requireRoutedAccount(ctx, native, plan.accountCfg); err != nil {
		return agendaOpenOutcome{}, err
	}
	if err := refuseUnwritableCalendar(ctx, native, v, plan.event); err != nil {
		return agendaOpenOutcome{}, err
	}
	data, err := native.db.AgendaAnalysisData(ctx, plan.event, plan.invitees, plan.inviteeDetails, now, native.rt.loc, tr)
	if err != nil {
		return agendaOpenOutcome{}, err
	}
	var decision *core.AgendaDecision
	if plan.event != nil {
		decision = core.CurrentAgendaDecision(*plan.event, data.Decisions)
	}
	commFields := plan.fields
	if plan.modifyFlags != nil {
		commFields = *plan.modifyFlags
	}
	if plan.isMeeting {
		commFields.Invitees = plan.invitees
	}
	write := core.CalendarWrite{Operation: plan.operation, Answer: plan.answer, Fields: commFields}
	commitment := core.CalendarCommitmentOf(write, decision, plan.event, tr)
	committed, lifted, err := core.AgendaActionConflicts(plan.operation, plan.answer, plan.event, plan.fields,
		data.AllEvents, data.LinkedPairs, native.rt.loc)
	if err != nil {
		return agendaOpenOutcome{}, err
	}
	alertFields := plan.fields
	if !plan.isMeeting {
		defaultTeams := true
		alertFields.Teams = &defaultTeams
	}
	alertWrite := core.CalendarWrite{Operation: plan.operation, Answer: plan.answer, Fields: alertFields}
	alerts, toAsk := core.CalendarAlerts(core.CalendarContext{
		Write: alertWrite, Event: plan.event, Attendees: data.Shown,
		Committed: committed, Lifted: lifted, Decision: decision, Commitment: commitment,
		LinkedBlock: data.LinkedBlock, LinkedInvitations: data.LinkedInvitations, Outside: plan.outside,
	}, native.rt.loc, tr)

	ch, err := resolveAgendaTargetChannel(ctx, native, plan)
	if err != nil {
		return agendaOpenOutcome{}, err
	}
	recipients, err := shownRecipients(ctx, native.db, data)
	if err != nil {
		return agendaOpenOutcome{}, err
	}
	prep := core.AgendaOpenPrepared{
		Operation: plan.operation, Answer: plan.answer, Event: plan.event, Fields: plan.fields,
		IsMeeting: plan.isMeeting, Invitees: plan.invitees, InviteeDetails: plan.inviteeDetails,
		OwnerDomains: plan.ownerDomains, Outside: plan.outside, Attendees: data.Shown,
		Decision: decision, Commitment: commitment, Committed: committed, Lifted: lifted,
		LinkedBlock: data.LinkedBlock, Alerts: alerts, ToAsk: toAsk,
		ModePIDs:          core.AgendaModePIDs(data.Attendees),
		OrganizerUnknown:  data.OrganizerUnknown,
		Contacts:          core.AgendaContacts(plan.operation, data.Attendees),
		DefaultRecipients: recipients,
		Partial:           plan.partial,
	}
	return agendaOpenOutcome{channel: ch, prepared: prep, warnings: plan.warnings}, nil
}

func openSyncsSpaceAccounts(trial bool) bool { return !trial }

func resolveAgendaTargetChannel(ctx context.Context, native nativeRead, plan agendaOpenPlan) (*store.PreflightChannelFull, error) {
	if plan.event != nil && plan.event.ChannelID != nil {
		ch, err := native.db.PreflightChannelFullOf(ctx, *plan.event.ChannelID)
		if err != nil {
			return nil, err
		}
		if ch != nil {
			return ch, nil
		}
	}
	var cptID, espID *int64
	if plan.event != nil {
		cptID, espID = plan.event.AccountID, plan.event.SpaceID
	}
	if plan.trialAccount != nil {
		cptID, espID = &plan.trialAccount.ID, &plan.trialAccount.SpaceID
	}
	if cptID == nil && plan.accountCfg != nil && openSyncsSpaceAccounts(plan.trial) {
		synced, err := native.db.SyncSpaceAccounts(ctx, plan.spaces)
		if err != nil {
			return nil, err
		}
		if row, ok := synced.Accounts[plan.accountCfg.Slug]; ok {
			aid, eid := row.AccountID, row.SpaceID
			cptID, espID = &aid, &eid
		}
	}
	return native.db.EnsureAgendaChannel(ctx, plan.provider, cptID, espID)
}

// shownRecipients are the default recipients of a calendar pre-flight that the call may name. A key with a reach is
// given no number of a person it does not see: the sealed-person refusal reads who the write reaches from the event.
func shownRecipients(ctx context.Context, db *store.DB, data store.AgendaAnalysisStoreData) ([]string, error) {
	var shown []core.AgendaAttendee
	for _, attendee := range data.Shown {
		if attendee.PersonID != nil {
			hidden, err := db.ReachHidesPerson(ctx, *attendee.PersonID)
			if err != nil {
				return nil, err
			}
			if hidden {
				continue
			}
		}
		shown = append(shown, attendee)
	}
	return core.AgendaDefaultRecipients(shown, data.OwnerPersonIDs), nil
}

var agendaModifyFieldNames = []string{"start", "end", "day", "shown_as", "topic", "body", "location", "private"}

func checkAgendaFieldNames(raw string) error {
	for _, token := range strings.Split(raw, ",") {
		name := strings.TrimSpace(token)
		if public, ok := core.StoredScheduleFields[name]; ok {
			return fmt.Errorf("invalid value '%s' (choose from: %s)", name, public)
		}
		if name != "" && name != "shown-as" && !slices.Contains(agendaModifyFieldNames, name) {
			return fmt.Errorf("invalid value '%s' (choose from: %s)", name, strings.Join(agendaModifyFieldNames, ", "))
		}
	}
	return nil
}
