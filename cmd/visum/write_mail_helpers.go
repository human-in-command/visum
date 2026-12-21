// Helper functions for `mail create`, `mail reply`, and `mail forward`: target resolution,
// read-only approval checks, moved-conversation checks, original attachment reading, and dry-run rendering.

package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/human-in-command/visum/internal/connectors/demo"
	"github.com/human-in-command/visum/internal/connectors/gmail"
	"github.com/human-in-command/visum/internal/connectors/imap"
	"github.com/human-in-command/visum/internal/connectors/m365"
	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

func resolveMailCreateTarget(ctx context.Context, native nativeRead, v *leafValues,
	isTrial bool) (mailOpenPlan, bool, error) {
	spaces, err := core.ReadSpaces(native.conf)
	if err != nil {
		return mailOpenPlan{}, true, nil //nolint:nilerr // unreadable config delegates to Python
	}
	prov, accCfg, err := pickMailCreateProvider(native, spaces, mailFiltersOf(v), isTrial)
	if err != nil {
		return mailOpenPlan{}, false, err
	}
	if !nativeMailProvider(prov, isTrial) {
		return mailOpenPlan{}, true, nil
	}
	var accountID *int64
	if accCfg != nil {
		if accountID, err = native.db.AccountIDBySlug(ctx, accCfg.Slug); err != nil {
			return mailOpenPlan{}, false, err
		}
	}
	channel, err := native.db.FindNewMailChannel(ctx, prov, accountID)
	if err != nil {
		return mailOpenPlan{}, false, err
	}
	return mailOpenPlan{
		operation: core.MailCreate, provider: prov, accountCfg: accCfg, spaces: spaces, native: true, channel: channel,
	}, false, nil
}

// nativeMailProvider reports the connectors whose mail writes Go serves: the trial one on a trial database, the mail
// ones elsewhere.
func nativeMailProvider(provider string, isTrial bool) bool {
	if isTrial {
		return provider == demo.Name
	}
	return provider == imap.Name || provider == gmail.Name || provider == m365.Name
}

func pickMailCreateProvider(native nativeRead, spaces core.SpaceAccounts, filter core.AccountFilter,
	isTrial bool) (string, *core.Compte, error) {
	tr := native.rt.tr
	bySlug := map[string]core.Espace{}
	for _, e := range spaces.Spaces {
		bySlug[e.Slug] = e
	}
	if strings.TrimSpace(filter.Account) != "" || strings.TrimSpace(filter.Connector) != "" {
		filt := core.FilterAccounts(spaces.Accounts, bySlug, filter, false)
		if len(filt) > 1 {
			slugs := make([]string, len(filt))
			for i, c := range filt {
				slugs[i] = c.Slug
			}
			return "", nil, &core.AppError{
				Code:   "reference_ambigue",
				Reason: tr.T("msg.connecteurs.several_accounts_match", core.StringParam("accounts", strings.Join(slugs, ", "))),
			}
		}
		if len(filt) == 1 {
			c := filt[0]
			return c.Provider, &c, nil
		}
		return cmp.Or(strings.TrimSpace(filter.Account), strings.TrimSpace(filter.Connector)), nil, nil
	}
	if strings.TrimSpace(filter.Space) != "" || strings.TrimSpace(filter.Category) != "" || strings.TrimSpace(filter.Tool) != "" {
		filt := core.FilterAccounts(spaces.Accounts, bySlug, filter, true)
		if len(filt) == 0 {
			return "", nil, &core.AppError{Code: "introuvable", Reason: tr.T("msg.connecteurs.no_active_account_matches")}
		}
		c := filt[0]
		return c.Provider, &c, nil
	}
	active := core.FilterAccounts(spaces.Accounts, bySlug, core.AccountFilter{}, true)
	if len(active) > 0 {
		c := active[0]
		return c.Provider, &c, nil
	}
	if isTrial {
		return demo.Name, nil, nil
	}
	return activeSystemOf(native.conf), nil, nil
}

