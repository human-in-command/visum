package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

func (r *preflightOpenRun) buildAndPersist(ctx context.Context, topic *store.PreflightTopicRow, topicText string,
	people []store.PreflightPersonRow, pids []int64) int {
	tr := r.native.rt.tr
	now := nowISO(r.native)
	commitment := r.v.choice("engagement")
	var topicID *int64
	if topic != nil {
		id := topic.ID
		topicID = &id
	}
	defaultMark := ""
	if r.native.conf != nil {
		defaultMark = r.native.conf.Opt("general", core.KeyDefaultMark) //nolint:misspell // INI key shared with Python
	}
	isMail := r.mailPrep != nil
	mailOp := ""
	if isMail {
		mailOp = r.mailPrep.Operation
	}
	modePIDs := pids
	if r.agendaPrep != nil {
		modePIDs = r.agendaPrep.ModePIDs
	}
	modeRes, err := r.native.db.PreflightModeFor(ctx, *r.channel, modePIDs, topicID, r.msg, r.action,
		isMail, defaultMark, now, r.native.rt.loc, tr)
	if err != nil {
		return r.failStore(err)
	}
	if r.agendaPrep != nil {
		modeRes.Mode = core.CalendarModeFor(modeRes.Mode, r.agendaPrep.Commitment.Required,
			r.agendaPrep.Operation, r.agendaPrep.Event, tr)
		if modeRes, err = heldByAttendees(ctx, r.native, modeRes, agendaJudged{
			channel: *r.channel, contacts: r.agendaPrep.Contacts, operation: r.agendaPrep.Operation,
			required: r.agendaPrep.Commitment.Required, event: r.agendaPrep.Event,
			topicID: topicID, msg: r.msg, mark: defaultMark, now: now,
		}); err != nil {
			return r.failStore(err)
		}
		modeRes.Mode = core.HoldPartialInvitees(modeRes.Mode, r.agendaPrep.Partial, tr)
		modeRes.Mode = core.HoldUnknownOrganizer(modeRes.Mode, r.agendaPrep.Operation,
			r.agendaPrep.OrganizerUnknown, tr)
	}
	neverDefault, neverRule := modeRes.Mode.NeverCause()
	refusals := core.CommitmentRefusals(core.CommitmentCheck{
		Action: r.action, Commitment: commitment, Mandate: modeRes.CommitmentMandate, Send: modeRes.Mode.Send,
		NeverDefault: neverDefault, NeverRuleID: neverRule,
	}, tr)
	agreementExpected := len(refusals) > 0 && core.MayAwaitAgreement(r.action, modeRes.Mode.Send, mailOp)
	if len(refusals) > 0 && !agreementExpected {
		return r.fail(core.NewRefusals(refusals...))
	}
	bundle, err := r.native.db.PreflightContextData(ctx, store.PreflightContextInput{
		Channel:        *r.channel,
		People:         people,
		PersonIDs:      pids,
		TopicID:        topicID,
		Message:        r.msg,
		Action:         r.action,
		IsMail:         isMail,
		MailRecipients: r.mailLines,
		Now:            now,
		FreshnessMin:   freshnessThreshold(r.native.conf),
		SupportsChats:  connectorSupportsChats(tr, r.native.conf),
		Location:       r.native.rt.loc,
		Translator:     tr,
	})
	if err != nil {
		return r.failStore(err)
	}
	groupMembers, code, done := r.readGroupMembers(ctx)
	if done {
		return code
	}
	modeRes.Mode = core.SealedSendMode(modeRes.Mode, r.seal)
	alerts, toAsk := r.assembleAlerts(topic, topicText, modeRes.Mode, bundle, agreementExpected)
	if r.bound != nil {
		reply, err := r.native.db.LaterReply(ctx, r.bound.ID)
		if err != nil {
			return r.failStore(err)
		}
		if reply != nil {
			alerts = core.SortPreflightAlerts(append(alerts, core.ReplyAlreadySentAlert(*reply, r.native.rt.loc, tr)))
		}
	}
	if r.msg != nil {
		reserved, err := r.native.db.ReservedTopics(ctx, 0, &r.msg.ID)
		if err != nil {
			return r.failStore(err)
		}
		alerts = core.WithReserveAlerts(alerts, reserved, tr)
	}
	if r.msg != nil && (r.action == core.PreflightActionMessage || r.action == core.PreflightActionMail) {
		unconfirmed, err := r.native.db.UnconfirmedTopic(ctx, r.msg)
		if err != nil {
			return r.failStore(err)
		}
		alerts = core.WithUnconfirmedTopicAlert(alerts, r.msg.ID, unconfirmed, topicID, tr)
	}
	qualReq, qualDeferred, code, done := r.checkQualification(topic, topicText, bundle)
	if done {
		return code
	}
	caseIDs := make([]int64, len(bundle.Cases))
	for i, c := range bundle.Cases {
		caseIDs[i] = c.ID
	}
	moments := []string{"writing"}
	if r.action == core.PreflightActionAgenda {
		moments = []string{"writing", "meeting"}
	}
	toKnow := r.native.db.PreflightToKnow(ctx, store.PreflightToKnowOptions{
		Channel: *r.channel, PIDs: pids, TopicID: topicID, Message: r.msg,
		CaseIDs: caseIDs, Moments: moments, NowISO: now, Location: r.native.rt.loc,
	}, tr)
	r.warnings = append(r.warnings, toKnow.Warnings...)

	return r.insertAndRender(ctx, openRenderInput{
		now: now, commitment: commitment, topic: topic, topicText: topicText, topicID: topicID,
		people: people, modeRes: modeRes, bundle: bundle, groupMembers: groupMembers,
		alerts: alerts, toAsk: toAsk, qualReq: qualReq, qualDeferred: qualDeferred, toKnow: toKnow,
	})
}

