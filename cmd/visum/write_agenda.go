package main

import (
	"context"
	"errors"
	"io"
	"slices"
	"strings"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/connectors/demo"
	"github.com/human-in-command/visum/internal/connectors/m365"
	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

func agendaReplyVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	return runAgendaWrite(native, v, internal, core.CalendarReply, v.pos(0), wantJSON, stdout, stderr)
}

func agendaCreateVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	return runAgendaWrite(native, v, internal, core.CalendarCreate, "", wantJSON, stdout, stderr)
}

func agendaMeetingVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	return runAgendaWrite(native, v, internal, core.CalendarMeeting, "", wantJSON, stdout, stderr)
}

func agendaModifyVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	return runAgendaWrite(native, v, internal, core.CalendarModify, v.pos(0), wantJSON, stdout, stderr)
}

func agendaDeleteVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	return runAgendaWrite(native, v, internal, core.CalendarDelete, v.pos(0), wantJSON, stdout, stderr)
}

func agendaBlockRemoveVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	return runAgendaWrite(native, v, internal, core.CalendarDelete, v.pos(0), wantJSON, stdout, stderr)
}

type agendaWriteCall struct {
	agendaCall
	op             string
	event          *core.AgendaEvent
	trial          bool
	provider       string
	accountCfg     *core.Compte
	channel        *store.PreflightChannelFull
	answer         string
	comment        string
	sendAnswer     bool
	fields         core.CalendarFields
	meeting        *meetingInvitees
	ownerDomains   []string
	write          core.CalendarWrite
	canonical      string
	sha            string
	reservationKey string
	dryRun         bool
	approvalID     int64 // the approval recorded for this write, 0 in a dry run or without one
}

func runAgendaWrite(native nativeRead, v *leafValues, internal, op, eventRef string,
	wantJSON bool, stdout, stderr io.Writer) int {
	call := &agendaWriteCall{
		agendaCall: agendaCall{native: native, v: v, internal: internal, wantJSON: wantJSON, stdout: stdout, stderr: stderr},
		op:         op,
		dryRun:     v.flag("simuler"), //nolint:misspell // internal dest name
	}
	if code, done := call.resolveEvent(eventRef); done {
		return code
	}
	if code, done := call.resolveProviderAndChannel(); done {
		return code
	}
	if code, done := call.prepareWrite(); done {
		return code
	}
	if err := call.sealedGate(context.Background(), call.event); err != nil {
		return call.fail(err)
	}
	return call.evaluateAndRespond()
}

func (c *agendaWriteCall) resolveEvent(eventRef string) (int, bool) {
	if c.op == core.CalendarCreate || c.op == core.CalendarMeeting {
		return 0, false
	}
	ctx := context.Background()
	ev, err := c.native.db.FindAgendaEventByRef(ctx, eventRef, c.native.rt.tr)
	if err != nil {
		return c.fail(err), true
	}
	trialVal, _, err := c.native.db.Setting(ctx, demoMarkerKey)
	if err != nil {
		return failUsage(c.native, c.internal, err.Error(), c.wantJSON, c.stdout, c.stderr), true
	}
	c.trial = trialVal == "1"
	if ev != nil { // a stored event is checked before it is read again at the source
		if err := c.sealedGate(ctx, ev); err != nil {
			return c.fail(err), true
		}
	}
	if core.NeedsAgendaReread(ev, nowISO(c.native), core.AgendaCollectionDays, core.AgendaReadValidityMinutes, c.native.rt.loc) {
		var row core.AgendaEvent
		if ev != nil {
			row = *ev
		}
		if err := c.requireCalendarBeforeReread(ctx, ev); err != nil {
			return c.fail(err), true
		}
		loaded, code, ok := c.rereadEvent(ctx, eventRef, ev, row)
		if !ok {
			return code, true
		}
		ev = &loaded
	}
	c.event = ev
	return 0, false
}

