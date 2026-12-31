package main

import (
	"cmp"
	"context"
	"io"
	"slices"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

func mailCommonOptions(textHelp string) []optDecl {
	return []optDecl{
		{flag: "--to", dest: "to", kind: optAppendText, help: "arg.to"},
		{flag: "--cc", dest: "cc", kind: optAppendText, help: "arg.cc"},
		{flag: "--bcc", dest: "bcc", kind: optAppendText, help: "arg.bcc"},
		{flag: "--text", dest: "texte", kind: optText, help: textHelp},                //nolint:misspell // internal dest name
		{flag: "--file", dest: "fichier", kind: optText, help: "arg.fichier"},         //nolint:misspell // internal dest name
		{flag: "--subject", dest: "objet", kind: optText, help: "arg.objet"},          //nolint:misspell // internal dest name
		{flag: "--attach", dest: "joindre", kind: optAppendText, help: "arg.joindre"}, //nolint:misspell // internal dest name
		{flag: "--inline", dest: "inline", kind: optAppendText, help: "arg.inline", metavar: "NAME=PATH"},
		{flag: "--preflight", dest: "preflight", kind: optText, help: "arg.preflight"},
		{flag: "--proposal", dest: "proposition", kind: optInt, help: "arg.proposition"}, //nolint:misspell // internal dest name
		{flag: "--approval", dest: "parole", kind: optText, help: "arg.parole"},          //nolint:misspell // internal dest name
		{flag: "--dry-run", dest: "simuler", kind: optFlag, help: "arg.simuler"},         //nolint:misspell // internal dest name
		{flag: "--draft", dest: "brouillon", kind: optFlag, help: "arg.brouillon"},       //nolint:misspell // internal dest name
		{flag: "--no-bridge", dest: "sans_pont", kind: optFlag, help: "arg.sans-pont"},   //nolint:misspell // internal dest name
	}
}

func mailCreateDecl() commandDecl {
	return commandDecl{options: append(mailCommonOptions("arg.mail creer.texte"), mailFilterOptions()...)}
}

func mailReplyDecl() commandDecl {
	return commandDecl{
		options: append([]optDecl{{flag: "--message", dest: "message", kind: optInt, required: true, help: "arg.mail repondre.message"}}, mailCommonOptions("arg.mail repondre.texte")...),
	}
}

func mailForwardDecl() commandDecl {
	return commandDecl{
		options: append([]optDecl{{flag: "--message", dest: "message", kind: optInt, required: true, help: "arg.mail transferer.message"}}, mailCommonOptions("arg.mail transferer.texte")...),
	}
}

func mailCreateVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	return runMailWrite(native, v, internal, core.MailCreate, wantJSON, stdout, stderr)
}

func mailReplyVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	return runMailWrite(native, v, internal, core.MailReply, wantJSON, stdout, stderr)
}

func mailForwardVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	return runMailWrite(native, v, internal, core.MailForward, wantJSON, stdout, stderr)
}

type mailWritePlan struct {
	mailOpenPlan
	unread  int
	isTrial bool
}

type mailWriteRun struct {
	native    nativeRead
	v         *leafValues
	internal  string
	operation string
	wantJSON  bool
	stdout    io.Writer
	stderr    io.Writer
	warnings  []string
	// Nil before the gate and in a dry run.
	approvalID *int64
	seal       core.TargetSeal // of a mail the seal lets pass
}

type mailWriteSummary struct {
	operation       string
	draft           bool
	dryRun          bool
	subject         string
	html            string
	recipients      core.ResolvedRecipients
	named           core.MailRecipients
	domainAlerts    []core.DomainAlert
	mode            core.SendMode
	attachments     []core.InspectedAttachment
	inlineImages    []core.InspectedAttachment
	origAttachments []core.MailFile
	origAttachErr   string
	plannedCalls    []core.OrderedObject
	refusals        []core.Refusal
	preflightRef    string
	movedShown      []core.ShownMessage
	pf              *store.MailPreflightRecord
	personIDs       []int64
	rawRecipients   []string
	reservationKey  string
}

