// The native `agenda confirm` (ported from `cmd_confirmer` of `assistant/services_agenda.py`): it confirms a calendar
// pre-flight by binding the canonical text of the operation it declared, with the parameters given again here. What
// the pre-flight declared is read from its stored context; a pre-flight that cannot be read, or an operation nobody
// can seal, is refused before anything is written.
package main

import (
	"context"
	"errors"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// agendaConfirmDecl is the native `agenda confirm`.
func agendaConfirmDecl() verbDecl {
	return verbDecl{
		internal: "agenda confirmer", //nolint:misspell // internal command name, translated at the boundary
		decl: commandDecl{
			options: []optDecl{
				{flag: "--answer", dest: "reponse", kind: optChoice, choices: core.CalendarAnswers, help: "arg.reponse"},                        //nolint:misspell // internal dest name
				{flag: "--comment", dest: "commentaire", kind: optText, help: "arg.agenda confirm.comment"},                                     //nolint:misspell // internal dest name
				{flag: "--no-reply-send", dest: "sans_envoyer_reponse", kind: optFlag, help: "arg.sans-envoyer-reponse"},                        //nolint:misspell // internal dest name
				{flag: "--topic", dest: "sujet", kind: optText, help: "arg.agenda confirmer.sujet"},                                             //nolint:misspell // internal dest name
				{flag: "--start", dest: "debut", kind: optText, help: "arg.debut"},                                                              //nolint:misspell // internal dest name
				{flag: "--end", dest: "fin", kind: optText, help: "arg.agenda confirm.end"},                                                     //nolint:misspell // internal dest name
				{flag: "--body", dest: "corps", kind: optText, help: "arg.corps"},                                                               //nolint:misspell // internal dest name
				{flag: "--location", dest: "lieu", kind: optText, help: "arg.agenda confirm.location"},                                          //nolint:misspell // internal dest name
				{flag: "--shown-as", dest: "montre_comme", kind: optChoice, choices: core.CalendarShownAs, help: "arg.agenda confirm.shown-as"}, //nolint:misspell // internal dest name
				{flag: "--private", dest: "prive", kind: optFlag, help: "arg.prive"},                                                            //nolint:misspell // internal dest name
				{flag: "--day", dest: "journee", kind: optText, help: "arg.journee"},                                                            //nolint:misspell // internal dest name
				{flag: "--agenda", dest: "agenda", kind: optText, help: "arg.agenda"},                                                           //nolint:misspell // internal dest name
				{flag: "--invitee", dest: "invite", kind: optAppendText, help: "arg.invite"},                                                    //nolint:misspell // internal dest name
				{flag: "--optional", dest: "facultatif", kind: optAppendText, help: "arg.facultatif"},                                           //nolint:misspell // internal dest name
				{flag: "--no-teams", dest: "sans_teams", kind: optFlag, help: "arg.sans-teams"},                                                 //nolint:misspell // internal dest name
				{flag: "--seen", dest: "vu", kind: optText, help: "arg.vu"},                                                                     //nolint:misspell // internal dest name
			},
			positionals: []posDecl{{name: "reference", required: true, help: "arg.agenda confirm.reference"}},
		},
		native: agendaConfirmVerb,
	}
}

// calendarFieldArgs are the options that set the fields of the event.
func calendarFieldArgs(v *leafValues) core.CalendarFieldArgs {
	return core.CalendarFieldArgs{
		Subject: textOptPtr(v, "sujet"), Start: textOptPtr(v, "debut"), End: textOptPtr(v, "fin"), //nolint:misspell // internal dest names
		Body: textOptPtr(v, "corps"), Location: textOptPtr(v, "lieu"), ShownAs: textOptPtr(v, "montre_comme"), //nolint:misspell // internal dest names
		Calendar: textOptPtr(v, "agenda"), Day: textOptPtr(v, "journee"), //nolint:misspell // internal dest names
		Private: v.flag("prive"), NoTeams: v.flag("sans_teams"), //nolint:misspell // internal dest names
	}
}

// confirmCall carries one native `agenda confirm`.
type confirmCall struct {
	agendaCall
	facts    store.PreflightFacts
	declared core.DeclaredCalendar
	event    *core.AgendaEvent
	meeting  *meetingInvitees
}

// meetingInvitees are the invitees given again for a meeting, with what the rendering of the meeting needs.
type meetingInvitees struct {
	invitees []core.CalendarInvitee
	names    map[string]core.MailRecipientDetail
	domains  []string
}

// agendaConfirmVerb answers `agenda confirm` (`cmd_confirmer`).
func agendaConfirmVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	ctx := context.Background()
	facts, code, ok := agendaPreflight(ctx, native, internal, v.pos(0), wantJSON, stdout, stderr)
	if !ok {
		return code
	}
	call := &confirmCall{agendaCall: agendaCall{native: native, v: v, internal: internal, wantJSON: wantJSON,
		stdout: stdout, stderr: stderr}, facts: facts}
	if facts.Action != core.PreflightActionAgenda {
		return call.fail(&core.AppError{Reason: native.rt.tr.T("msg.services_agenda.pf_wrong_action",
			core.StringParam("ref", core.FormatPreflightReference(facts.ID)), core.StringParam("action", facts.Action))})
	}
	mode, modeOK := core.ParsePreflightMode(facts.Mode)
	stored, alerts, contextOK := core.ParseConfirmContext(facts.Context)
	if !modeOK || !contextOK {
		return call.unconfirmable()
	}
	call.declared = core.ReadDeclaredCalendar(stored)
	text, data, code, ok := call.canonicalText()
	if !ok {
		return code
	}
	if !core.ConfirmsNatively(core.ConfirmFacts{Action: facts.Action, MailOperation: facts.MailOperation,
		ChannelType: facts.ChannelType, Text: text, Seen: v.text("vu"), Readable: true}) { //nolint:misspell // internal dest name
		return call.unconfirmable()
	}
	mandate, err := native.db.ActiveCommitmentMandate(ctx, mode.CommitmentMandateID)
	if err != nil {
		return call.fail(err)
	}
	bound, err := calendarConfirmation(native, facts, mode, stored, alerts, mandate,
		func() (string, error) { return text, nil }, v.text("vu"), nil) //nolint:misspell // internal dest name
	if err != nil {
		return call.fail(err)
	}
	answer := core.NewOrderedObject()
	for _, f := range data.Fields() {
		answer.Set(f.Key, f.Value)
	}
	for _, f := range bound.Object.Fields() {
		answer.Set(f.Key, f.Value)
	}
	answer.Set("texte_canonique", core.StringValue(text)) //nolint:misspell // internal key, translated at the boundary
	return succeed(native, internal, core.ObjectValue(answer), call.warnings, wantJSON, stdout, stderr)
}