func (c *agendaWriteCall) resolveProviderAndChannel() (int, bool) {
	ctx := context.Background()
	if !c.trial {
		trialVal, _, err := c.native.db.Setting(ctx, demoMarkerKey)
		if err != nil {
			return failUsage(c.native, c.internal, err.Error(), c.wantJSON, c.stdout, c.stderr), true
		}
		c.trial = trialVal == "1"
	}
	prov, cfg, err := c.routeProvider(ctx)
	if err != nil {
		return c.fail(err), true
	}
	c.provider, c.accountCfg = prov, cfg
	if err := requireRoutedAccount(ctx, c.native, cfg); err != nil { // the reach before the level
		return c.fail(err), true
	}
	if err := requireLevel(c.native, cfg, prov, core.PartCalendar, core.LevelWrite); err != nil {
		return c.fail(err), true
	}
	if err := unusableConnector(c.native, prov, c.trial); err != nil {
		if c.trial {
			err = trialNoCalendar(c.native.rt.tr)
		}
		return c.fail(err), true
	}
	ch, err := c.lookupChannel(ctx)
	if err != nil {
		return failUsage(c.native, c.internal, err.Error(), c.wantJSON, c.stdout, c.stderr), true
	}
	c.channel = ch
	return 0, false
}

func (c *agendaWriteCall) routeProvider(ctx context.Context) (string, *core.Compte, error) {
	tr := c.native.rt.tr
	var spaces core.SpaceAccounts
	if c.native.conf != nil {
		if sp, err := readHeldSpaces(c.native, c.native.conf); err == nil {
			spaces = sp
		}
	}
	bySlug := map[string]core.Espace{}
	for _, e := range spaces.Spaces {
		bySlug[e.Slug] = e
	}
	reqAcc := strings.TrimSpace(c.v.text("compte"))      //nolint:misspell // internal dest name
	reqConn := strings.TrimSpace(c.v.text("connecteur")) //nolint:misspell // internal dest name
	reqSpace := strings.TrimSpace(c.v.text("espace"))    //nolint:misspell // internal dest name
	reqCat := strings.TrimSpace(c.v.text("categorie"))   //nolint:misspell // internal dest name
	reqTool := strings.TrimSpace(c.v.text("outil"))      //nolint:misspell // internal dest name
	if reqAcc != "" || reqConn != "" {
		return filterExplicitProvider(spaces.Accounts, bySlug, core.AccountFilter{
			Space: reqSpace, Category: reqCat, Account: reqAcc, Tool: reqTool, Connector: reqConn,
		}, tr)
	}
	if c.event == nil && reqSpace == "" && reqCat == "" && reqTool == "" {
		system, account := c.newEventRoute(spaces.Accounts, bySlug)
		return system, account, nil
	}
	if c.event != nil {
		var plan agendaOpenPlan
		if matched, err := routeAgendaFromEvent(ctx, c.native, spaces.Accounts, c.event, &plan); err != nil || matched {
			return plan.provider, plan.accountCfg, err
		}
	}
	if c.native.conf != nil && (reqSpace != "" || reqCat != "" || reqTool != "") {
		filter := core.AccountFilter{Space: reqSpace, Category: reqCat, Tool: reqTool}
		filt := core.FilterAccounts(spaces.Accounts, bySlug, filter, true)
		if len(filt) == 0 {
			return "", nil, core.NoActiveAccountError(spaces, filter, tr)
		}
		return filt[0].Provider, &filt[0], nil
	}
	if active := core.FilterAccounts(spaces.Accounts, bySlug, core.AccountFilter{}, true); len(active) > 0 {
		return active[0].Provider, &active[0], nil
	}
	if c.trial {
		return demo.Name, nil, nil
	}
	return activeSystemOf(c.native.conf), nil, nil
}