func (r *mailWriteRun) checkMailMoved(ctx context.Context, conn core.ConnectorRead, channel *store.PreflightChannelFull,
	pfRec *store.MailPreflightRecord, dryRun bool) ([]core.ShownMessage, []core.Refusal, error) {
	tr := r.native.rt.tr
	var split core.RereadSplit
	state := core.RereadNotNeeded
	if channel != nil && channel.Ref != core.NewMailChannelRef && channel.Type == core.ChannelMail {
		since, err := core.RereadSince(pfRec.CreatedAt)
		if err != nil {
			return nil, nil, err
		}
		req := store.RereadRequest{Ref: channel.Ref, Since: since, OpenedAt: pfRec.CreatedAt, Seen: pfRec.SeenMessages}
		read, supported, readErr := store.ReadConversationSource(ctx, conn, req)
		switch {
		case !supported:
			r.warnings = append(r.warnings, tr.T("msg.services_preflight.reread_unsupported"))
			state = core.RereadDone
		case readErr != nil:
			r.warnings = append(r.warnings, tr.T("msg.services_preflight.reread_failed",
				core.StringParam("erreur", rereadFailureText(readErr))))
			state = core.RereadFailed
		default:
			if split, err = r.native.db.SplitRereadMessages(ctx, read, req); err != nil {
				return nil, nil, err
			}
			state = core.RereadDone
		}
	}
	shownRefs := make([]string, 0, len(split.New)+len(split.Owner))
	for _, m := range append(slices.Clone(split.New), split.Owner...) {
		if m.Ref != "" {
			shownRefs = append(shownRefs, m.Ref)
		}
	}
	local, localActive, err := r.localMailActivity(ctx, channel, pfRec, shownRefs)
	if err != nil {
		return nil, nil, err
	}
	newMsgs := append(slices.Clone(split.New), local...)
	outcome := core.EvaluateMoved(core.MovedCheck{
		Reread: state, AutoMode: pfRec.Mode.Send == core.SendAuto, Simulated: dryRun,
		ToReconfirm: pfRec.ToReconfirm, Unchecked: state == core.RereadNotNeeded && !localActive,
		NewMessages: newMsgs, OwnerMessages: split.Owner,
	}, r.native.rt.loc, tr)
	if !dryRun && outcome.Decision == core.MovedShow {
		noted := make([]string, 0, len(newMsgs))
		for _, m := range newMsgs {
			if m.Ref != "" {
				noted = append(noted, m.Ref)
			}
		}
		if err := r.native.db.NoteShown(ctx, pfRec.Sealed.ID, pfRec.SeenMessages, noted, nowISO(r.native)); err != nil {
			return nil, nil, err
		}
	}
	return outcome.Shown, outcome.Refusals, nil
}

func (r *mailWriteRun) localMailActivity(ctx context.Context, channel *store.PreflightChannelFull,
	pfRec *store.MailPreflightRecord, shown []string) ([]core.RereadMessage, bool, error) {
	if channel == nil || slices.Contains(core.ActivityExcludedChannelTypes, channel.Type) {
		return nil, false, nil
	}
	tr := r.native.rt.tr
	passes, err := r.native.db.CollectionPasses(ctx)
	if err != nil {
		return nil, false, err
	}
	if report := core.EvaluateCollectionFreshness(passes, nowISO(r.native), r.native.rt.loc,
		freshnessThreshold(r.native.conf), tr); report != nil {
		r.warnings = append(r.warnings, report.Warning)
	}
	targets, err := r.native.db.PreflightActivityTargets(ctx, pfRec.Facts)
	if err != nil {
		return nil, false, err
	}
	var maxOpenID *int64
	if pfRec.Facts.Context != "" {
		var parsed struct {
			MaxID *int64 `json:"activite_max_message_id"` //nolint:misspell // key stored by Python
		}
		if json.Unmarshal([]byte(pfRec.Facts.Context), &parsed) == nil {
			maxOpenID = parsed.MaxID
		}
	}
	seen := append(slices.Clone(pfRec.SeenMessages), shown...)
	ch := store.PreflightChannel{
		ID: channel.ID, Type: channel.Type, Ref: channel.Ref,
		System: channel.System, AccountID: channel.AccountID, SpaceID: channel.SpaceID, Title: channel.Title,
	}
	found, err := r.native.db.LocalActivity(ctx, store.LocalActivityRequest{
		Channel: ch, Targets: targets, OpenedAt: pfRec.CreatedAt, MaxOpenID: maxOpenID, Seen: seen, Translator: tr,
	})
	if err != nil {
		return nil, false, err
	}
	return core.RereadFromActivity(found, tr.Prog), true, nil
}