func (r *preflightOpenRun) readGroupMembers(ctx context.Context) (core.Value, int, bool) {
	if !r.needConfirmMembers {
		return core.NullValue(), 0, false
	}
	tr := r.native.rt.tr
	if r.source.ChooseErr != nil && slices.Contains(plainTextConnectors, r.source.Provider) {
		r.warnings = append(r.warnings, tr.T("msg.services_preflight.members_not_read",
			core.StringParam("erreur", r.source.ChooseErr.Error())))
		return core.NullValue(), 0, false
	}
	activeSys, err := activeConnectorName(ctx, r.native)
	if err != nil {
		return core.NullValue(), r.failStore(err), true
	}
	var conn core.ConnectorRead
	if r.source.Provider == "" {
		conn, err = openNamedConnector(r.native, activeSys, nil)
	} else {
		conn, err = openMessageConnector(r.native, r.source)
		// a reaction stays on the connector of its conversation, whatever that connector's failure
		if err != nil && r.action != core.PreflightActionReaction && r.source.Provider != activeSys &&
			r.native.db.Reach() == nil { // the fallback names no account (#794)
			var ae *core.AppError
			if errors.As(err, &ae) && ae.Code == core.CodeConfigInvalid {
				conn, err = openNamedConnector(r.native, activeSys, nil)
			}
		}
	}
	if err != nil {
		var ext *core.ConnectorError
		if errors.As(err, &ext) {
			r.warnings = append(r.warnings, tr.T("msg.services_preflight.members_not_read",
				core.StringParam("erreur", ext.Error())))
			return core.NullValue(), 0, false
		}
		return core.NullValue(), r.fail(err), true
	}
	raw, readErr := conn.ChatMembers(ctx, r.channel.Ref)
	if readErr != nil {
		var ext *core.ConnectorError
		if !errors.As(readErr, &ext) {
			return core.NullValue(), r.failStore(readErr), true
		}
		r.warnings = append(r.warnings, tr.T("msg.services_preflight.members_not_read",
			core.StringParam("erreur", ext.Error())))
		return core.NullValue(), 0, false
	}
	return stringListValue(core.MemberLabels(raw)), 0, false
}

// nil when the send obeys the declared topic or no message is answered.
func (r *preflightOpenRun) undrivenTopic(topic *store.PreflightTopicRow) *core.UndrivenTopic {
	if topic == nil || r.msg == nil || r.action != core.PreflightActionMessage ||
		core.DeclaredTopicDrives(topic.ID, r.msg.TopicID, r.msg.TopicSource) {
		return nil
	}
	return &core.UndrivenTopic{MessageID: r.msg.ID, Slug: topic.Slug}
}