// Without any filter, the active connector writes, while the first active account, which may be of
// another system, gives its secrets and its agenda.
func (c *agendaWriteCall) newEventRoute(accounts []core.Compte, bySlug map[string]core.Espace) (string, *core.Compte) {
	system := demo.Name
	if !c.trial {
		system = activeSystemOf(c.native.conf)
	}
	if active := core.FilterAccounts(accounts, bySlug, core.AccountFilter{}, true); len(active) > 0 {
		return system, &active[0]
	}
	return system, nil
}

func filterExplicitProvider(accounts []core.Compte, bySlug map[string]core.Espace,
	filter core.AccountFilter, tr *core.Translator) (string, *core.Compte, error) {
	filt := core.FilterAccounts(accounts, bySlug, filter, false)
	if len(filt) == 1 {
		return filt[0].Provider, &filt[0], nil
	}
	if len(filt) > 1 {
		slugs := make([]string, len(filt))
		for i, a := range filt {
			slugs[i] = a.Slug
		}
		return "", nil, &core.AppError{
			Code:   "reference_ambigue",
			Reason: tr.T("msg.connecteurs.several_accounts_match", core.StringParam("accounts", strings.Join(slugs, ", "))),
		}
	}
	if filter.Account != "" {
		return filter.Account, nil, nil
	}
	return filter.Connector, nil, nil
}

// A connector without a calendar passes: the request preview says what it cannot do.
func unusableConnector(native nativeRead, system string, trial bool) error {
	registry, err := newConnectorRegistry(native.rt.tr, trial)
	if err != nil {
		return err
	}
	if (!trial && slices.Contains(registry.Names(), system)) || (trial && system == demo.Name) {
		return nil
	}
	_, err = registry.Open(system, connectors.Environment{Translator: native.rt.tr}) // refused before any factory runs
	return err
}

func (c *agendaWriteCall) lookupChannel(ctx context.Context) (*store.PreflightChannelFull, error) {
	if c.event != nil && c.event.ChannelID != nil {
		return c.native.db.PreflightChannelFullOf(ctx, *c.event.ChannelID)
	}
	var cptID *int64
	if c.event != nil {
		cptID = c.event.AccountID
	}
	if cptID == nil && c.accountCfg != nil {
		var err error
		cptID, err = channelAccountID(ctx, c.native, c.accountCfg.Slug, c.trial)
		if err != nil {
			return nil, err
		}
	}
	return c.native.db.FindAgendaChannel(ctx, c.provider, cptID)
}

func (c *agendaWriteCall) prepareWrite() (int, bool) {
	tr := c.native.rt.tr
	c.answer = c.v.choice("reponse")                       //nolint:misspell // internal dest name
	c.comment = strings.TrimSpace(c.v.text("commentaire")) //nolint:misspell // internal dest name
	c.sendAnswer = !c.v.flag("sans_envoyer_reponse")       //nolint:misspell // internal dest name
	if c.comment != "" && !c.sendAnswer && c.provider == m365.Name {
		return c.fail(&core.AppError{Reason: tr.T("msg.services_agenda.comment_needs_send")}), true
	}
	if c.op == core.CalendarMeeting {
		confirm := &confirmCall{agendaCall: c.agendaCall}
		meeting, err := confirm.resolveInvitees()
		if err != nil {
			return c.fail(err), true
		}
		c.warnings = append(c.warnings, confirm.warnings...)
		c.meeting = meeting
		c.ownerDomains = meeting.domains
	}
	fields, err := c.parseFields()
	if err != nil {
		return c.fail(err), true
	}
	c.fields = fields
	evRef := ""
	if c.event != nil {
		evRef = c.event.Ref
	}
	c.write = core.CalendarWrite{
		Operation: c.op, EventRef: evRef, Answer: c.answer, Comment: c.comment, SendAnswer: c.sendAnswer, Fields: fields,
	}
	canonical, err := core.CanonicalCalendarText(c.write)
	if err != nil {
		return failUsage(c.native, c.internal, err.Error(), c.wantJSON, c.stdout, c.stderr), true
	}
	resKey, err := core.CalendarReservationKey(c.write)
	if err != nil {
		return failUsage(c.native, c.internal, err.Error(), c.wantJSON, c.stdout, c.stderr), true
	}
	c.canonical, c.sha, c.reservationKey = canonical, core.SealText(canonical), resKey
	return 0, false
}