func renderMailBodyHTML(text string, mode core.SendMode, inlItems []core.InspectedAttachment) string {
	markText := ""
	if mode.Mark == core.MarkMarquee {
		markText = core.DefaultMarkText
		if mode.MarkedText != nil && *mode.MarkedText != "" {
			markText = *mode.MarkedText
		}
	}
	bodyImages := make([]core.BodyImage, len(inlItems))
	for i, img := range inlItems {
		bodyImages[i] = core.BodyImage{Name: img.Name, Source: core.MailImageSource(img.ContentID)}
	}
	return core.EmbedImages(core.MailMarkdownHTML(text, markText), bodyImages)
}

func readMailTextArg(v *leafValues, tr *core.Translator) (string, error) {
	if v.text("texte") != "" && v.text("fichier") != "" { //nolint:misspell // internal dest names
		return "", &core.AppError{Reason: tr.T("msg.services_envoi.text_or_file")}
	}
	if filePath := v.text("fichier"); filePath != "" { //nolint:misspell // internal dest name
		raw, err := readLocalTextFile(filePath, tr)
		if err != nil {
			return "", err
		}
		return core.StripSpaces(raw), nil
	}
	return core.StripSpaces(v.text("texte")), nil //nolint:misspell // internal dest name
}

func originalMailInfo(msg *store.PreflightMessageRow) (*core.OriginalMail, string) {
	if msg == nil {
		return nil, ""
	}
	return &core.OriginalMail{
		ID: msg.ID, AuthorMail: msg.AuthorMail, FromOwner: msg.FromOwner, Subject: msg.Subject,
	}, msg.Subject
}

func inspectMailWriteFiles(v *leafValues, conf *core.INIFile,
	tr *core.Translator) ([]core.InspectedAttachment, []core.InspectedAttachment, []core.Refusal) {
	home, _ := os.UserHomeDir()
	forbidden := mailForbiddenExtensions(conf)
	attItems, attRefusals := inspectAllAttachments(v.all("joindre"), forbidden, home, tr) //nolint:misspell // internal dest name
	inlItems, inlRefusals := inspectInlineImages(v.all("inline"), forbidden, home, tr)
	dupRefusals := core.CheckDuplicateAttachmentNames(attItems, inlItems, tr)
	return attItems, inlItems, slices.Concat(attRefusals, inlRefusals, dupRefusals)
}

func resolveMailWriteMode(ctx context.Context, native nativeRead, plan mailOpenPlan,
	personIDs []int64) (core.SendMode, bool, error) {
	if plan.channel == nil {
		return core.SendMode{Send: core.SendProposal, Mark: core.MarkNinja, Explanation: []string{}}, false, nil
	}
	return native.db.MailSendMode(ctx, plan.channel.ID, plan.channel.Type, plan.msg,
		personIDs, nowISO(native), defaultMarkOf(native))
}

func mailVerificationSettings(native nativeRead) (string, *int64, error) {
	tr := native.rt.tr
	verifyMode, err := core.ApprovalVerifyMode(native.conf.Opt("approval", "verify"), tr)
	if err != nil {
		return "", nil, err
	}
	notifMode, err := core.NotificationMode(native.conf.Opt("notification", "mode"), tr)
	if err != nil {
		return "", nil, err
	}
	if notifMode != "bridge" {
		return verifyMode, nil, nil
	}
	ownerStr, err := bridgeSetting(native, "owner_channel")
	if err != nil {
		return "", nil, err
	}
	id, err := strconv.ParseInt(strings.TrimSpace(ownerStr), 10, 64)
	if err != nil {
		return "", nil, err
	}
	return verifyMode, &id, nil
}

func connectorDraftOnlyMessage(ctx context.Context, conn core.ConnectorRead, provider string, draft bool,
	tr *core.Translator) (string, error) {
	if draft {
		return "", nil
	}
	sm, ok := conn.(core.ConnectorSendMode)
	if !ok {
		return "", nil
	}
	draftOnly, err := sm.DraftOnly(ctx)
	if err != nil {
		return "", err
	}
	if !draftOnly {
		return "", nil
	}
	if provider == gmail.Name {
		return tr.M("msg.gmail_connecteur.draft_mode"), nil
	}
	return tr.M("msg.imap_connecteur.draft_mode"), nil
}

// mailBlocklist is the owner's `[mail]` list of addresses never to write to.
func mailBlocklist(conf *core.INIFile) []string {
	if conf == nil {
		return nil
	}
	if raw := conf.Opt("mail", "jamais_ecrire"); raw != "" { //nolint:misspell // INI key shared with Python
		return []string{raw}
	}
	return nil
}