func (r *preflightOpenRun) assembleAlerts(topic *store.PreflightTopicRow, topicText string, mode core.SendMode,
	bundle store.PreflightContextBundle, agreementExpected bool) ([]core.PreflightAlert, []string) {
	tr := r.native.rt.tr
	var pfTopic *core.PreflightTopic
	freeTopic := topicText
	if topic != nil {
		pfTopic = &core.PreflightTopic{Label: topic.Label, Perimeter: topic.Perimeter}
		freeTopic = ""
	}
	alertsAction := r.action
	if r.mailPrep != nil {
		alertsAction = "mail_op"
	}
	alerts, toAsk := core.PreflightAlerts(core.PreflightContext{
		Mode: mode, AutoSuspended: bundle.AutoSuspended, Topic: pfTopic, FreeTopic: freeTopic,
		UndrivenTopic: r.undrivenTopic(topic),
		Action:        alertsAction, ChannelType: r.channel.Type, People: bundle.AlertPeople, Cases: bundle.Cases,
		ExtraRecipients: bundle.ExtraRecipients, MissingRecipients: bundle.MissingRecipients,
		GuardTypes: bundle.GuardTypes,
	}, tr)
	if r.msg != nil && (r.action == core.PreflightActionMessage || r.action == core.PreflightActionMail) {
		if len(bundle.OwnerReactions) > 0 {
			alerts = append([]core.PreflightAlert{{
				Code:     core.AlertCodeReactionDuTitulaire,
				Severity: core.AlertAttention,
				Text: tr.T("msg.services_preflight.owner_already_reacted",
					core.StringParam("reactions", core.OwnerReactionsText(bundle.OwnerReactions, r.native.rt.loc, tr))),
			}}, alerts...)
		}
		if imgLine := core.MessageImagesLine(bundle.MessageImageIDs, tr); imgLine != "" {
			alerts = append([]core.PreflightAlert{{
				Code:     core.AlertCodeImagesMessage,
				Severity: core.AlertInfo,
				Text: tr.T("msg.services_preflight.message_has_images",
					core.IntParam("message", r.msg.ID), core.StringParam("images", imgLine)),
			}}, alerts...)
		}
	}
	if r.agendaPrep != nil {
		if r.defaultTopic {
			alerts, toAsk = core.FilterDefaultAgendaTopicAlerts(alerts, toAsk, topicText, tr)
		}
		alerts = append(alerts, r.agendaPrep.Alerts...)
		toAsk = append(toAsk, r.agendaPrep.ToAsk...)
		alerts = core.SortPreflightAlerts(alerts)
	}
	if agreementExpected {
		var declaredMail *core.DeclaredMail
		if r.mailPrep != nil {
			var mid *int64
			if r.msg != nil {
				id := r.msg.ID
				mid = &id
			}
			declaredMail = &core.DeclaredMail{
				Operation: r.mailPrep.Operation, MessageID: mid, BeyondProposal: r.mailPrep.BeyondProposal,
			}
		}
		alerts = core.InsertAgreementAlert(alerts, core.AgreementAlert(declaredMail, tr))
	}
	if r.mailPrep != nil {
		r.warnings = append(r.warnings, r.mailPrep.Warnings...)
	}
	if bundle.ActivityPreview != nil {
		alerts = append(alerts, core.PreflightAlert{
			Code:     core.AlertCodeCrossChannelActivity,
			Severity: core.AlertAttention,
			Text:     core.ActivityAlertText(bundle.ActivityPreview, tr),
		})
	}
	if bundle.FreshnessReport != nil {
		r.warnings = append(r.warnings, bundle.FreshnessReport.Warning)
		alerts = append(alerts, core.PreflightAlert{
			Code:     core.AlertCodeStaleCollection,
			Severity: core.AlertAttention,
			Text:     bundle.FreshnessReport.Warning,
		})
	}
	if bundle.ActivityPreview != nil || bundle.FreshnessReport != nil {
		alerts = core.SortPreflightAlerts(alerts)
	}
	return alerts, toAsk
}