func (c *agendaWriteCall) parseFields() (core.CalendarFields, error) {
	tr, loc := c.native.rt.tr, c.native.rt.loc
	args := calendarFieldArgs(c.v)
	switch c.op {
	case core.CalendarMeeting:
		return core.MeetingFields(args, c.meeting.invitees, loc, tr)
	case core.CalendarCreate, core.CalendarModify:
		return core.BlockFields(c.op, args, c.event != nil && c.event.Block, loc, tr)
	default:
		return core.CalendarFields{}, nil
	}
}

func (c *agendaWriteCall) evaluateAndRespond() int {
	ctx, tr := context.Background(), c.native.rt.tr
	now := nowISO(c.native)
	var invitees []core.CalendarInvitee
	var details map[string]core.MailRecipientDetail
	if c.meeting != nil {
		invitees, details = c.meeting.invitees, c.meeting.names
	}
	data, err := c.native.db.AgendaAnalysisData(ctx, c.event, invitees, details, now, c.native.rt.loc, tr)
	if err != nil {
		return failUsage(c.native, c.internal, err.Error(), c.wantJSON, c.stdout, c.stderr)
	}
	var decision *core.AgendaDecision
	if c.event != nil {
		decision = core.CurrentAgendaDecision(*c.event, data.Decisions)
	}
	commitment := core.CalendarCommitmentOf(c.write, decision, c.event, tr)
	committed, lifted, err := core.AgendaActionConflicts(c.op, c.answer, c.event, c.fields, data.AllEvents, data.LinkedPairs, c.native.rt.loc)
	if err != nil {
		return failUsage(c.native, c.internal, err.Error(), c.wantJSON, c.stdout, c.stderr)
	}
	alerts, mode, mandateCommit, code, done := c.buildAlertsAndMode(ctx, data, decision, commitment, committed, lifted, now)
	if done {
		return code
	}
	flow, code, done := c.assembleFlow(ctx, mode, mandateCommit, commitment, alerts, now)
	if done {
		return code
	}
	refusals := core.EvaluateCalendarWriteFlow(flow, tr)
	preview, code, ok := c.buildPreview()
	if !ok {
		return code
	}
	if !c.dryRun && len(refusals) > 0 {
		return c.fail(core.NewRefusals(refusals...))
	}
	summary := c.summary(mode, flow.Action, commitment, preview, alerts, refusals, committed, lifted)
	if c.dryRun {
		return succeed(c.native, c.internal, core.ObjectValue(summary), c.warnings, c.wantJSON, c.stdout, c.stderr)
	}
	return c.deliver(ctx, flow, summary)
}