func runMailWrite(native nativeRead, v *leafValues, internal, operation string, wantJSON bool,
	stdout, stderr io.Writer) int {
	run := &mailWriteRun{
		native: native, v: v, internal: internal, operation: operation,
		wantJSON: wantJSON, stdout: stdout, stderr: stderr,
	}
	return run.execute(context.Background())
}

func (r *mailWriteRun) fail(err error) int {
	return writeAppFailure(r.native, r.internal, err, r.wantJSON, r.stdout, r.stderr)
}

func (r *mailWriteRun) failUsage(reason string) int {
	return failUsage(r.native, r.internal, reason, r.wantJSON, r.stdout, r.stderr)
}

func (r *mailWriteRun) execute(ctx context.Context) int {
	text, prop, code, done := r.readBodyAndProposal(ctx)
	if done {
		return code
	}
	plan, code, done := r.resolveTarget(ctx)
	if done {
		return code
	}
	if err := requireMailLevel(r.native, plan.accountCfg, plan.provider, r.v.flag("brouillon")); err != nil { //nolint:misspell // internal dest name
		return r.fail(err)
	}
	if err := r.sealedGate(ctx, plan); err != nil {
		return r.fail(err)
	}
	conn, err := openMailConnector(r.native, plan.provider, plan.accountCfg, plan.isTrial)
	if err != nil {
		return r.fail(err)
	}
	summary, err := r.buildSummary(ctx, conn, plan, text, prop)
	if err != nil {
		return r.fail(err)
	}
	if summary.dryRun {
		return succeed(r.native, r.internal, renderMailDryRun(r.native, summary), r.warnings,
			r.wantJSON, r.stdout, r.stderr)
	}
	if len(summary.refusals) > 0 {
		return r.fail(core.NewRefusals(summary.refusals...))
	}
	return r.deliver(ctx, &mailDelivery{conn: conn, plan: plan, summary: summary, prop: prop, text: text})
}

func (r *mailWriteRun) readBodyAndProposal(ctx context.Context) (string, *store.MailProposalRow, int, bool) {
	tr := r.native.rt.tr
	propID, hasProp := r.v.intValue("proposition") //nolint:misspell // internal dest name
	hasProp = hasProp && propID != 0
	if hasProp && r.v.has("parole") && r.operation != core.MailReply { //nolint:misspell // internal dest name
		return "", nil, r.failUsage(tr.T("msg.services_mail.proposal_or_approval")), true
	}
	text, err := readMailTextArg(r.v, r.native)
	if err != nil {
		return "", nil, r.fail(err), true
	}
	var prop *store.MailProposalRow
	if hasProp {
		prop, err = r.native.db.MailProposalForWrite(ctx, propID, tr)
		if err != nil {
			return "", nil, r.fail(err), true
		}
		if text == "" {
			text = prop.ValidatedText
		}
	}
	if text == "" {
		return "", nil, r.failUsage(tr.T("msg.services_mail.body_required")), true
	}
	if _, err := core.CheckInlineMarkers(text, r.v.all("inline"), tr); err != nil {
		return "", nil, r.fail(err), true
	}
	return text, prop, 0, false
}