// checkMailApproval runs the gate on `--approval` (`exiger_ligne`): a real write records the approval as it is
// checked, whatever the other guardrails answer; a dry run records nothing.
func (r *mailWriteRun) checkMailApproval(ctx context.Context, reference string, propID, ownerThread *int64,
	dryRun bool) (core.ApprovalEvidence, *core.MailApproval, []core.Refusal, error) {
	if !dryRun {
		id, err := recordMailApproval(ctx, r.native, reference)
		var refused *core.RefusalsError
		if errors.As(err, &refused) {
			return core.ApprovalEvidence{}, nil, refused.Refusals, nil
		}
		if err != nil {
			return core.ApprovalEvidence{}, nil, nil, err
		}
		r.approvalID = &id
	}
	return checkMailApprovalReadOnly(ctx, r.native, reference, propID, ownerThread)
}

// recordMailApproval verifies and stores the approval a reference names, and answers its id.
func recordMailApproval(ctx context.Context, native nativeRead, reference string) (int64, error) {
	plan, err := core.PlanApproval(native.conf.Opt("approval", "verify"), native.conf.Opt("notification", "mode"),
		&reference, native.rt.tr)
	if err != nil {
		return 0, err
	}
	switch plan.Step {
	case core.ApprovalDeclare:
		return native.db.DeclareApproval(ctx, plan.Text)
	case core.ApprovalCheckNotes:
		return native.db.CheckNotesApproval(ctx, plan.NotesID, nowISO(native), native.rt.tr)
	case core.ApprovalAskBridge:
		record, err := bridgeApproval(native, plan.Thread, plan.Message)
		return record.ID, err
	default:
		return 0, errors.New("unknown approval step")
	}
}

func checkMailApprovalReadOnly(ctx context.Context, native nativeRead, reference string, propID *int64,
	ownerThread *int64) (core.ApprovalEvidence, *core.MailApproval, []core.Refusal, error) {
	tr := native.rt.tr
	plan, err := core.PlanApproval(native.conf.Opt("approval", "verify"), native.conf.Opt("notification", "mode"),
		&reference, tr)
	if err != nil {
		var refErr *core.RefusalsError
		if errors.As(err, &refErr) {
			return core.ApprovalEvidence{}, nil, refErr.Refusals, nil
		}
		return core.ApprovalEvidence{}, nil, nil, err
	}
	switch plan.Step {
	case core.ApprovalDeclare:
		return core.ApprovalEvidence{Present: true, CheckStatus: core.ApprovalStatusUnverified, Source: core.ApprovalSourceDeclared},
			&core.MailApproval{Source: core.ApprovalSourceDeclared}, nil, nil
	case core.ApprovalCheckNotes:
		rec, err := native.db.CheckNotesApprovalReadOnly(ctx, plan.NotesID, tr)
		if err != nil {
			var refErr *core.RefusalsError
			if errors.As(err, &refErr) {
				return core.ApprovalEvidence{}, nil, refErr.Refusals, nil
			}
			return core.ApprovalEvidence{}, nil, nil, err
		}
		used, err := native.db.ApprovalUsedForMail(ctx, rec.ID, propID)
		if err != nil {
			return core.ApprovalEvidence{}, nil, nil, err
		}
		return core.ApprovalEvidence{Present: true, CheckStatus: rec.CheckStatus, Source: rec.Source},
			&core.MailApproval{Source: core.ApprovalSourceNotes, AlreadyUsed: used}, nil, nil
	case core.ApprovalAskBridge:
		return checkBridgeApprovalReadOnly(ctx, native, plan.Thread, plan.Message, propID, ownerThread)
	default:
		return core.ApprovalEvidence{}, nil, nil, errors.New("unknown approval step")
	}
}

