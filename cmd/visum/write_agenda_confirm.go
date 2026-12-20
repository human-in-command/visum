// The native `agenda confirm` (ported from `cmd_confirmer` of `assistant/services_agenda.py`): it confirms a calendar
// pre-flight by binding the canonical text of the operation it declared, with the parameters given again here. What
// the pre-flight declared is read from its stored context; a pre-flight that cannot be read, or an operation nobody
// can seal, is handed to Python before anything is written.
package main

import (
	"context"
	"errors"
	"io"
	"slices"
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
				{flag: "--answer", dest: "reponse", kind: optChoice, choices: core.CalendarAnswers},        //nolint:misspell // internal dest name
				{flag: "--comment", dest: "commentaire", kind: optText},                                    //nolint:misspell // internal dest name
				{flag: "--no-reply-send", dest: "sans_envoyer_reponse", kind: optFlag},                     //nolint:misspell // internal dest name
				{flag: "--topic", dest: "sujet", kind: optText},                                            //nolint:misspell // internal dest name
				{flag: "--start", dest: "debut", kind: optText},                                            //nolint:misspell // internal dest name
				{flag: "--end", dest: "fin", kind: optText},                                                //nolint:misspell // internal dest name
				{flag: "--body", dest: "corps", kind: optText},                                             //nolint:misspell // internal dest name
				{flag: "--location", dest: "lieu", kind: optText},                                          //nolint:misspell // internal dest name
				{flag: "--shown-as", dest: "montre_comme", kind: optChoice, choices: core.CalendarShownAs}, //nolint:misspell // internal dest name
				{flag: "--private", dest: "prive", kind: optFlag},                                          //nolint:misspell // internal dest name
				{flag: "--day", dest: "journee", kind: optText},                                            //nolint:misspell // internal dest name
				{flag: "--agenda", dest: "agenda", kind: optText},                                          //nolint:misspell // internal dest name
				{flag: "--invitee", dest: "invite", kind: optAppendText},                                   //nolint:misspell // internal dest name
				{flag: "--optional", dest: "facultatif", kind: optAppendText},                              //nolint:misspell // internal dest name
				{flag: "--no-teams", dest: "sans_teams", kind: optFlag},                                    //nolint:misspell // internal dest name
				{flag: "--seen", dest: "vu", kind: optText},                                                //nolint:misspell // internal dest name
			},
			positionals: []posDecl{{name: "reference", required: true}},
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
	names    map[string]string
	domains  []string
}

// agendaConfirmVerb answers `agenda confirm` (`cmd_confirmer`).
func agendaConfirmVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	ctx := context.Background()
	ref := v.pos(0)
	facts, err := native.db.PreflightFactsOf(ctx, ref)
	if err != nil {
		return preflightLookupFailure(native, v, internal, ref, err, wantJSON, stdout, stderr)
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
		return handToPython(native, v, stdout, stderr)
	}
	call.declared = core.ReadDeclaredCalendar(stored)
	text, data, code, ok := call.canonicalText()
	if !ok {
		return code
	}
	if !core.ConfirmsNatively(core.ConfirmFacts{Action: facts.Action, MailOperation: facts.MailOperation,
		ChannelType: facts.ChannelType, Text: text, Seen: v.text("vu"), Readable: true}) { //nolint:misspell // internal dest name
		return handToPython(native, v, stdout, stderr)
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
		return "", none, handToPython(c.native, c.v, c.stdout, c.stderr), false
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

// ownerAddresses are the addresses of the owner without a call to the account (`adresses_titulaire`): the setting the
// collection keeps, then the mail identities of the owner.
func ownerAddresses(native nativeRead) ([]string, error) {
	ctx := context.Background()
	set := map[string]bool{}
	setting, _, err := native.db.Setting(ctx, "adresses_titulaire")
	if err != nil {
		return nil, err
	}
	for _, address := range strings.Split(strings.ToLower(setting), ",") {
		if strings.TrimSpace(address) != "" {
			set[address] = true
		}
	}
	identities, err := native.db.OwnerMailAddressesInDB(ctx)
	if err != nil {
		return nil, err
	}
	for _, address := range identities {
		set[strings.TrimSpace(strings.ToLower(address))] = true
	}
	out := make([]string, 0, len(set))
	for address := range set {
		out = append(out, address)
	}
	slices.Sort(out)
	return out, nil
}

// resolveInvitees reads `--invitee` and `--optional` (an address, or a person of the database by id, slug or exact
// name: the address known for them, never guessed) into the invitees of a meeting (`resoudre_invites`).
func (c *confirmCall) resolveInvitees() (*meetingInvitees, error) {
	ctx := context.Background()
	tr := c.native.rt.tr
	names := map[string]string{}
	lists := map[string][]string{core.InviteeRequired: nil, core.InviteeOptional: nil}
	for _, source := range [][2]string{{core.InviteeRequired, "invite"}, {core.InviteeOptional, "facultatif"}} { //nolint:misspell // internal dest names
		role := source[0]
		for _, ref := range c.v.all(source[1]) {
			detail, err := c.native.db.ResolveMailRecipient(ctx, ref, tr)
			if err != nil {
				return nil, err
			}
			names[detail.Address] = detail.Name
			lists[role] = append(lists[role], detail.Address)
		}
	}
	owner, err := ownerAddresses(c.native)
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

// meetingValue is what the meeting will send, to be read again (`rendu_reunion`): subject, local hours, the exact
// participants with their role and whether they are outside the domain of the owner, body, place, Teams link.
func (c *confirmCall) meetingValue(fields core.CalendarFields) core.Value {
	tr := c.native.rt.tr
	outside := map[string]bool{}
	for _, invitee := range core.InviteesOutside(fields.Invitees, c.meeting.domains) {
		outside[invitee.Address] = true
	}
	people := make([]core.Value, len(fields.Invitees))
	for i, invitee := range fields.Invitees {
		name := c.meeting.names[invitee.Address]
		if name == "" {
			name = invitee.Address
		}
		people[i] = objectOf(
			fld("adresse", core.StringValue(invitee.Address)), //nolint:misspell // internal key, translated at the boundary
			fld("role", core.StringValue(invitee.Role)),
			fld("nom", core.StringValue(name)),                            //nolint:misspell // internal key, translated at the boundary
			fld("hors_domaine", core.BoolValue(outside[invitee.Address])), //nolint:misspell // internal key, translated at the boundary
		)
	}
	schedule := core.NullValue()
	if fields.Start != nil && fields.End != nil {
		schedule = core.StringValue(localInstant(*fields.Start, c.native) + " -> " + localInstant(*fields.End, c.native))
	}
	teams := tr.T("msg.services_agenda.teams_no")
	if fields.Teams != nil && *fields.Teams {
		teams = tr.T("msg.services_agenda.teams_yes")
	}
	return objectOf(
		fld("objet", nullableTextValue(fields.Subject)),        //nolint:misspell // internal key, translated at the boundary
		fld("horaire_paris", schedule),                         //nolint:misspell // internal key, translated at the boundary
		fld("participants", core.ListValue(people)),            //nolint:misspell // internal key, translated at the boundary
		fld("corps", nullableTextValue(fields.Body)),           //nolint:misspell // internal key, translated at the boundary
		fld("lieu", nullableTextValue(fields.Location)),        //nolint:misspell // internal key, translated at the boundary
		fld("montre_comme", nullableTextValue(fields.ShownAs)), //nolint:misspell // internal key, translated at the boundary
		fld("lien_teams", core.StringValue(teams)),             //nolint:misspell // internal key, translated at the boundary
	)
}