func (r *mailWriteRun) resolveTarget(ctx context.Context) (mailWritePlan, int, bool) {
	tr := r.native.rt.tr
	trial, _, err := r.native.db.Setting(ctx, demoMarkerKey)
	if err != nil {
		return mailWritePlan{}, r.failUsage(err.Error()), true
	}
	isTrial := trial == "1"
	if r.operation == core.MailCreate {
		if r.v.text("objet") == "" { //nolint:misspell // internal dest name
			return mailWritePlan{}, r.failUsage(tr.T("msg.services_mail.subject_required")), true
		}
		plan, err := resolveMailCreateTarget(ctx, r.native, r.v, isTrial)
		if err != nil {
			return mailWritePlan{}, r.fail(err), true
		}
		return mailWritePlan{mailOpenPlan: plan, isTrial: isTrial}, 0, false
	}
	msgID, _ := r.v.intValue("message")
	msg, channel, unread, err := r.native.db.MailMessageForWrite(ctx, msgID, tr)
	if err != nil {
		return mailWritePlan{}, r.fail(err), true
	}
	if channel == nil || channel.Type != core.ChannelMail {
		ctype := ""
		if channel != nil {
			ctype = channel.Type
		}
		return mailWritePlan{}, r.failUsage(tr.T("msg.services_mail.not_a_mail",
			core.IntParam("id", msg.ID), core.StringParam("type", ctype))), true
	}
	if msg.RefMessage == "" {
		key := "msg.services_mail.no_remote_id_reply"
		if r.operation == core.MailForward {
			key = "msg.services_mail.no_remote_id_forward"
		}
		return mailWritePlan{}, r.failUsage(tr.T(key, core.IntParam("id", msg.ID))), true
	}
	plan, err := resolveMailChannelTarget(ctx, r.native, r.operation, isTrial, msg, channel)
	if err != nil {
		return mailWritePlan{}, r.fail(err), true
	}
	return mailWritePlan{mailOpenPlan: plan, unread: unread, isTrial: isTrial}, 0, false
}

func (r *mailWriteRun) buildSummary(ctx context.Context, conn core.ConnectorRead, plan mailWritePlan,
	text string, prop *store.MailProposalRow) (mailWriteSummary, error) {
	tr := r.native.rt.tr
	ownerAddrs, ownerDomain, ownerWarns, err := readOwnerMailIdentity(ctx, r.native, conn)
	if err != nil {
		return mailWriteSummary{}, err
	}
	r.warnings = append(r.warnings, ownerWarns...)
	toAddrs, ccAddrs, bccAddrs, details, err := resolveAllMailRecipients(ctx, r.native.db, r.v, tr)
	if err != nil {
		return mailWriteSummary{}, err
	}
	origMail, origSubject := originalMailInfo(plan.msg)
	calc := core.ResolveMailRecipients(core.MailDraftRecipients{
		Operation: r.operation, Original: origMail,
		Declared: core.MailRecipients{To: toAddrs, Cc: ccAddrs, Bcc: bccAddrs}, Owner: ownerAddrs,
	}, tr)
	personIDs, err := r.collectPersonIDs(ctx, calc, details)
	if err != nil {
		return mailWriteSummary{}, err
	}
	attItems, inlItems, fileRefusals := inspectMailWriteFiles(r.v, r.native)
	allFiles := core.ToMailFiles(slices.Concat(attItems, inlItems))
	subject := core.FinalMailSubject(r.operation, r.v.text("objet"), origSubject) //nolint:misspell // internal dest name
	declared, err := r.declaredMailTopic(ctx)
	if err != nil {
		return mailWriteSummary{}, err
	}
	mode, commitMandate, err := resolveMailWriteMode(ctx, r.native, plan.mailOpenPlan, personIDs, declared)
	if err != nil {
		return mailWriteSummary{}, err
	}
	verifyMode, ownerThread, err := mailVerificationSettings(r.native)
	if err != nil {
		return mailWriteSummary{}, err
	}
	draft := r.v.flag("brouillon") //nolint:misspell // internal dest name
	if draft && !conn.Capabilities().Drafts {
		return mailWriteSummary{}, &core.AppError{Reason: tr.T("msg.services_mail.draft_not_supported",
			core.StringParam("connecteur", plan.provider))}
	}
	draftOnlyMsg, err := connectorDraftOnlyMessage(ctx, conn, plan.provider, draft, tr)
	if err != nil {
		return mailWriteSummary{}, err
	}
	gateReq, pfRec, err := r.assembleGateReq(ctx, conn, plan, text, subject, calc, allFiles, fileRefusals, inlItems,
		mode, commitMandate, verifyMode, ownerThread, ownerAddrs, origMail, prop, draftOnlyMsg, draft)
	if err != nil {
		return mailWriteSummary{}, err
	}
	summary, err := r.finalizeSummary(ctx, conn, plan, pfRec, text, subject, calc, ownerDomain, mode, attItems, inlItems,
		allFiles, gateReq)
	if err != nil {
		return mailWriteSummary{}, err
	}
	summary.pf, summary.personIDs, summary.rawRecipients = pfRec, personIDs, rawMailRecipients(calc, details)
	return summary, nil
}