// agendaPreflight reads the pre-flight of a reference. ok is false when the command is over.
func agendaPreflight(ctx context.Context, native nativeRead, internal, ref string, wantJSON bool,
	stdout, stderr io.Writer) (store.PreflightFacts, int, bool) {
	reference, readable := core.CalendarPreflightReference(ref)
	err := store.ErrPreflightNotFound
	var facts store.PreflightFacts
	if readable {
		facts, err = native.db.PreflightFactsOf(ctx, reference)
	}
	switch {
	case errors.Is(err, store.ErrPreflightNotFound):
		return facts, failCode(native, internal, "preflight_introuvable", //nolint:misspell // internal error code
			preflightNotFoundReason(native, ref), wantJSON, stdout, stderr), false
	case err != nil:
		return facts, failUsage(native, internal, err.Error(), wantJSON, stdout, stderr), false
	}
	return facts, 0, true
}

// unconfirmable refuses a stored pre-flight no command wrote: an unreadable mode or context, or facts a calendar
// confirmation does not have. Python stops on it with an internal error.
func (c *confirmCall) unconfirmable() int {
	return failUsage(c.native, c.internal, "the stored pre-flight "+core.FormatPreflightReference(c.facts.ID)+
		" cannot be confirmed as it is: nothing was written", c.wantJSON, c.stdout, c.stderr)
}

// canonicalText checks what is given again against the declaration and answers the canonical text of the operation, and
// the rendering of the meeting to read (empty for any other operation). ok is false when the command is over.
func (c *confirmCall) canonicalText() (string, core.OrderedObject, int, bool) {
	tr := c.native.rt.tr
	loc := c.native.rt.loc
	none := core.OrderedObject{}
	if err := c.loadEvent(); err != nil {
		return "", none, c.fail(err), false
	}
	answer := c.v.choice("reponse") //nolint:misspell // internal dest name
	if answer == "" && c.declared.Answer != nil {
		answer = *c.declared.Answer
	}
	if err := core.CheckConfirmAnswer(c.declared, answer, tr); err != nil {
		return "", none, c.fail(err), false
	}
	operation := c.declared.Operation
	if err := c.readMeeting(operation); err != nil {
		return "", none, c.fail(err), false
	}
	fields, err := c.fields(operation, loc)
	if err != nil {
		return "", none, c.fail(err), false
	}
	write := core.CalendarWrite{Operation: operation, Answer: answer, Comment: c.v.text("commentaire"), //nolint:misspell // internal dest name
		SendAnswer: !c.v.flag("sans_envoyer_reponse"), Fields: fields} //nolint:misspell // internal dest name
	if c.event != nil {
		write.EventRef = c.event.Ref
	}
	text, err := core.CanonicalCalendarText(write)
	if err != nil {
		return "", none, c.fail(core.UnsealableCalendarRefusal(write, tr)), false
	}
	rendering := core.NewOrderedObject()
	if c.meeting != nil {
		rendering.Set("reunion", c.meetingValue(fields)) //nolint:misspell // internal key, translated at the boundary
	}
	return text, rendering, 0, true
}