func (r *preflightOpenRun) checkQualification(topic *store.PreflightTopicRow, topicText string,
	bundle store.PreflightContextBundle) (*core.QualificationRequest, bool, int, bool) {
	tr := r.native.rt.tr
	declTopic := core.DeclaredTopic{ToFrame: topic == nil, FreeText: topicText}
	if topic != nil {
		declTopic = core.DeclaredTopic{}
	}
	about := core.QualificationContext{
		OwnerAddresses: bundle.OwnerAddresses, OwnerName: bundle.OwnerName,
		SpaceCategory: bundle.SpaceCategory, SpaceSlug: bundle.SpaceSlug,
		DefaultTopic: r.defaultTopic,
	}
	qualReq := core.NarrowQualification(core.EvaluateQualification(bundle.QualCards, declTopic, about, tr),
		core.EvaluateQualification(bundle.ShownCards, declTopic, about, tr))
	if qualReq == nil || !core.HotQualificationEnabled(r.native.conf, bundle.SpaceSlug) {
		return qualReq, false, 0, false
	}
	if r.v.flag("qualifier_plus_tard") { //nolint:misspell // internal dest name
		plusTopic := ""
		if qualReq.Topic != nil {
			plusTopic = tr.T("msg.services_preflight.plus_new_topic")
		}
		r.warnings = append(r.warnings, tr.T("msg.services_preflight.qualification_deferred",
			core.IntParam("n", int64(len(qualReq.People))), core.StringParam("sujet", plusTopic))) //nolint:misspell // catalogue param shared with Python
		return qualReq, true, 0, false
	}
	return nil, false, r.fail(core.QualificationRefusalError(qualReq, tr)), true
}

type openRenderInput struct {
	now          string
	commitment   string
	topic        *store.PreflightTopicRow
	topicText    string
	topicID      *int64
	people       []store.PreflightPersonRow
	modeRes      store.PreflightModeResult
	bundle       store.PreflightContextBundle
	groupMembers core.Value
	alerts       []core.PreflightAlert
	toAsk        []string
	qualReq      *core.QualificationRequest
	qualDeferred bool
	toKnow       store.ToKnowBlock
	notes        store.MessageNotes
}

func (r *preflightOpenRun) insertAndRender(ctx context.Context, in openRenderInput) int {
	tr := r.native.rt.tr
	if r.msg != nil && r.action != core.PreflightActionAgenda {
		notes, err := r.native.db.MessageNotes(ctx, r.msg.ID, r.native.rt.loc, tr)
		if err != nil {
			return r.failStore(err)
		}
		in.notes = notes
	}
	expiresAt := core.PreflightExpiry(r.native.now, core.PreflightDurationMinutes)
	outputMode := core.PreflightOutputModeValue(in.modeRes.Mode, in.modeRes.MandateValue, r.action, tr)
	casesVal := preflightCasesValue(in.bundle.Cases)
	alertsVal := core.PreflightAlertsValue(in.alerts)
	ctxJSON, err := core.PythonJSON(core.ObjectValue(r.buildStoredContext(in, outputMode, casesVal, alertsVal)))
	if err != nil {
		return r.failStore(err)
	}
	modeJSON, err := core.PythonJSON(core.PreflightModeValue(in.modeRes.Mode))
	if err != nil {
		return r.failStore(err)
	}
	recipJSON, recipNames, mailOpPtr, mailRecipJSONPtr, attachmentsJSON, err := r.buildRecipientsAndMailColumns(in.people)
	if err != nil {
		return r.failStore(err)
	}
	var msgIDPtr *int64
	if r.msg != nil {
		id := r.msg.ID
		msgIDPtr = &id
	}
	var eventIDPtr *int64
	if r.agendaPrep != nil && r.agendaPrep.Event != nil {
		id := r.agendaPrep.Event.ID
		eventIDPtr = &id
	}
	var deferred []core.DeferredQualification
	if in.qualReq != nil && r.v.flag("qualifier_plus_tard") { //nolint:misspell // internal dest name
		deferred = core.DeferredFromRequest(in.qualReq, r.channel.SpaceID)
	}
	by := cmp.Or(r.v.globals.actor, "assistant")
	pid, defWarns, err := r.native.db.InsertPreflightOpen(ctx, store.PreflightOpenInsert{
		Now: in.now, ExpiresAt: expiresAt, Action: r.action, ChannelID: r.channel.ID,
		AccountID: r.channel.AccountID, SpaceID: r.channel.SpaceID, RecipientsJSON: recipJSON,
		TopicID: in.topicID, TopicText: in.topicText, Commitment: in.commitment,
		MessageID: msgIDPtr, EventID: eventIDPtr, ContextJSON: ctxJSON, ModeJSON: modeJSON, By: by,
		MailOperation: mailOpPtr, MailRecipientsJSON: mailRecipJSONPtr,
		Attachments: attachmentsJSON, Deferred: deferred,
	}, tr)
	if err != nil {
		return r.failStore(err)
	}
	r.warnings = append(r.warnings, defWarns...)
	if traceErr := r.native.db.TracePreflightRules(ctx, in.toKnow.Trace, msgIDPtr, in.now); traceErr != nil {
		r.warnings = append(r.warnings, tr.T("msg.services_brief.part_missing",
			core.StringParam("partie", tr.Name(core.CategoryKeys, "regles")), //nolint:misspell // catalogue param shared with Python
			core.StringParam("erreur", traceErr.Error())))
	}
	requested := r.requestedNames(ctx, in.people)
	data := r.buildOutputValue(pid, expiresAt, recipNames, in, outputMode, casesVal, core.PreflightAlertsOutputValue(in.alerts))
	if len(requested) > 0 {
		data.Object.Set("noms_demandes", core.ListValue(requested)) //nolint:misspell // internal key, translated at the boundary
	}
	if in.qualReq != nil {
		if said := tr.AdviseCommands(in.qualReq.NextCommands); said != "" {
			r.warnings = append(r.warnings, said)
		}
	}
	return succeed(r.native, r.internal, data, r.warnings, r.wantJSON, r.stdout, r.stderr)
}