func rawMailRecipients(calc core.ResolvedRecipients, details map[string]core.MailRecipientDetail) []string {
	var out []string
	for _, addr := range slices.Concat(calc.To, calc.Cc, calc.Bcc) {
		if details[addr].PersonID == nil {
			out = append(out, addr)
		}
	}
	return out
}

func (r *mailWriteRun) collectPersonIDs(ctx context.Context, calc core.ResolvedRecipients,
	details map[string]core.MailRecipientDetail) ([]int64, error) {
	var personIDs []int64
	for _, addr := range slices.Concat(calc.To, calc.Cc, calc.Bcc) {
		d, ok := details[addr]
		if !ok {
			pid, name, perr := r.native.db.PersonOfMailAddress(ctx, addr)
			if perr != nil {
				return nil, perr
			}
			d = core.MailRecipientDetail{Address: addr, PersonID: pid, Name: cmp.Or(name, addr)}
			details[addr] = d
		}
		if d.PersonID != nil && !slices.Contains(personIDs, *d.PersonID) {
			personIDs = append(personIDs, *d.PersonID)
		}
	}
	return personIDs, nil
}

func (r *mailWriteRun) assembleGateReq(ctx context.Context, conn core.ConnectorRead, plan mailWritePlan,
	text, subject string, calc core.ResolvedRecipients, allFiles []core.MailFile, fileRefusals []core.Refusal,
	inlItems []core.InspectedAttachment, mode core.SendMode, commitMandate bool, verifyMode string,
	ownerThread *int64, ownerAddrs []string, origMail *core.OriginalMail, prop *store.MailProposalRow,
	draftOnlyMsg string, draft bool) (core.MailWriteGateRequest, *store.MailPreflightRecord, error) {
	dryRun := r.v.flag("simuler") //nolint:misspell // internal dest name
	autoSusp, err := r.native.db.AutoSuspended(ctx)
	if err != nil {
		return core.MailWriteGateRequest{}, nil, err
	}
	req := core.MailWriteGateRequest{
		Operation:             r.operation,
		ChannelMissing:        plan.channel == nil,
		RecipientErrors:       slices.Clone(calc.Errors),
		Recipients:            calc.MailRecipients,
		Blocklist:             mailBlocklist(r.native.conf),
		FileRefusals:          fileRefusals,
		HasInlineImages:       len(inlItems) > 0,
		InlineImagesSupported: conn.Capabilities().InlineMailImages,
		Provider:              plan.provider,
		Mode:                  mode,
		AutoSuspended:         autoSusp,
		VerifyMode:            verifyMode,
		Original:              origMail,
		Owner:                 ownerAddrs,
		Subject:               subject,
		Text:                  text,
		Files:                 allFiles,
		UnreadAttachments:     plan.unread,
		BlindCopySupported:    conn.Capabilities().BlindCopy,
		Draft:                 draft,
		ConnectorDraftOnlyMsg: draftOnlyMsg,
		DryRun:                dryRun,
	}
	if err := r.attachApprovalAndProposal(ctx, &req, prop, ownerThread); err != nil {
		return core.MailWriteGateRequest{}, nil, err
	}
	pfRec, err := r.attachPreflight(ctx, &req, plan.mailOpenPlan, text, commitMandate, verifyMode, prop)
	if err != nil {
		return core.MailWriteGateRequest{}, nil, err
	}
	return req, pfRec, nil
}