func (c *agendaWriteCall) buildAlertsAndMode(ctx context.Context, data store.AgendaAnalysisStoreData,
	decision *core.AgendaDecision, commitment core.CalendarCommitment, committed, lifted []core.AgendaOverlap,
	now string) ([]core.PreflightAlert, core.SendMode, bool, int, bool) {
	tr := c.native.rt.tr
	alertWrite := c.write
	if c.op != core.CalendarMeeting {
		defaultTeams := true
		alertWrite.Fields.Teams = &defaultTeams
	}
	var outside []core.CalendarInvitee
	if c.meeting != nil {
		outside = core.InviteesOutside(c.meeting.invitees, c.ownerDomains)
	}
	alerts, _ := core.CalendarAlerts(core.CalendarContext{
		Write: alertWrite, Event: c.event, Attendees: data.Shown,
		Committed: committed, Lifted: lifted, Decision: decision, Commitment: commitment,
		LinkedBlock: data.LinkedBlock, LinkedInvitations: data.LinkedInvitations, Outside: outside,
	}, c.native.rt.loc, tr)
	facts, err := c.preflightFacts(ctx)
	if err != nil {
		return nil, core.SendMode{}, false, failUsage(c.native, c.internal, err.Error(), c.wantJSON, c.stdout, c.stderr), true
	}
	if c.channel == nil {
		mode := core.CalendarModeFor(core.SendMode{Send: core.SendProposal, Mark: core.MarkNinja}, commitment.Required, c.op, c.event, tr)
		return alerts, core.HeldByPreflight(mode, facts.Mode), false, 0, false
	}
	pids := core.AgendaModePIDs(data.Attendees)
	modeRes, err := c.native.db.PreflightModeFor(ctx, *c.channel, pids, facts.TopicID, nil,
		core.PreflightActionAgenda, false, core.MarkNinja, now, c.native.rt.loc, tr)
	if err != nil {
		return nil, core.SendMode{}, false, failUsage(c.native, c.internal, err.Error(), c.wantJSON, c.stdout, c.stderr), true
	}
	modeRes.Mode = core.CalendarModeFor(modeRes.Mode, commitment.Required, c.op, c.event, tr)
	modeRes, err = heldByAttendees(ctx, c.native, modeRes, agendaJudged{
		channel: *c.channel, contacts: core.AgendaContacts(c.op, data.Attendees), operation: c.op,
		required: commitment.Required, event: c.event, topicID: facts.TopicID, mark: core.MarkNinja, now: now,
	})
	if err != nil {
		return nil, core.SendMode{}, false, failUsage(c.native, c.internal, err.Error(), c.wantJSON, c.stdout, c.stderr), true
	}
	mode := core.HeldByPreflight(modeRes.Mode, facts.Mode)
	mode = core.HoldUnknownOrganizer(mode, c.op, data.OrganizerUnknown, tr)
	if c.meeting != nil {
		mode = core.HoldPartialInvitees(mode, c.meeting.partial, tr)
	}
	mandateCommit := mode.Send != core.SendNever && modeRes.CommitmentMandate && mode.CommitmentMandateID != nil
	return alerts, mode, mandateCommit, 0, false
}

func (c *agendaWriteCall) preflightFacts(ctx context.Context) (store.PreflightFacts, error) {
	reference, readable := core.CalendarPreflightReference(strings.TrimSpace(c.v.text("preflight")))
	if !readable {
		return store.PreflightFacts{}, nil
	}
	facts, err := c.native.db.PreflightFactsOf(ctx, reference)
	if errors.Is(err, store.ErrPreflightNotFound) {
		return store.PreflightFacts{}, nil
	}
	return facts, err
}