func (r *preflightOpenRun) buildRecipientsAndMailColumns(people []store.PreflightPersonRow) (
	recipJSON string, recipNames []string, mailOpPtr, mailRecipJSONPtr, attachmentsJSON *string, err error) {
	attachmentsJSON = r.attachmentsJSON
	var recipItems []core.Value
	if r.mailPrep != nil {
		recipItems = make([]core.Value, len(r.mailLines))
		recipNames = make([]string, len(r.mailLines))
		for i, line := range r.mailLines {
			recipItems[i] = objectOf(
				fld("personne_id", int64PtrValue(line.PersonID)), //nolint:misspell // stored key shared with Python
				fld("nom", core.StringValue(line.Name)),          //nolint:misspell // stored key shared with Python
				fld("adresse", core.StringValue(line.Address)),   //nolint:misspell // stored key shared with Python
			)
			recipNames[i] = line.Name
		}
		op := r.mailPrep.Operation
		mailOpPtr = &op
		mJSON, merr := core.PythonJSON(core.MailRecipientsValue(r.mailPrep.Resolved.MailRecipients))
		if merr != nil {
			return "", nil, nil, nil, nil, merr
		}
		mailRecipJSONPtr = &mJSON
		aJSON, aerr := core.AttachmentDBJSON(r.mailPrep.Files)
		if aerr != nil {
			return "", nil, nil, nil, nil, aerr
		}
		attachmentsJSON = &aJSON
	} else {
		recipItems = make([]core.Value, len(people))
		recipNames = make([]string, len(people))
		for i, pe := range people {
			recipItems[i] = objectOf(
				fld("personne_id", core.IntValue(pe.ID)), //nolint:misspell // stored key shared with Python
				fld("nom", core.StringValue(pe.Name)),    //nolint:misspell // stored key shared with Python
			)
			recipNames[i] = pe.Name
		}
	}
	recipJSON, err = core.PythonJSON(core.ListValue(recipItems))
	return recipJSON, recipNames, mailOpPtr, mailRecipJSONPtr, attachmentsJSON, err
}