// loadEvent reads the event the pre-flight is about, nil when it is not in the database.
func (c *confirmCall) loadEvent() error {
	if c.facts.EventID == nil {
		return nil
	}
	ev, err := c.native.db.AgendaEventByRef(context.Background(), strconv.FormatInt(*c.facts.EventID, 10))
	if errors.Is(err, store.ErrEventNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	c.event = &ev
	return nil
}

// readMeeting resolves the invitees given again for a meeting and checks they are exactly the declared ones; for any
// other operation the invitee options are refused.
func (c *confirmCall) readMeeting(operation string) error {
	tr := c.native.rt.tr
	if operation != core.CalendarMeeting {
		if len(c.v.all("invite")) > 0 || len(c.v.all("facultatif")) > 0 || c.v.flag("sans_teams") { //nolint:misspell // internal dest names
			return &core.AppError{Reason: tr.T("msg.services_agenda.invitee_options_meeting_only")}
		}
		return nil
	}
	meeting, err := c.resolveInvitees()
	if err != nil {
		return err
	}
	c.meeting = meeting
	return core.CheckConfirmInvitees(c.declared.Invitees, meeting.invitees, tr)
}

// fields are the fields of the operation, from the options given again.
func (c *confirmCall) fields(operation string, loc *time.Location) (core.CalendarFields, error) {
	tr := c.native.rt.tr
	args := calendarFieldArgs(c.v)
	switch operation {
	case core.CalendarMeeting:
		return core.MeetingFields(args, c.meeting.invitees, loc, tr)
	case core.CalendarCreate, core.CalendarModify:
		return core.BlockFields(operation, args, c.event != nil && c.event.Block, loc, tr)
	}
	return core.CalendarFields{}, nil
}

// resolveInvitees reads `--invitee` and `--optional` (an address, or a person of the database by id, slug or exact
// name: the address known for them, never guessed) into the invitees of a meeting (`resoudre_invites`).
func (c *confirmCall) resolveInvitees() (*meetingInvitees, error) {
	ctx := context.Background()
	tr := c.native.rt.tr
	names := map[string]core.MailRecipientDetail{}
	lists := map[string][]string{core.InviteeRequired: nil, core.InviteeOptional: nil}
	for _, source := range [][2]string{{core.InviteeRequired, "invite"}, {core.InviteeOptional, "facultatif"}} { //nolint:misspell // internal dest names
		role := source[0]
		for _, ref := range c.v.all(source[1]) {
			detail, err := c.native.db.ResolveMailRecipient(ctx, ref, tr)
			if err != nil {
				return nil, err
			}
			names[detail.Address] = detail
			lists[role] = append(lists[role], detail.Address)
		}
	}
	owner, err := c.native.db.AgendaOwnerAddresses(ctx)
	if err != nil {
		return nil, err
	}
	resolved := core.ResolveInvitees(lists[core.InviteeRequired], lists[core.InviteeOptional], owner, tr)
	if len(resolved.Errors) > 0 {
		return nil, &core.AppError{Reason: tr.T("msg.services_agenda.invitees_errors",
			core.StringParam("errors", strings.Join(resolved.Errors, tr.ListSeparator())))}
	}
	c.warnings = append(c.warnings, resolved.Removed...)
	if len(owner) == 0 {
		c.warnings = append(c.warnings, tr.T("msg.services_agenda.owner_address_unknown"))
	}
	return &meetingInvitees{invitees: resolved.Invitees, names: names, domains: core.DomainsOf(owner)}, nil
}

// meetingValue is what the meeting will send, to be read again (`rendu_reunion`).
func (c *confirmCall) meetingValue(fields core.CalendarFields) core.Value {
	return core.AgendaMeetingRenderValue(fields, c.meeting.names, c.meeting.domains, c.native.rt.loc, c.native.rt.tr)
}