func (r *mailWriteRun) attachApprovalAndProposal(ctx context.Context, req *core.MailWriteGateRequest,
	prop *store.MailProposalRow, ownerThread *int64) error {
	var propID *int64
	approvalGiven := r.v.has("parole") //nolint:misspell // internal dest name
	approvalRef := r.v.text("parole")  //nolint:misspell // internal dest name
	if prop != nil {
		propID = &prop.ID
		req.Proposal = &core.ProposalDecision{Present: true, State: prop.State, Answer: prop.Answer}
		var origMsgID *int64
		if req.Original != nil {
			origMsgID = &req.Original.ID
		}
		req.DecidedProposal = &core.DecidedProposal{
			ID: prop.ID, MessageID: prop.MessageID,
			ChannelType: core.MailChannelTypeForProposal(prop.ChannelType, prop.MessageID, origMsgID, core.ChannelMail),
			Text:        prop.ValidatedText,
		}
		if prop.Approval != nil {
			req.Approval = core.ApprovalEvidence{
				Present: true, CheckStatus: prop.Approval.CheckStatus, Source: prop.Approval.Source,
			}
		}
		if approvalGiven {
			ev, mailApp, refusals, err := r.checkMailApproval(ctx, approvalRef, propID, ownerThread, req.DryRun)
			if err != nil {
				return err
			}
			req.ExtraApproval, req.ExtraMailApproval, req.ExtraApprovalRefusals = ev, mailApp, refusals
		}
		return nil
	}
	if approvalGiven {
		req.ApprovalGiven = true
		ev, mailApp, refusals, err := r.checkMailApproval(ctx, approvalRef, nil, ownerThread, req.DryRun)
		if err != nil {
			return err
		}
		req.Approval, req.MailApproval, req.ApprovalRefusals = ev, mailApp, refusals
	}
	return nil
}

func (r *mailWriteRun) declaredMailTopic(ctx context.Context) (*int64, error) {
	record, err := r.native.db.MailPreflightByRef(ctx, r.v.text("preflight"))
	if err != nil || record == nil {
		return nil, err
	}
	return record.TopicID, nil
}

func (r *mailWriteRun) attachPreflight(ctx context.Context, req *core.MailWriteGateRequest, plan mailOpenPlan,
	text string, commitMandate bool, verifyMode string, prop *store.MailProposalRow) (*store.MailPreflightRecord, error) {
	pfRef := r.v.text("preflight")
	if plan.channel == nil || (pfRef == "" && req.DryRun) {
		return nil, nil
	}
	req.CheckPreflight = true
	pfRec, err := r.native.db.MailPreflightByRef(ctx, pfRef)
	if err != nil {
		return nil, err
	}
	var msgID *int64
	if plan.msg != nil {
		msgID = &plan.msg.ID
	}
	agreement := core.CheckMailApproval(req.Approval, verifyMode)
	if r.operation == core.MailReply {
		var propPtr *core.AgreedProposal
		var ansPtr *core.OwnerAnswer
		if prop != nil {
			propPtr = &core.AgreedProposal{State: prop.State, Text: prop.Text}
			if prop.Answer != nil {
				ansPtr = &core.OwnerAnswer{Answer: *prop.Answer, FinalText: prop.ValidatedText}
			}
		}
		agreement = core.CheckAgreement(core.AgreementCheck{
			Proposal: propPtr, Answer: ansPtr, Approval: req.Approval, VerifyMode: verifyMode,
			Text: text, RecipientsBoundElsewhere: true,
			Additions:    len(req.Files) > 0 && req.ExtraMailApproval == nil && len(req.ExtraApprovalRefusals) == 0 && !req.ExtraApproval.Present,
			MembersBound: true,
		})
	}
	req.PreflightUse = core.PreflightUse{
		Action: core.PreflightActionMail, ChannelID: plan.channel.ID,
		SpaceID: plan.channel.SpaceID, AccountID: plan.channel.AccountID,
		MessageID: msgID, TextSeal: core.SealText(text),
		CommitmentMandate: commitMandate, Agreement: agreement,
		MailOperation: r.operation, Now: nowISO(r.native),
	}
	if pfRec != nil {
		if req.PreflightUse.Reserved, err = r.native.db.ReservedTopics(ctx, pfRec.Sealed.ID, msgID); err != nil {
			return nil, err
		}
		sealed := pfRec.Sealed
		confirmed := pfRec.Confirmed
		req.Preflight = &sealed
		req.ConfirmedMail = &confirmed
	}
	return pfRec, nil
}