func (r *preflightOpenRun) buildStoredContext(in openRenderInput, outputMode, casesVal, alertsVal core.Value) core.OrderedObject {
	var topicInfo core.Value
	if in.topic != nil {
		topicInfo = objectOf(
			fld("slug", core.StringValue(in.topic.Slug)),
			fld("libelle", core.StringValue(in.topic.Label)),       //nolint:misspell // stored key shared with Python
			fld("perimetre", core.StringValue(in.topic.Perimeter)), //nolint:misspell // stored key shared with Python
		)
	} else {
		topicInfo = objectOf(
			fld("texte_libre", core.StringValue(in.topicText)), //nolint:misspell // stored key shared with Python
			fld("a_cadrer", core.BoolValue(true)),              //nolint:misspell // stored key shared with Python
		)
	}
	obj := core.NewOrderedObject(
		fld("action", core.StringValue(r.action)),
		fld("canal", objectOf( //nolint:misspell // stored key shared with Python
			fld("id", core.IntValue(r.channel.ID)),
			fld("titre", nullableTextValue(r.channel.TitlePtr)), //nolint:misspell // stored key shared with Python
			fld("type", core.StringValue(r.channel.Type)),
			fld("compte_id", int64PtrValue(r.channel.AccountID)), //nolint:misspell // stored key shared with Python
			fld("espace_id", int64PtrValue(r.channel.SpaceID)),   //nolint:misspell // stored key shared with Python
			fld("outil", nullableTextValue(r.channel.ToolPtr)),   //nolint:misspell // stored key shared with Python
		)),
		fld("compte_id", int64PtrValue(r.channel.AccountID)), //nolint:misspell // stored key shared with Python
		fld("espace_id", int64PtrValue(r.channel.SpaceID)),   //nolint:misspell // stored key shared with Python
		fld("sujet", topicInfo),                              //nolint:misspell // stored key shared with Python
		fld("engagement", core.StringValue(in.commitment)),
		fld("style", core.ListValue(in.bundle.Styles)),
		fld("a_savoir", core.ObjectValue(in.toKnow.Block)), //nolint:misspell // stored key shared with Python
		fld("dossiers", casesVal),                          //nolint:misspell // stored key shared with Python
		fld("alertes", alertsVal),                          //nolint:misspell // stored key shared with Python
		fld("a_demander_au_titulaire", stringListValue(in.toAsk)),
	)
	if r.agendaPrep != nil {
		obj.Set("agenda", core.AgendaContextValue(*r.agendaPrep, r.native.rt.loc, r.native.rt.tr))
	}
	if r.newChatRender != nil {
		obj.Set("nouveau_chat", *r.newChatRender) //nolint:misspell // stored key shared with Python
	}
	if r.needConfirmMembers {
		obj.Set("membres_chat", in.groupMembers) //nolint:misspell // stored key shared with Python
	}
	if in.bundle.ActivityPreview != nil {
		obj.Set("activite_externe", core.ActivityPreviewValue(in.bundle.ActivityPreview)) //nolint:misspell // stored key shared with Python
	}
	if in.bundle.FreshnessReport != nil {
		obj.Set("fraicheur_collecte", core.FreshnessReportValue(in.bundle.FreshnessReport)) //nolint:misspell // stored key shared with Python
	}
	if in.bundle.ActivityMaxID != nil {
		obj.Set("activite_max_message_id", core.IntValue(*in.bundle.ActivityMaxID)) //nolint:misspell // stored key shared with Python
	}
	obj.Set("mode", outputMode)
	if r.bound != nil {
		core.SetBoundProposal(&obj, *r.bound)
	}
	return obj
}