func checkBridgeApprovalReadOnly(ctx context.Context, native nativeRead, thread, message int64,
	propID, ownerThread *int64) (core.ApprovalEvidence, *core.MailApproval, []core.Refusal, error) {
	tr := native.rt.tr
	cached, err := native.db.ApprovalByThreadMsg(ctx, thread, message)
	if err != nil {
		return core.ApprovalEvidence{}, nil, nil, err
	}
	if cached != nil && cached.CheckStatus == core.ApprovalStatusVerified {
		used, err := native.db.ApprovalUsedForMail(ctx, cached.ID, propID)
		if err != nil {
			return core.ApprovalEvidence{}, nil, nil, err
		}
		th := cached.Thread
		return core.ApprovalEvidence{Present: true, CheckStatus: cached.CheckStatus, Source: cached.Source},
			&core.MailApproval{Source: cached.Source, Thread: &th, OwnerThread: ownerThread, AlreadyUsed: used}, nil, nil
	}
	expectedAuthor, err := bridgeSetting(native, "owner_author")
	if err != nil {
		return core.ApprovalEvidence{}, nil, nil, err
	}
	msg, err := readBridgeApproval(native, thread, message)(ctx)
	if err != nil {
		var refErr *core.RefusalsError
		if errors.As(err, &refErr) {
			return core.ApprovalEvidence{}, nil, refErr.Refusals, nil
		}
		return core.ApprovalEvidence{}, nil, nil, err
	}
	check := core.VerifyBridgeApproval(msg, strconv.FormatInt(thread, 10), expectedAuthor)
	if refusal := core.BridgeApprovalRefusal(check, thread, message, expectedAuthor, tr); refusal != nil {
		var refErr *core.RefusalsError
		if errors.As(refusal, &refErr) {
			return core.ApprovalEvidence{}, nil, refErr.Refusals, nil
		}
		return core.ApprovalEvidence{}, nil, nil, refusal
	}
	th := thread
	return core.ApprovalEvidence{Present: true, CheckStatus: check.Status, Source: core.ApprovalSourceBridge},
		&core.MailApproval{Source: core.ApprovalSourceBridge, Thread: &th, OwnerThread: ownerThread}, nil, nil
}

func readForwardMailOriginal(ctx context.Context, native nativeRead, conn core.ConnectorRead,
	msg *store.PreflightMessageRow, provider string) ([]core.MailFile, string, string) {
	tr := native.rt.tr
	files, err := conn.ListAttachments(ctx, msg.RefMessage)
	if err != nil {
		var ext *core.ConnectorError
		if errors.As(err, &ext) && ext.StaleReference {
			if refreshed, rerr := tryRefreshMovedMail(ctx, native, conn, msg); rerr == nil {
				msg.RefMessage = refreshed.RefMessage // the write that follows starts from the new reference
				files, err = conn.ListAttachments(ctx, refreshed.RefMessage)
			} else {
				err = rerr
			}
		}
	}
	if err != nil {
		var ext *core.ConnectorError
		if errors.As(err, &ext) && ext.StaleReference {
			return nil, tr.T("msg.services_mail.stale_id_no_forward", core.StringParam("detail", staleIDDetailFor(provider, tr))),
				tr.T("msg.services_mail.not_read_from_graph", core.StringParam("erreur", "ConnectorError"))
		}
		detail := "Exception"
		errName := "Exception"
		if errors.As(err, &ext) {
			detail = core.CutExternalReason(ext.Error())
			errName = "ErreurExterne" //nolint:misspell // type name matching Python type(e).__name__
		}
		return nil, tr.T("msg.services_mail.original_attachments_not_read_no_forward", core.StringParam("erreur", detail)),
			tr.T("msg.services_mail.not_read_from_graph", core.StringParam("erreur", errName))
	}
	out := make([]core.MailFile, len(files))
	for i, f := range files {
		out[i] = core.MailFile{Name: f.Name, Size: f.Size}
	}
	return out, "", ""
}