func (r *mailWriteRun) finalizeSummary(ctx context.Context, conn core.ConnectorRead, plan mailWritePlan,
	pfRec *store.MailPreflightRecord, text, subject string, calc core.ResolvedRecipients, ownerDomain string,
	mode core.SendMode, attItems, inlItems []core.InspectedAttachment, allFiles []core.MailFile,
	gateReq core.MailWriteGateRequest) (mailWriteSummary, error) {
	tr := r.native.rt.tr
	var movedShown []core.ShownMessage
	if pfRec != nil && core.PreflightStateAt(pfRec.Sealed.State, pfRec.Sealed.ExpiresAt, nowISO(r.native)) == core.PreflightStateConfirmed {
		shown, movedRefusals, err := r.checkMailMoved(ctx, conn, plan.channel, pfRec, gateReq.DryRun)
		if err != nil {
			return mailWriteSummary{}, err
		}
		movedShown = shown
		gateReq.MovedRefusals = movedRefusals
	}
	var msgID *int64
	if plan.msg != nil {
		msgID = &plan.msg.ID
	}
	resKey, err := core.MailReservationKey(core.MailContent{
		Operation: r.operation, Subject: subject, Recipients: calc.MailRecipients,
	}, msgID, core.SealText(text))
	if err != nil {
		return mailWriteSummary{}, err
	}
	uncertainID, sentID, err := r.native.db.MailDeliveryConflict(ctx, resKey)
	if err != nil {
		return mailWriteSummary{}, err
	}
	gateReq.UncertainSendID = uncertainID
	if sentID != nil {
		r.warnings = append(r.warnings, core.MailAlreadySentWarning(*sentID, tr))
	}
	htmlBody := renderMailBodyHTML(text, mode, inlItems)
	var origFiles []core.MailFile
	var origErr, origWarn string
	if r.operation == core.MailForward {
		origFiles, origErr, origWarn = readForwardMailOriginal(ctx, r.native, conn, plan.msg, plan.provider, gateReq.DryRun)
		gateReq.SourceAttachmentsError = origErr
	}
	reqCap, err := connectors.Ability[core.ConnectorMailRequests](conn, "requetes_mail", tr)
	if err != nil {
		return mailWriteSummary{}, err
	}
	var types []string
	for _, item := range slices.Concat(attItems, inlItems) {
		types = append(types, item.MIME)
	}
	planned := reqCap.MailRequests(core.MailRequestsRequest{
		Operation: r.operation, Recipients: calc.MailRecipients, Subject: subject, HTMLBody: htmlBody, Files: allFiles,
		Types: types, Draft: gateReq.Draft,
	})
	refusals := core.EvaluateMailWrite(gateReq, tr)
	sizes := make([]int64, len(allFiles))
	for i, f := range allFiles {
		sizes[i] = f.Size
	}
	if bigWarn := core.AttachmentsTotalWarning(sizes, tr); bigWarn != "" {
		r.warnings = append(r.warnings, bigWarn)
	}
	named, err := namedRecipients(ctx, r.native.db, calc.MailRecipients)
	if err != nil {
		return mailWriteSummary{}, err
	}
	return mailWriteSummary{
		named: named, operation: r.operation, draft: gateReq.Draft, dryRun: gateReq.DryRun, subject: subject, html: htmlBody,
		recipients: calc, domainAlerts: core.DomainAlerts(calc.MailRecipients, ownerDomain), mode: mode,
		attachments: attItems, inlineImages: inlItems, origAttachments: origFiles, origAttachErr: origWarn,
		plannedCalls: planned, refusals: refusals, preflightRef: r.v.text("preflight"), movedShown: movedShown,
		reservationKey: resKey,
	}, nil
}