func (r *preflightOpenRun) buildOutputValue(pid int64, expiresAt string, recipNames []string, in openRenderInput,
	outputMode, casesVal, alertsVal core.Value) core.Value {
	tr := r.native.rt.tr
	ref := core.FormatPreflightReference(pid)
	title := textValue(core.DisplayChannelTitle(r.channel.Ref, &r.channel.Title, tr))
	chanLabel := fmt.Sprintf("%s (#%d, %s)", cmp.Or(title, r.channel.Ref), r.channel.ID, tr.Value(r.channel.Type))
	var fields []core.Field
	if r.agendaPrep == nil {
		markPhrase := core.MarkSentence(in.modeRes.Mode.Mark, in.modeRes.Mode.MarkedText, r.mailPrep != nil || r.channel.Type == core.ChannelMail, tr)
		fields = append(fields, fld("marque_calculee", core.StringValue(markPhrase))) //nolint:misspell // internal key, translated at the boundary
	}
	if r.mailPrep != nil {
		fields = append(fields, fld("mail", core.MailOpenRenderValue(*r.mailPrep, tr)))
	}
	fields = append(fields,
		fld("rappel", core.StringValue(core.CommitmentReminder(tr))),
		fld("reference", core.StringValue(ref)),
		fld("expire_paris", core.StringValue(localInstant(expiresAt, r.native))), //nolint:misspell // internal key, translated at the boundary
		fld("valide_minutes", core.IntValue(core.PreflightDurationMinutes)),      //nolint:misspell // internal key, translated at the boundary
		fld("action", core.StringValue(r.action)),
		fld("canal", core.StringValue(chanLabel)),                           //nolint:misspell // internal key, translated at the boundary
		fld("destinataires", stringListValue(recipNames)),                   //nolint:misspell // internal key, translated at the boundary
		fld("sujet", core.StringValue(in.topicText)),                        //nolint:misspell // internal key, translated at the boundary
		fld("engagement", core.StringValue(in.commitment)),                  //nolint:misspell // internal key, translated at the boundary
		fld("mode", outputMode),                                             //nolint:misspell // internal key, translated at the boundary
		fld("style", core.ListValue(in.bundle.Styles)),                      //nolint:misspell // internal key, translated at the boundary
		fld("a_savoir", core.ObjectValue(tr.AdviseToKnow(in.toKnow.Block))), //nolint:misspell // internal key, translated at the boundary
	)
	shown := core.NewOrderedObject(fields...)
	setMessageNotes(&shown, in.notes)
	fields = append(shown.Fields(),
		fld("dossiers", casesVal), //nolint:misspell // internal key, translated at the boundary
		fld("alertes", alertsVal), //nolint:misspell // internal key, translated at the boundary
		fld("a_demander_au_titulaire", stringListValue(in.toAsk)),
	)
	if in.bundle.ActivityPreview != nil {
		fields = append(fields, fld("activite_externe", core.ActivityPreviewValue(in.bundle.ActivityPreview))) //nolint:misspell // internal key, translated at the boundary
	}
	if in.bundle.FreshnessReport != nil {
		fields = append(fields, fld("fraicheur_collecte", core.FreshnessReportValue(in.bundle.FreshnessReport))) //nolint:misspell // internal key, translated at the boundary
	}
	if in.qualReq != nil {
		fields = append(fields, fld("qualification_requise", core.QualificationRequestValue(in.qualReq))) //nolint:misspell // internal key, translated at the boundary
	}
	if in.qualDeferred {
		fields = append(fields, fld("qualification_differee", core.BoolValue(true))) //nolint:misspell // internal key, translated at the boundary
	}
	if r.needConfirmMembers {
		fields = append(fields, fld("membres_discussion", in.groupMembers)) //nolint:misspell // internal key, translated at the boundary
	}
	if r.agendaPrep != nil {
		fields = append(fields, fld("agenda", core.AgendaContextValue(*r.agendaPrep, r.native.rt.loc, tr)))
	}
	if r.newChatRender != nil {
		fields = append(fields, fld("nouveau_chat", *r.newChatRender)) //nolint:misspell // internal key, translated at the boundary
	}
	if len(r.inlineImages) > 0 {
		fields = append(fields, fld("images_en_ligne", core.AttachmentPublicValue(r.inlineImages))) //nolint:misspell // internal key, translated at the boundary
	}
	nextStep := core.NextStepMessage(ref, tr)
	if r.agendaPrep != nil {
		nextStep = core.AgendaOpenNextStep(ref, tr)
	} else if r.mailPrep != nil {
		nextStep = core.MailOpenNextStep(ref, r.mailPrep.Operation, tr)
	} else if r.bound != nil {
		nextStep = tr.M("msg.services_preflight.next_step_bound", core.StringParam("ref", ref))
	}
	fields = append(fields, fld("etape_suivante", core.StringValue(nextStep))) //nolint:misspell // internal key, translated at the boundary
	return objectOf(fields...)
}

func preflightCasesValue(cases []core.PreflightCase) core.Value {
	items := make([]core.Value, len(cases))
	for i, c := range cases {
		items[i] = objectOf(
			fld("id", core.IntValue(c.ID)),
			fld("titre", core.StringValue(c.Title)), //nolint:misspell // internal key, translated at the boundary
			fld("etat", core.StringValue(c.State)),  //nolint:misspell // internal key, translated at the boundary
			fld("ne_jamais_relancer", core.BoolValue(c.NeverFollowUp)),
		)
	}
	return core.ListValue(items)
}
