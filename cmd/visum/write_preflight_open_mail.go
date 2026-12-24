// Mail-operation opening for `preflight open --action mail --mail-operation …` (ported from
// `services_mail.preparer_ouverture`, `_message_mail`, `_connecteur_pour`, `adresses_de_titulaire`,
// `resoudre_listes`, `resoudre_bcc`, and `pieces_origine` of `assistant/services_mail.py`).
// Routing and message/channel checks run read-only first so any non-native mail connector delegates cleanly
// to Python before anything is written to SQLite.
package main

import (
	"cmp"
	"context"
	"errors"
	"os"
	"slices"
	"strings"

	"github.com/human-in-command/visum/internal/connectors/demo"
	"github.com/human-in-command/visum/internal/connectors/imap"
	"github.com/human-in-command/visum/internal/connectors/m365"
	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

type mailOpenPlan struct {
	operation    string
	provider     string
	accountCfg   *core.Compte
	spaces       core.SpaceAccounts
	native       bool
	channel      *store.PreflightChannelFull
	msg          *store.PreflightMessageRow
	trialAccount *core.ReachAccount
}

type mailOpenOutcome struct {
	channel  *store.PreflightChannelFull
	msg      *store.PreflightMessageRow
	prepared core.MailOpenPrepared
	lines    []core.MailRecipientDetail
	warnings []string // emitted via ctx.avertir during preparer_ouverture (owner address reading)
}

func planMailOpen(ctx context.Context, native nativeRead, v *leafValues, mailOp string,
	msg *store.PreflightMessageRow, channel *store.PreflightChannelFull) (mailOpenPlan, error) {
	tr := native.rt.tr
	trial, _, err := native.db.Setting(ctx, demoMarkerKey)
	if err != nil {
		return mailOpenPlan{}, err
	}
	if mailOp == core.MailForward || mailOp == core.MailReply {
		if msg == nil {
			return mailOpenPlan{}, &core.AppError{Reason: tr.T("msg.services_mail.message_required",
				core.StringParam("operation", tr.Name(core.CategoryCommands, mailOp)))}
		}
		if channel == nil {
			channel, err = native.db.PreflightChannelFullOf(ctx, msg.ChannelID)
			if err != nil {
				return mailOpenPlan{}, err
			}
		}
		if channel.Type != core.ChannelMail {
			return mailOpenPlan{}, &core.AppError{Reason: tr.T("msg.services_mail.not_a_mail",
				core.IntParam("id", msg.ID), core.StringParam("type", channel.Type))}
		}
		if msg.RefMessage == "" {
			key := "msg.services_mail.no_remote_id_reply"
			if mailOp == core.MailForward {
				key = "msg.services_mail.no_remote_id_forward"
			}
			return mailOpenPlan{}, &core.AppError{Reason: tr.T(key, core.IntParam("id", msg.ID))}
		}
		return planMailOpenForChannel(ctx, native, mailOp, trial == "1", msg, channel)
	}
	if msg != nil {
		return mailOpenPlan{}, &core.AppError{Reason: tr.T("msg.services_mail.create_without_message")}
	}
	plan, err := planMailOpenForCreate(native, v, mailOp, trial == "1")
	if err != nil || v.text("connecteur") != "" { //nolint:misspell // internal dest name
		return plan, err
	}
	account, err := trialReachAccount(ctx, native, v.text("compte")) //nolint:misspell // internal dest name
	if err != nil || account != nil {
		plan.trialAccount, plan.provider, plan.accountCfg = account, demo.Name, nil
		if account != nil {
			plan.accountCfg = &core.Compte{Slug: account.Slug, Provider: demo.Name, Active: true}
		}
	}
	return plan, err
}

func planMailOpenForChannel(ctx context.Context, native nativeRead, mailOp string, isTrial bool,
	msg *store.PreflightMessageRow, channel *store.PreflightChannelFull) (mailOpenPlan, error) {
	spaces, err := readHeldSpaces(native, native.conf)
	if err != nil {
		return mailOpenPlan{}, &core.AppError{Code: core.CodeConfigInvalid, Reason: err.Error()}
	}
	var slug string
	if channel.AccountID != nil {
		var found bool
		if slug, _, found, err = native.db.AccountOfID(ctx, *channel.AccountID); err != nil {
			return mailOpenPlan{}, err
		} else if !found {
			slug = ""
		}
	}
	prov := channel.System
	if prov == "" {
		if isTrial {
			prov = demo.Name
		} else {
			prov = activeSystemOf(native.conf)
		}
	}
	var accCfg *core.Compte
	if slug != "" {
		accCfg = core.AccountFor(spaces.Accounts, prov, slug)
	}
	return mailOpenPlan{
		operation: mailOp, provider: prov, accountCfg: accCfg,
		spaces: spaces, native: true, channel: channel, msg: msg,
	}, nil
}

func planMailOpenForCreate(native nativeRead, v *leafValues, mailOp string, isTrial bool) (mailOpenPlan, error) {
	tr := native.rt.tr
	spaces, err := readHeldSpaces(native, native.conf)
	if err != nil {
		return mailOpenPlan{}, &core.AppError{Code: core.CodeConfigInvalid, Reason: err.Error()}
	}
	bySlug := map[string]core.Espace{}
	for _, e := range spaces.Spaces {
		bySlug[e.Slug] = e
	}
	reqAcc := strings.TrimSpace(v.text("compte"))      //nolint:misspell // internal dest name
	reqConn := strings.TrimSpace(v.text("connecteur")) //nolint:misspell // internal dest name
	reqSpace := strings.TrimSpace(v.text("espace"))    //nolint:misspell // internal dest name
	var prov string
	var accCfg *core.Compte
	switch {
	case reqAcc != "" || reqConn != "":
		filt := core.FilterAccounts(spaces.Accounts, bySlug, core.AccountFilter{
			Space: reqSpace, Account: reqAcc, Connector: reqConn,
		}, false)
		if len(filt) > 1 {
			slugs := make([]string, len(filt))
			for i, c := range filt {
				slugs[i] = c.Slug
			}
			return mailOpenPlan{}, &core.AppError{
				Code: "reference_ambigue", //nolint:misspell // internal error code
				Reason: tr.T("msg.connecteurs.several_accounts_match",
					core.StringParam("accounts", strings.Join(slugs, ", "))),
			}
		}
		if len(filt) == 1 {
			c := filt[0]
			prov, accCfg = c.Provider, &c
		} else {
			prov = cmp.Or(reqAcc, reqConn)
		}
	case reqSpace != "":
		filter := core.AccountFilter{Space: reqSpace}
		filt := core.FilterAccounts(spaces.Accounts, bySlug, filter, true)
		if len(filt) == 0 {
			return mailOpenPlan{}, core.NoActiveAccountError(spaces, filter, tr)
		}
		c := filt[0]
		prov, accCfg = c.Provider, &c
	default:
		active := core.FilterAccounts(spaces.Accounts, bySlug, core.AccountFilter{}, true)
		if isTrial {
			prov = demo.Name
			if len(active) > 0 && active[0].Provider == demo.Name {
				c := active[0]
				accCfg = &c
			}
		} else if len(active) > 0 {
			c := active[0]
			prov, accCfg = c.Provider, &c
		} else {
			prov = activeSystemOf(native.conf)
		}
	}
	return mailOpenPlan{operation: mailOp, provider: prov, accountCfg: accCfg, spaces: spaces, native: true}, nil
}

type mailFallbackConnector struct {
	core.ConnectorRead
	caps    core.ConnectorCapabilities
	openErr error
}

func (c mailFallbackConnector) Capabilities() core.ConnectorCapabilities { return c.caps }

func (c mailFallbackConnector) Owner(context.Context) (core.SourceAccount, error) {
	return core.SourceAccount{}, nil
}

func (c mailFallbackConnector) ListAttachments(context.Context, string) ([]core.SourceFile, error) {
	return nil, c.openErr
}

func executeMailOpen(ctx context.Context, native nativeRead, v *leafValues, plan mailOpenPlan) (mailOpenOutcome, error) {
	tr := native.rt.tr
	if err := requireRoutedAccount(ctx, native, plan.accountCfg); err != nil {
		return mailOpenOutcome{}, err
	}
	conn, err := openNamedConnector(native, plan.provider, plan.accountCfg)
	if err != nil {
		if caps, ok := staticPlainTextCapabilities(plan.provider); ok && isAuthConnectorFailure(err) {
			conn = mailFallbackConnector{caps: caps, openErr: err}
		} else {
			return mailOpenOutcome{}, err
		}
	}
	channel, err := resolveMailOpenChannel(ctx, native, plan)
	if err != nil {
		return mailOpenOutcome{}, err
	}
	ownerAddrs, ownerDomain, ctxWarns, err := readOwnerMailIdentity(ctx, native, conn)
	if err != nil {
		return mailOpenOutcome{}, err
	}
	calc, details, origMail, origSubject, err := resolveMailDraft(ctx, native, v, plan, ownerAddrs, conn)
	if err != nil {
		return mailOpenOutcome{}, err
	}
	allFiles, fileRefusals := inspectMailOpenFiles(v, native.conf, tr)
	if len(fileRefusals) > 0 {
		return mailOpenOutcome{}, core.NewRefusals(fileRefusals...)
	}
	msg := plan.msg
	var origAtts, mailWarns []string
	if plan.operation == core.MailForward {
		var origWarn string
		origAtts, msg, origWarn = readForwardOriginalAttachments(ctx, native, conn, msg, plan.provider)
		if origWarn != "" {
			mailWarns = append(mailWarns, origWarn)
		}
	}
	domainAlerts, extraWarns := collectMailOpenWarnings(calc.MailRecipients, allFiles, ownerDomain, tr)
	mailWarns = append(mailWarns, extraWarns...)
	prep := core.MailOpenPrepared{
		Operation: plan.operation, Resolved: calc, Details: details, DomainAlerts: domainAlerts,
		Files: allFiles, OriginalAttachments: origAtts, Warnings: mailWarns,
		DefaultSubject: core.FinalMailSubject(plan.operation, "", origSubject),
		BeyondProposal: core.MailBeyondProposal(plan.operation, origMail, calc.MailRecipients, ownerAddrs, len(allFiles), tr),
		OwnerDomain:    ownerDomain,
	}
	_, lines := core.MailOpenRecipients(prep)
	return mailOpenOutcome{channel: channel, msg: msg, prepared: prep, lines: lines, warnings: ctxWarns}, nil
}

func resolveMailOpenChannel(ctx context.Context, native nativeRead, plan mailOpenPlan) (*store.PreflightChannelFull, error) {
	if plan.operation != core.MailCreate {
		return plan.channel, nil
	}
	var accountID, spaceID *int64
	switch {
	case plan.trialAccount != nil:
		accountID, spaceID = &plan.trialAccount.ID, &plan.trialAccount.SpaceID
	case plan.accountCfg != nil:
		synced, err := native.db.SyncSpaceAccounts(ctx, plan.spaces)
		if err != nil {
			return nil, err
		}
		if row, ok := synced.Accounts[plan.accountCfg.Slug]; ok {
			aid, eid := row.AccountID, row.SpaceID
			accountID, spaceID = &aid, &eid
		}
	}
	return native.db.EnsureNewMailChannel(ctx, plan.provider, accountID, spaceID)
}

func resolveMailDraft(ctx context.Context, native nativeRead, v *leafValues, plan mailOpenPlan,
	ownerAddrs []string, conn core.ConnectorRead) (core.ResolvedRecipients, map[string]core.MailRecipientDetail,
	*core.OriginalMail, string, error) {
	tr := native.rt.tr
	toAddrs, ccAddrs, bccAddrs, details, err := resolveAllMailRecipients(ctx, native.db, v, tr)
	if err != nil {
		return core.ResolvedRecipients{}, nil, nil, "", err
	}
	var origMail *core.OriginalMail
	origSubject := ""
	if plan.msg != nil {
		origMail = &core.OriginalMail{ID: plan.msg.ID, AuthorMail: plan.msg.AuthorMail, FromOwner: plan.msg.FromOwner, Subject: plan.msg.Subject}
		origSubject = plan.msg.Subject
	}
	calc := core.ResolveMailRecipients(core.MailDraftRecipients{
		Operation: plan.operation, Original: origMail,
		Declared: core.MailRecipients{To: toAddrs, Cc: ccAddrs, Bcc: bccAddrs}, Owner: ownerAddrs,
	}, tr)
	if len(calc.Errors) > 0 {
		return core.ResolvedRecipients{}, nil, nil, "", &core.AppError{Reason: tr.T("msg.services_mail.recipients_errors",
			core.StringParam("erreurs", strings.Join(calc.Errors, tr.ListSeparator())))}
	}
	if refusals := core.MailBlindCopyRefusal(calc.Bcc, conn.Capabilities().BlindCopy, plan.provider, tr); len(refusals) > 0 {
		return core.ResolvedRecipients{}, nil, nil, "", core.NewRefusals(refusals...)
	}
	for _, addr := range slices.Concat(calc.To, calc.Cc, calc.Bcc) {
		if _, ok := details[addr]; ok {
			continue
		}
		pid, name, perr := native.db.PersonOfMailAddress(ctx, addr)
		if perr != nil {
			return core.ResolvedRecipients{}, nil, nil, "", perr
		}
		details[addr] = core.MailRecipientDetail{Address: addr, PersonID: pid, Name: cmp.Or(name, addr)}
	}
	blocklist := ""
	if native.conf != nil {
		blocklist = native.conf.Opt("mail", "jamais_ecrire") //nolint:misspell // INI key shared with Python
	}
	if refusals := core.CheckMailBlocklist(calc.MailRecipients, blocklist, tr); len(refusals) > 0 {
		return core.ResolvedRecipients{}, nil, nil, "", core.NewRefusals(refusals...)
	}
	return calc, details, origMail, origSubject, nil
}

func collectMailOpenWarnings(recipients core.MailRecipients, files []core.InspectedAttachment,
	ownerDomain string, tr *core.Translator) ([]core.DomainAlert, []string) {
	var warns []string
	sizes := make([]int64, len(files))
	for i, f := range files {
		sizes[i] = f.Size
	}
	if bigWarn := core.AttachmentsTotalWarning(sizes, tr); bigWarn != "" {
		warns = append(warns, bigWarn)
	}
	domainAlerts := core.DomainAlerts(recipients, ownerDomain)
	for _, a := range domainAlerts {
		warns = append(warns, core.DomainAlertWarning(a, tr))
	}
	return domainAlerts, warns
}

func readOwnerMailIdentity(ctx context.Context, native nativeRead, conn core.ConnectorRead) ([]string, string, []string, error) {
	tr := native.rt.tr
	var warnings []string
	var addrs []string
	if acc, err := conn.Owner(ctx); err != nil {
		var ext *core.ConnectorError
		if errors.As(err, &ext) {
			warnings = append(warnings, tr.T("msg.services_mail.account_address_not_read", core.StringParam("erreur", ext.Error())))
		} else {
			return nil, "", nil, err
		}
	} else {
		addrs = slices.Clone(acc.Addresses)
		if len(addrs) == 0 && acc.Mail != "" {
			addrs = []string{acc.Mail}
		}
	}
	if len(addrs) == 0 {
		var err error
		if addrs, err = native.db.OwnerMailAddressesInDB(ctx); err != nil {
			return nil, "", nil, err
		}
	}
	if len(addrs) == 0 {
		warnings = append(warnings, tr.T("msg.services_mail.owner_address_unknown"))
	}
	if domProvider, ok := conn.(interface{ InternalDomain() string }); ok {
		return addrs, domProvider.InternalDomain(), warnings, nil
	}
	domain := ""
	if len(addrs) > 0 {
		domain, _ = core.MailDomain(addrs[0])
	}
	return addrs, domain, warnings, nil
}

func resolveAllMailRecipients(ctx context.Context, db *store.DB, v *leafValues,
	tr *core.Translator) (to, cc, bcc []string, details map[string]core.MailRecipientDetail, err error) {
	details = map[string]core.MailRecipientDetail{}
	bccDetails := map[string]core.MailRecipientDetail{}
	for _, ref := range v.all("to") {
		d, rerr := db.ResolveMailRecipient(ctx, ref, tr)
		if rerr != nil {
			return nil, nil, nil, nil, rerr
		}
		details[d.Address] = d
		to = append(to, d.Address)
	}
	for _, ref := range v.all("cc") {
		d, rerr := db.ResolveMailRecipient(ctx, ref, tr)
		if rerr != nil {
			return nil, nil, nil, nil, rerr
		}
		details[d.Address] = d
		cc = append(cc, d.Address)
	}
	for _, ref := range v.all("bcc") {
		d, rerr := db.ResolveMailRecipient(ctx, ref, tr)
		if rerr != nil {
			return nil, nil, nil, nil, rerr
		}
		bccDetails[d.Address] = d
		bcc = append(bcc, d.Address)
	}
	for k, d := range bccDetails {
		if _, exists := details[k]; !exists {
			details[k] = d
		}
	}
	return to, cc, bcc, details, nil
}

func inspectMailOpenFiles(v *leafValues, conf *core.INIFile, tr *core.Translator) ([]core.InspectedAttachment, []core.Refusal) {
	home, _ := os.UserHomeDir()
	forbidden := mailForbiddenExtensions(conf)
	attItems, attRefusals := inspectAllAttachments(v.all("joindre"), forbidden, home, tr) //nolint:misspell // internal dest name
	inlItems, inlRefusals := inspectInlineImages(v.all("inline"), forbidden, home, tr)
	dupRefusals := core.CheckDuplicateAttachmentNames(attItems, inlItems, tr)
	refusals := slices.Concat(attRefusals, inlRefusals, dupRefusals)
	if len(refusals) > 0 {
		return nil, refusals
	}
	return append(attItems, inlItems...), nil
}

func readForwardOriginalAttachments(ctx context.Context, native nativeRead, conn core.ConnectorRead,
	msg *store.PreflightMessageRow, provider string) ([]string, *store.PreflightMessageRow, string) {
	tr := native.rt.tr
	files, err := conn.ListAttachments(ctx, msg.RefMessage)
	if err != nil {
		var ext *core.ConnectorError
		if errors.As(err, &ext) && ext.StaleReference {
			if refreshed, rerr := tryRefreshMovedMail(ctx, native, conn, msg); rerr == nil {
				msg = refreshed
				files, err = conn.ListAttachments(ctx, msg.RefMessage)
			} else {
				err = rerr
			}
		}
	}
	if err != nil {
		var ext *core.ConnectorError
		if errors.As(err, &ext) && ext.StaleReference {
			detail := staleIDDetailFor(provider, tr)
			return nil, msg, tr.T("msg.services_mail.stale_id_check", core.StringParam("detail", detail))
		}
		detail := "Exception"
		if errors.As(err, &ext) {
			detail = core.CutExternalReason(ext.Error())
		}
		return nil, msg, tr.T("msg.services_mail.original_attachments_not_read_check", core.StringParam("erreur", detail))
	}
	names := make([]string, len(files))
	for i, f := range files {
		names[i] = f.Name
	}
	return names, msg, ""
}

func tryRefreshMovedMail(ctx context.Context, native nativeRead, conn core.ConnectorRead,
	msg *store.PreflightMessageRow) (*store.PreflightMessageRow, error) {
	tr := native.rt.tr
	if strings.TrimSpace(msg.InternetMessageID) == "" {
		return nil, &core.ConnectorError{Code: core.CodeExternal,
			Reason: tr.T("msg.services_mail.stale_id_no_internet_id", core.IntParam("id", msg.ID))}
	}
	finder, ok := conn.(core.ConnectorMailFinder)
	if !ok {
		return nil, &core.ConnectorError{Code: core.CodeExternal, Reason: "FindMail unsupported"}
	}
	refs, err := finder.FindMail(ctx, msg.InternetMessageID)
	if err != nil {
		return nil, err
	}
	if len(refs) != 1 || refs[0] == "" {
		return nil, &core.ConnectorError{Code: core.CodeExternal,
			Reason: tr.T("msg.services_mail.no_id_for_found_mail",
				core.IntParam("id", msg.ID), core.StringParam("internet_id", msg.InternetMessageID))}
	}
	fresh, err := conn.ReadMail(ctx, refs[0])
	if err != nil {
		return nil, err
	}
	return native.db.MoveMailRef(ctx, msg.ID, fresh, nowISO(native), tr)
}

func staleIDDetailFor(provider string, tr *core.Translator) string {
	switch provider {
	case m365.Name:
		if tr != nil {
			return tr.T("msg.m365_analyse.graph_id_stale")
		}
		return "mail not found under this Graph id: it has probably moved to another folder; the next collection will update the id"
	case imap.Name:
		return "mail not found under this IMAP UID (deleted or moved?)"
	default:
		return "mail not found"
	}
}