func (c *agendaWriteCall) assembleFlow(ctx context.Context, mode core.SendMode, mandateCommit bool,
	commitment core.CalendarCommitment, alerts []core.PreflightAlert, now string) (core.CalendarWriteFlow, int, bool) {
	tr := c.native.rt.tr
	verifyMode, err := core.ApprovalVerifyMode(c.native.conf.Opt("approval", "verify"), tr)
	if err != nil {
		return core.CalendarWriteFlow{}, c.fail(err), true
	}
	mandate, err := c.native.db.MandateEvidenceOf(ctx, mode.MandateID)
	if err != nil {
		return core.CalendarWriteFlow{}, failUsage(c.native, c.internal, err.Error(), c.wantJSON, c.stdout, c.stderr), true
	}
	autoSuspended, err := c.native.db.AutoSuspended(ctx)
	if err != nil {
		return core.CalendarWriteFlow{}, failUsage(c.native, c.internal, err.Error(), c.wantJSON, c.stdout, c.stderr), true
	}
	approval, gateRefusals, yesRef, err := c.checkApproval(ctx, mode, autoSuspended)
	if err != nil {
		return core.CalendarWriteFlow{}, c.fail(err), true
	}
	var firstGate *core.Refusal
	var extraGate []core.Refusal
	if len(gateRefusals) > 0 {
		firstGate = &gateRefusals[0]
		extraGate = gateRefusals[1:]
	}
	preflightRef := strings.TrimSpace(c.v.text("preflight"))
	hasPreflight := preflightRef != ""
	var sealed *core.SealedPreflight
	if c.channel != nil && (hasPreflight || !c.dryRun) {
		var code int
		var done bool
		sealed, code, done = c.loadSealedPreflight(ctx, preflightRef, hasPreflight)
		if done {
			return core.CalendarWriteFlow{}, code, true
		}
	}
	var reserved []core.PreflightTopic
	if sealed != nil {
		var err error
		if reserved, err = c.native.db.ReservedTopics(ctx, sealed.ID, nil); err != nil {
			return core.CalendarWriteFlow{}, failUsage(c.native, c.internal, err.Error(), c.wantJSON, c.stdout, c.stderr), true
		}
	}
	var evIDPtr *int64
	if c.event != nil {
		evIDPtr = &c.event.ID
	}
	uncertain, err := c.native.db.UncertainCalendarWrite(ctx, c.reservationKey, evIDPtr)
	if err != nil {
		return core.CalendarWriteFlow{}, failUsage(c.native, c.internal, err.Error(), c.wantJSON, c.stdout, c.stderr), true
	}
	var chID int64
	var spaceID, accountID *int64
	if c.channel != nil {
		chID, spaceID, accountID = c.channel.ID, c.channel.SpaceID, c.channel.AccountID
	}
	return core.CalendarWriteFlow{
		HasChannel: c.channel != nil, HasPreflight: hasPreflight, DryRun: c.dryRun,
		Action: core.ActionRequest{
			Mode: mode, AutoSuspended: autoSuspended, Approval: approval, ApprovalRefusal: firstGate,
			Mandate: mandate, VerifyMode: verifyMode, Now: now, PreflightRef: yesRef,
		},
		ExtraGateRefusal: extraGate, Alerts: alerts, Commitment: commitment, Preflight: sealed,
		Use: core.PreflightUse{
			Action: core.PreflightActionAgenda, ChannelID: chID, SpaceID: spaceID, AccountID: accountID,
			EventID: evIDPtr, TextSeal: c.sha, CommitmentMandate: mandateCommit, Now: now, Reserved: reserved,
		},
		Uncertain: uncertain,
	}, 0, false
}

func (c *agendaWriteCall) loadSealedPreflight(ctx context.Context, preflightRef string,
	hasPreflight bool) (*core.SealedPreflight, int, bool) {
	if !hasPreflight {
		return nil, 0, false
	}
	reference, readable := core.CalendarPreflightReference(preflightRef)
	if !readable {
		return nil, 0, false // an unreadable reference names no pre-flight: the guardrails say it is missing
	}
	facts, err := c.native.db.PreflightFactsOf(ctx, reference)
	if errors.Is(err, store.ErrPreflightNotFound) {
		return nil, 0, false
	}
	if err != nil {
		return nil, failUsage(c.native, c.internal, err.Error(), c.wantJSON, c.stdout, c.stderr), true
	}
	var chID int64
	if facts.ChannelID != nil {
		chID = *facts.ChannelID
	}
	return &core.SealedPreflight{
		ID: facts.ID, State: facts.State, ExpiresAt: facts.ExpiresAt, Action: facts.Action,
		ChannelID: chID, SpaceID: facts.SpaceID, AccountID: facts.AccountID, EventID: facts.EventID,
		MessageID: facts.MessageID, SendID: facts.SendID,
		Recipients: core.ParsePreflightRecipients(facts.Recipients),
		Commitment: facts.Commitment, TextSeal: facts.TextSeal,
	}, 0, false
}

// A trial database has no calendar, whatever the account asked for (#931).
func trialNoCalendar(tr *core.Translator) error {
	return &core.AppError{Code: core.CodeUnsupportedCapability, Reason: tr.T("msg.demo.no_calendar")}
}
