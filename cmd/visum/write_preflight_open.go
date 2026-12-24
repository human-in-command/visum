// The native `preflight open` command (ported from `cmd_ouvrir` of `assistant/services_preflight.py`: core opening
// plus chat, notes, reaction, new-chat/group, mail, and calendar openers). Only calls that must query an unported
// connector ability (such as on-demand calendar rereads on an m365/gmail account) hand over cleanly to Python
// before anything is written.
package main

import (
	"cmp"
	"context"
	"errors"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// preflightOpenDecl is the native `preflight open` verb declaration with all its CLI options.
func preflightOpenDecl() verbDecl {
	return verbDecl{
		internal: "preflight ouvrir", //nolint:misspell // internal command name, shared with Python
		decl: commandDecl{
			options: []optDecl{
				{flag: "--channel", dest: "canal", kind: optText, help: "arg.preflight ouvrir.canal"},                                        //nolint:misspell // internal dest name
				{flag: "--recipient", dest: "destinataire", kind: optAppendText, help: "arg.preflight ouvrir.destinataire"},                  //nolint:misspell // internal dest name
				{flag: "--conversation-title", dest: "titre_discussion", kind: optText, help: "arg.preflight ouvrir.titre-discussion"},       //nolint:misspell // internal dest name
				{flag: "--topic", dest: "sujet", kind: optText, help: "arg.preflight ouvrir.sujet"},                                          //nolint:misspell // internal dest name
				{flag: "--message", dest: "message", kind: optInt, help: "arg.preflight ouvrir.message"},                                     //nolint:misspell // internal dest name
				{flag: "--proposal", dest: "proposition", kind: optInt, help: "arg.preflight ouvrir.proposition"},                            //nolint:misspell // internal dest name
				{flag: "--action", dest: "action", kind: optChoice, choices: core.PreflightActions, help: "arg.action"},                      //nolint:misspell // internal dest name
				{flag: "--operation", dest: "operation", kind: optChoice, choices: agendaOperations, help: "arg.preflight ouvrir.operation"}, //nolint:misspell // internal dest name
				{flag: "--invitee", dest: "invite", kind: optAppendText, help: "arg.preflight ouvrir.invite"},                                //nolint:misspell // internal dest name
				{flag: "--optional", dest: "facultatif", kind: optAppendText, help: "arg.preflight ouvrir.facultatif"},                       //nolint:misspell // internal dest name
				{flag: "--no-teams", dest: "sans_teams", kind: optFlag, help: "arg.preflight ouvrir.sans-teams"},                             //nolint:misspell // internal dest name
				{flag: "--event", dest: "evenement", kind: optText, help: "arg.preflight ouvrir.evenement"},                                  //nolint:misspell // internal dest name
				{flag: "--answer", dest: "reponse", kind: optChoice, choices: agendaAnswers, help: "arg.preflight ouvrir.reponse"},           //nolint:misspell // internal dest name
				{flag: "--fields", dest: "champs", kind: optText, help: "arg.preflight ouvrir.champs"},                                       //nolint:misspell // internal dest name
				{flag: "--start", dest: "debut", kind: optText, help: "arg.preflight ouvrir.debut"},                                          //nolint:misspell // internal dest name
				{flag: "--end", dest: "fin", kind: optText, help: "arg.preflight open.end"},                                                  //nolint:misspell // internal dest name
				{flag: "--shown-as", dest: "montre_comme", kind: optText, help: "arg.preflight open.shown-as"},                               //nolint:misspell // internal dest name
				{flag: "--private", dest: "prive", kind: optFlag, help: "arg.preflight ouvrir.prive"},                                        //nolint:misspell // internal dest name
				{flag: "--day", dest: "journee", kind: optText, help: "arg.preflight ouvrir.journee"},                                        //nolint:misspell // internal dest name
				{flag: "--agenda", dest: "agenda", kind: optText, help: "arg.preflight ouvrir.agenda"},                                       //nolint:misspell // internal dest name
				{flag: "--space", dest: "espace", kind: optText, help: "arg.espace"},                                                         //nolint:misspell // internal dest name
				{flag: "--account", dest: "compte", kind: optText, help: "arg.compte"},                                                       //nolint:misspell // internal dest name
				{flag: "--connector", dest: "connecteur", kind: optText, help: "arg.connecteur"},                                             //nolint:misspell // internal dest name
				{flag: "--qualify-later", dest: "qualifier_plus_tard", kind: optFlag, help: "arg.qualifier-plus-tard"},                       //nolint:misspell // internal dest name
				{flag: "--mail-operation", dest: "mail_operation", kind: optChoice, choices: core.MailOperations, help: "arg.preflight ouvrir.mail-operation"},
				{flag: "--to", dest: "to", kind: optAppendText, help: "arg.to"},
				{flag: "--cc", dest: "cc", kind: optAppendText, help: "arg.preflight ouvrir.cc"},
				{flag: "--bcc", dest: "bcc", kind: optAppendText, help: "arg.preflight ouvrir.bcc"},
				{flag: "--attach", dest: "joindre", kind: optAppendText, help: "arg.preflight ouvrir.joindre"}, //nolint:misspell // internal dest name
				{flag: "--inline", dest: "inline", kind: optAppendText, help: "arg.preflight ouvrir.inline", metavar: "NAME=PATH"},
				{flag: "--commitment", dest: "engagement", kind: optChoice, choices: []string{core.CommitmentYes, core.CommitmentNo}, help: "arg.preflight ouvrir.engagement"},
			},
		},
		native: preflightOpenVerb,
	}
}

var (
	agendaOperations = []string{"repondre", "creer", "modifier", "supprimer", "reunion"} //nolint:misspell // internal values shared with Python
	agendaAnswers    = []string{"accepter", "decliner", "provisoire"}                    //nolint:misspell // internal values shared with Python
)

// preflightOpenRun carries the state of one native `preflight open` invocation.
type preflightOpenRun struct {
	native   nativeRead
	v        *leafValues
	internal string
	wantJSON bool
	stdout   io.Writer
	stderr   io.Writer

	warnings           []string
	channelRef         string
	channel            *store.PreflightChannelFull
	msg                *store.PreflightMessageRow
	action             string
	newChatRender      *core.Value
	source             messageSource
	activeSystem       string
	needConfirmMembers bool
	mailPrep           *core.MailOpenPrepared
	mailLines          []core.MailRecipientDetail
	agendaPrep         *core.AgendaOpenPrepared
	defaultTopic       bool
	agendaDefaultTopic string
	agendaDefaultRecip []string
	seal               core.TargetSeal // of a pre-flight the seal lets pass
	inlineImages       []core.InspectedAttachment
	attachmentsJSON    *string

	bound             *core.BoundProposal // the decided proposal of `--proposal`, with the text it binds
	proposalMessageID *int64
	proposalChannelID *int64
	inferredTopic     string
	hiddenTopic       *store.PreflightTopicRow // the topic of the message when the key may not name it
	inferredRecip     []string
}

func (r *preflightOpenRun) fail(err error) int {
	return writeAppFailure(r.native, r.internal, err, r.wantJSON, r.stdout, r.stderr)
}

func (r *preflightOpenRun) failStore(err error) int {
	return failUsage(r.native, r.internal, err.Error(), r.wantJSON, r.stdout, r.stderr)
}

// preflightOpenVerb answers `preflight open` (`cmd_ouvrir`).
func preflightOpenVerb(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) int {
	run := &preflightOpenRun{native: native, v: v, internal: internal, wantJSON: wantJSON, stdout: stdout, stderr: stderr}
	return run.execute()
}

func (r *preflightOpenRun) inputTexts() []string {
	texts := []string{
		r.v.text("canal"), r.v.text("sujet"), r.v.text("titre_discussion"), //nolint:misspell // internal dest names
		r.v.text("compte"), r.v.text("espace"), r.v.text("connecteur"), //nolint:misspell // internal dest names
		r.v.text("evenement"), r.v.text("debut"), r.v.text("fin"), //nolint:misspell // internal dest names
		r.v.text("montre_comme"), r.v.text("journee"), r.v.text("agenda"), r.v.text("champs"), //nolint:misspell // internal dest names
	}
	texts = append(texts, r.v.all("destinataire")...) //nolint:misspell // internal dest name
	texts = append(texts, r.v.all("to")...)
	texts = append(texts, r.v.all("cc")...)
	texts = append(texts, r.v.all("bcc")...)
	texts = append(texts, r.v.all("joindre")...) //nolint:misspell // internal dest name
	texts = append(texts, r.v.all("inline")...)
	texts = append(texts, r.v.all("invite")...)
	texts = append(texts, r.v.all("facultatif")...) //nolint:misspell // internal dest name
	return texts
}

func (r *preflightOpenRun) execute() int {
	ctx := context.Background()
	explicitAction := r.v.choice("action")
	mailOp := r.v.choice("mail_operation")
	for _, text := range r.inputTexts() {
		if !isStorableArg(text) {
			return r.failStore(errors.New("invalid UTF-8 in argument"))
		}
	}
	if code, done := r.readBoundProposal(ctx); done {
		return code
	}
	if err := r.requireUnclaimedTarget(ctx); err != nil {
		return r.fail(err)
	}
	if code, done := r.resolveTargetAndCheckNative(ctx, explicitAction, mailOp); done {
		return code
	}
	if r.bound != nil && r.action != core.PreflightActionMessage && r.action != core.PreflightActionMail {
		return r.fail(&core.AppError{Reason: r.native.rt.tr.T("msg.services_preflight.proposal_needs_text_action")})
	}
	if code, done := r.checkInlineImages(); done {
		return code
	}
	if r.action == core.PreflightActionAgenda {
		if code, done := r.resolveAgendaAndCheckNative(ctx); done {
			return code
		}
	}
	topic, topicText, people, pids, code, done := r.validateDeclarationAndRecipients(ctx)
	if done {
		return code
	}
	// before anything is read about them or stored (#931)
	target, err := r.sealedTargetOfPreflight(ctx, pids)
	if err != nil {
		return r.fail(err)
	}
	seal, err := refuseSealedTarget(ctx, r.native.db, target, r.native.rt.tr)
	if err != nil {
		return r.fail(err)
	}
	r.seal = seal
	r.warnings = append(r.warnings, sealedWarnings(seal, r.native.rt.tr)...)
	return r.buildAndPersist(ctx, topic, topicText, people, pids)
}

func (r *preflightOpenRun) resolveTargetAndCheckNative(ctx context.Context, explicitAction, mailOp string) (int, bool) {
	r.channelRef = r.v.text("canal") //nolint:misspell // internal dest name
	msgID, hasMsg := r.v.intValue("message")
	hasMsg = hasMsg && msgID != 0
	inlineVals := r.v.all("inline")
	if r.proposalMessageID != nil {
		if hasMsg && msgID != *r.proposalMessageID {
			return r.proposalElsewhere(), true
		}
		msgID, hasMsg = *r.proposalMessageID, true
	}
	if r.proposalMessageID == nil && r.proposalChannelID != nil && r.channelRef == "" {
		r.channelRef = strconv.FormatInt(*r.proposalChannelID, 10)
	}

	if r.channelRef == "" && !hasMsg && explicitAction == core.PreflightActionMessage {
		return r.resolveNewChatAndCheckNative(ctx, inlineVals)
	}
	if code, done := r.resolveExistingChannelAndMessage(ctx, hasMsg, msgID); done {
		return code, true
	}
	if r.proposalMessageID == nil && r.proposalChannelID != nil && r.channel != nil && r.channel.ID != *r.proposalChannelID {
		return r.proposalElsewhere(), true
	}
	r.action = explicitAction
	if r.action == "" {
		if mailOp != "" {
			r.action = core.PreflightActionMail
		} else if r.channel != nil {
			r.action = core.DefaultPreflightAction(r.channel.Type)
		}
	}
	if mailOp != "" {
		return r.resolveMailOpAndCheckNative(ctx, mailOp)
	}
	if r.action == core.PreflightActionMail && r.hasMailOnlyOptions() {
		return r.fail(&core.AppError{Reason: r.native.rt.tr.T("msg.services_preflight.mail_options_need_operation")}), true
	}
	hasInline := len(inlineVals) > 0 && r.action == core.PreflightActionMessage
	if r.channel != nil {
		guarded, err := r.native.db.HasExactMembersGuard(ctx, r.channel.ID)
		if err != nil {
			return r.failStore(err), true
		}
		r.needConfirmMembers = core.ShouldConfirmMembers(r.action, r.channel.Type, r.channel.Ref, true, guarded)
	}
	if err := r.resolveConnectorAvailability(ctx, hasInline); err != nil {
		return r.fail(err), true
	}
	return 0, false
}

func (r *preflightOpenRun) hasMailOnlyOptions() bool {
	return len(r.v.all("to")) > 0 || len(r.v.all("cc")) > 0 || len(r.v.all("bcc")) > 0 ||
		len(r.v.all("joindre")) > 0 || len(r.v.all("inline")) > 0 //nolint:misspell // internal dest name
}

func (r *preflightOpenRun) resolveMailOpAndCheckNative(ctx context.Context, mailOp string) (int, bool) {
	if r.action != core.PreflightActionMail {
		return r.fail(&core.AppError{Reason: r.native.rt.tr.T("msg.services_preflight.mail_operation_needs_action")}), true
	}
	plan, err := planMailOpen(ctx, r.native, r.v, mailOp, r.msg, r.channel)
	if err != nil {
		return r.fail(err), true
	}
	outcome, err := executeMailOpen(ctx, r.native, r.v, plan)
	if err != nil {
		return r.fail(err), true
	}
	r.channel = outcome.channel
	r.channelRef = strconv.FormatInt(outcome.channel.ID, 10)
	r.msg = outcome.msg
	prep := outcome.prepared
	r.mailPrep = &prep
	r.mailLines = outcome.lines
	r.warnings = append(r.warnings, outcome.warnings...)
	return 0, false
}

func (r *preflightOpenRun) resolveNewChatAndCheckNative(ctx context.Context, inlineVals []string) (int, bool) {
	plan, err := planNewChat(ctx, r.native, r.v)
	if err != nil {
		return r.fail(err), true
	}
	hasInline := len(inlineVals) > 0
	ch, render, warns, err := materializeNewChat(ctx, r.native, plan)
	if err != nil {
		return r.fail(err), true
	}
	r.channel = ch
	r.channelRef = strconv.FormatInt(ch.ID, 10)
	r.action = core.PreflightActionMessage
	r.newChatRender = &render
	r.warnings = append(r.warnings, warns...)
	if hasInline {
		src, serr := resolveMessageSource(ctx, r.native, store.PreflightFacts{ChannelID: &ch.ID})
		if serr != nil {
			return r.failStore(serr), true
		}
		if src.ConfigErr != nil {
			return r.fail(src.ConfigErr), true
		}
		r.source = src
	}
	return 0, false
}

func (r *preflightOpenRun) resolveExistingChannelAndMessage(ctx context.Context, hasMsg bool, msgID int64) (int, bool) {
	tr := r.native.rt.tr
	if r.channelRef != "" {
		ch, err := r.native.db.FindPreflightChannel(ctx, r.channelRef, tr)
		if err != nil {
			return r.fail(err), true
		}
		r.channel = ch
	}
	if hasMsg {
		msg, err := r.native.db.FindPreflightMessage(ctx, msgID, tr)
		if err != nil {
			return r.fail(err), true
		}
		r.msg = msg
		msgCh, err := r.native.db.PreflightChannelFullOf(ctx, msg.ChannelID)
		if err != nil {
			return r.failStore(err), true
		}
		if r.channel == nil {
			r.channel = msgCh
			r.channelRef = strconv.FormatInt(msgCh.ID, 10)
		} else if r.channel.ID != msgCh.ID {
			return r.fail(&core.AppError{Reason: tr.T("msg.services_preflight.channel_mismatch",
				core.IntParam("canal", r.channel.ID), core.IntParam("message", msg.ID),
				core.IntParam("canal_message", msgCh.ID))}), true //nolint:misspell // catalogue params shared with Python
		}
	}
	return 0, false
}

func (r *preflightOpenRun) resolveConnectorAvailability(ctx context.Context, hasInline bool) error {
	if !r.needConfirmMembers && !hasInline {
		return nil
	}
	if err := checkSpacesReadable(ctx, r.native); err != nil {
		return err
	}
	if r.channel != nil {
		src, err := resolveMessageSource(ctx, r.native, store.PreflightFacts{ChannelID: &r.channel.ID})
		if err != nil {
			return err
		}
		if src.ConfigErr != nil {
			return src.ConfigErr
		}
		r.source = src
		return nil
	}
	sys, _, err := resolveReactionSource(ctx, r.native)
	if err != nil {
		return err
	}
	r.activeSystem = sys
	return nil
}

func (r *preflightOpenRun) inlineCapabilities(ctx context.Context) (core.ConnectorCapabilities, int, bool) {
	activeSys, err := activeConnectorName(ctx, r.native)
	if err != nil {
		return core.ConnectorCapabilities{}, r.failStore(err), true
	}
	if r.channel == nil {
		_, caps, _, fatalErr := openWithFallback(r.native, r.activeSystem, activeSys, nil)
		if fatalErr != nil {
			return core.ConnectorCapabilities{}, r.fail(fatalErr), true
		}
		return caps, 0, false
	}
	if r.source.ChooseErr != nil && slices.Contains(plainTextConnectors, r.source.Provider) {
		return core.ConnectorCapabilities{}, r.fail(r.source.ChooseErr), true
	}
	_, caps, _, fatalErr := openWithFallback(r.native, r.source.Provider, activeSys, r.source.Account)
	if fatalErr != nil {
		return core.ConnectorCapabilities{}, r.fail(fatalErr), true
	}
	return caps, 0, false
}

func (r *preflightOpenRun) checkInlineImages() (int, bool) {
	if r.mailPrep != nil {
		return 0, false
	}
	inlineVals := r.v.all("inline")
	if len(inlineVals) == 0 {
		return 0, false
	}
	tr := r.native.rt.tr
	if r.action != core.PreflightActionMessage {
		return r.fail(&core.AppError{Reason: tr.T("msg.services_preflight.inline_needs_message_or_mail")}), true
	}
	caps, code, done := r.inlineCapabilities(context.Background())
	if done {
		return code, true
	}
	home, _ := os.UserHomeDir()
	images, refusals := inspectInlineImages(inlineVals, mailForbiddenExtensions(r.native.conf), home, tr)
	if len(images) > 0 && (caps.PlainTextOnly || !caps.ChatImages) {
		refusals = append(refusals, core.ChatInlineUnsupportedRefusal(cmp.Or(caps.Label, caps.Source), tr))
	}
	if len(refusals) > 0 {
		return r.fail(core.NewRefusals(refusals...)), true
	}
	r.inlineImages = core.NumberHostedImages(images)
	if len(r.inlineImages) > 0 {
		dbJSON, err := core.AttachmentDBJSON(r.inlineImages)
		if err != nil {
			return r.failStore(err), true
		}
		r.attachmentsJSON = &dbJSON
	}
	return 0, false
}

func (r *preflightOpenRun) resolveAgendaAndCheckNative(ctx context.Context) (int, bool) {
	tr := r.native.rt.tr
	plan, code, done := planAgendaOpen(ctx, r.native, r.v, r.internal, r.wantJSON, r.stdout, r.stderr)
	if done {
		return code, true
	}
	outcome, err := executeAgendaOpen(ctx, r.native, plan)
	if err != nil {
		return r.fail(err), true
	}
	if r.channel == nil {
		r.channel = outcome.channel
	}
	if r.channelRef == "" && r.channel != nil {
		r.channelRef = strconv.FormatInt(r.channel.ID, 10)
	}
	r.defaultTopic = r.v.text("sujet") == "" //nolint:misspell // internal dest name
	r.agendaDefaultTopic = "agenda : " + outcome.prepared.Operation
	r.agendaDefaultRecip = outcome.prepared.DefaultRecipients
	prep := outcome.prepared
	r.agendaPrep = &prep
	r.warnings = append(r.warnings, outcome.warnings...)
	if r.v.choice("engagement") == core.CommitmentNo {
		if refusals := core.CalendarOpeningRefusals(core.CommitmentNo, prep.Commitment, tr); len(refusals) > 0 {
			return r.fail(core.NewRefusals(refusals...)), true
		}
	}
	return 0, false
}

func (r *preflightOpenRun) effectiveTopic() string {
	if raw := r.v.text("sujet"); raw != "" { //nolint:misspell // internal dest name
		return raw
	}
	return cmp.Or(r.inferredTopic, r.agendaDefaultTopic)
}

func (r *preflightOpenRun) effectiveRecipients() []string {
	if r.mailPrep != nil {
		out := make([]string, len(r.mailLines))
		for i, line := range r.mailLines {
			out[i] = line.Address
		}
		return out
	}
	if raw := r.v.all("destinataire"); len(raw) > 0 { //nolint:misspell // internal dest name
		return raw
	}
	if len(r.inferredRecip) > 0 {
		return r.inferredRecip
	}
	return r.agendaDefaultRecip
}

func (r *preflightOpenRun) validateDeclarationAndRecipients(ctx context.Context) (*store.PreflightTopicRow, string,
	[]store.PreflightPersonRow, []int64, int, bool) {
	tr := r.native.rt.tr
	if err := r.inferFromTarget(ctx); err != nil {
		return nil, "", nil, nil, r.fail(err), true
	}
	rawTopic := r.effectiveTopic()
	topic, topicText, err := r.native.db.FindPreflightTopic(ctx, rawTopic)
	if err != nil {
		return nil, "", nil, nil, r.failStore(err), true
	}
	// the message's own topic the key may not name: it is known, not one to scope
	if topic == nil && r.hiddenTopic != nil && rawTopic == r.hiddenTopic.Label {
		topic = r.hiddenTopic
	}
	var msgIDPtr *int64
	if r.msg != nil {
		id := r.msg.ID
		msgIDPtr = &id
	}
	declAction := r.action
	if declAction == "" {
		declAction = "None"
	}
	declRecipients := r.effectiveRecipients()
	declErrs, declWarns := core.ValidatePreflightDeclaration(core.PreflightDeclaration{
		Channel: r.channelRef, Recipients: declRecipients,
		Topic: rawTopic, TopicKnown: topic != nil,
		Commitment: r.v.choice("engagement"), Action: declAction, MessageID: msgIDPtr,
	}, tr)
	if len(declErrs) > 0 {
		reason := tr.T("msg.services_preflight.incomplete_declaration",
			core.StringParam("erreurs", strings.Join(declErrs, tr.ListSeparator()))) + "\n" + core.CommitmentReminder(tr)
		failure := &core.AppError{Reason: reason}
		if c := r.v.choice("engagement"); c != core.CommitmentYes && c != core.CommitmentNo {
			failure.Fix = tr.T("msg.services_preflight.commitment_fix")
		}
		return nil, "", nil, nil, r.fail(failure), true
	}
	if !core.IsChannelTypeAllowedForAction(r.action, r.channel.Type) {
		expected := strings.Join(core.AllowedChannelTypesForAction(r.action), ", ")
		return nil, "", nil, nil, r.fail(&core.AppError{Reason: tr.T("msg.services_preflight.action_wrong_channel_type",
			core.StringParam("action", r.action), core.StringParam("type", r.channel.Type),
			core.StringParam("attendu", expected))}), true //nolint:misspell // catalogue param shared with Python
	}
	if r.msg != nil && r.msg.ChannelID != r.channel.ID {
		return nil, "", nil, nil, r.fail(&core.AppError{Reason: tr.T("msg.services_preflight.message_not_in_channel",
			core.IntParam("message", r.msg.ID), core.IntParam("canal", r.channel.ID))}), true //nolint:misspell // catalogue param shared with Python
	}
	if r.action == core.PreflightActionReaction && r.msg.RefMessage == "" {
		return nil, "", nil, nil, r.fail(&core.AppError{Reason: tr.T("msg.services_preflight.message_without_remote_id",
			core.IntParam("message", r.msg.ID))}), true
	}
	people, pids, err := r.resolveRecipients(ctx)
	if err != nil {
		return nil, "", nil, nil, r.fail(err), true
	}
	r.warnings = append(r.warnings, declWarns...)
	return topic, topicText, people, pids, 0, false
}

func (r *preflightOpenRun) resolveRecipients(ctx context.Context) ([]store.PreflightPersonRow, []int64, error) {
	tr := r.native.rt.tr
	var people []store.PreflightPersonRow
	seen := map[int64]bool{}
	if r.mailPrep != nil {
		for _, line := range r.mailLines {
			if line.PersonID == nil || seen[*line.PersonID] {
				continue
			}
			pe, err := r.native.db.PreflightPersonByID(ctx, *line.PersonID)
			if err != nil {
				return nil, nil, err
			}
			if pe != nil {
				seen[pe.ID] = true
				people = append(people, *pe)
			}
		}
	} else {
		for _, ref := range r.effectiveRecipients() {
			pe, err := r.native.db.ResolvePersonExact(ctx, ref, tr)
			if err != nil {
				return nil, nil, err
			}
			if !seen[pe.ID] {
				seen[pe.ID] = true
				people = append(people, *pe)
			}
		}
	}
	var pids []int64
	for _, pe := range people {
		if !pe.IsOwner {
			pids = append(pids, pe.ID)
		}
	}
	if len(pids) == 0 && r.action == core.PreflightActionMessage && r.mailPrep == nil {
		for _, pe := range people {
			pids = append(pids, pe.ID)
		}
	}
	return people, pids, nil
}