func renderMailDryRun(native nativeRead, s mailWriteSummary) core.Value {
	tr := native.rt.tr
	allMailFiles := core.ToMailFiles(slices.Concat(s.attachments, s.inlineImages))
	origNames := make([]core.Value, len(s.origAttachments))
	for i, f := range s.origAttachments {
		origNames[i] = core.StringValue(f.Name)
	}
	planned := make([]core.Value, len(s.plannedCalls))
	for i, call := range s.plannedCalls {
		planned[i] = core.ObjectValue(call)
	}
	preflightVal := s.preflightRef
	if preflightVal == "" {
		preflightVal = tr.M("msg.services_mail.preflight_absent")
	}
	fields := []core.Field{
		fld("marque_calculee", core.StringValue(core.MarkSentence(s.mode.Mark, s.mode.MarkedText, true, tr))), //nolint:misspell // internal key, translated at the boundary
		fld("autorise", core.BoolValue(len(s.refusals) == 0)),                                                 //nolint:misspell // internal key, translated at the boundary
		fld("simule", core.BoolValue(s.dryRun)),                                                               //nolint:misspell // internal key, translated at the boundary
		fld("operation", core.StringValue(s.operation)),
		fld("brouillon", core.BoolValue(s.draft)), //nolint:misspell // internal key, translated at the boundary
		fld("destinataires", core.MailRecipientsValue(s.recipients.MailRecipients)),
		fld("alertes_domaine", core.MailDomainAlertsValue(s.domainAlerts)),                                                             //nolint:misspell // internal key, translated at the boundary
		fld("objet_final", core.StringValue(s.subject)),                                                                                //nolint:misspell // internal key, translated at the boundary
		fld("corps_html", core.StringValue(s.html)),                                                                                    //nolint:misspell // internal key, translated at the boundary
		fld("marque", core.StringValue(s.mode.Mark)),                                                                                   //nolint:misspell // internal key, translated at the boundary
		fld("mode", core.StringValue(s.mode.Send)),                                                                                     //nolint:misspell // internal key, translated at the boundary
		fld("pieces_jointes", core.AttachmentPublicValue(s.attachments)),                                                               //nolint:misspell // internal key, translated at the boundary
		fld("images_en_ligne", core.AttachmentPublicValue(s.inlineImages)),                                                             //nolint:misspell // internal key, translated at the boundary
		fld("pieces_du_mail_d_origine", core.ListValue(origNames)),                                                                     //nolint:misspell // internal key, translated at the boundary
		fld("brouillon_attendu", core.MailExpectedDraftValue(s.subject, s.recipients.MailRecipients, allMailFiles, s.origAttachments)), //nolint:misspell // internal key, translated at the boundary
		fld("comparaison_attendue", core.StringValue(tr.T("msg.services_mail.expected_comparison"))),                                   //nolint:misspell // internal key, translated at the boundary
		fld("appels_graph_prevus", core.ListValue(planned)),                                                                            //nolint:misspell // internal key, translated at the boundary
		fld("refus", mailDryRunRefusalsValue(s.refusals)),                                                                              //nolint:misspell // internal key, translated at the boundary
		fld("explication_mode", stringListValue(s.mode.Explanation)),                                                                   //nolint:misspell // internal key, translated at the boundary
		fld("preflight", core.StringValue(preflightVal)),
	}
	if s.origAttachErr != "" {
		fields = append(fields, fld("avertissement_pieces_origine", core.StringValue(s.origAttachErr))) //nolint:misspell // internal key, translated at the boundary
	}
	sizes := make([]int64, len(allMailFiles))
	for i, f := range allMailFiles {
		sizes[i] = f.Size
	}
	if bigWarn := core.AttachmentsTotalWarning(sizes, tr); bigWarn != "" {
		fields = append(fields, fld("avertissement_pieces", core.StringValue(bigWarn))) //nolint:misspell // internal key, translated at the boundary
	}
	if len(s.movedShown) > 0 {
		fields = append(fields, fld("discussion_a_bouge", mailMovedShownValue(s.movedShown))) //nolint:misspell // internal key, translated at the boundary
	}
	return objectOf(fields...)
}

func mailDryRunRefusalsValue(refusals []core.Refusal) core.Value {
	items := make([]core.Value, len(refusals))
	for i, ref := range refusals {
		fields := []core.Field{
			fld("code", core.StringValue(core.PublicCode(ref.Code))),
			fld("raison", core.StringValue(ref.Reason)), //nolint:misspell // internal key, translated at the boundary
			fld("regle", core.StringValue(ref.Rule)),    //nolint:misspell // internal key, translated at the boundary
		}
		if ref.RuleFirst {
			fields[1], fields[2] = fields[2], fields[1]
		}
		if ref.Messages != nil {
			fields = append(fields, fld("messages", stringListValue(ref.Messages)))
		}
		items[i] = objectOf(fields...)
	}
	return core.ListValue(items)
}

func mailMovedShownValue(shown []core.ShownMessage) core.Value {
	items := make([]core.Value, len(shown))
	for i, m := range shown {
		items[i] = objectOf(
			fld("ref_message", core.StringValue(m.Ref)), //nolint:misspell // internal key, translated at the boundary
			fld("quand_paris", core.StringValue(m.At)),  //nolint:misspell // internal key, translated at the boundary
			fld("auteur", core.StringValue(m.Author)),   //nolint:misspell // internal key, translated at the boundary
			fld("texte", core.StringValue(m.Text)),      //nolint:misspell // internal key, translated at the boundary
			fld("tronque", core.BoolValue(m.Truncated)), //nolint:misspell // internal key, translated at the boundary
		)
	}
	return core.ListValue(items)
}
