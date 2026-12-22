// Pure command-level guardrails, helpers, and dry-run builders for `mail create`, `mail reply`, and
// `mail forward` (ported from `assistant/services_mail.py` and `assistant/services_envoi.py`): manual tag
// refusal, unread attachment count, approval trace labels, expected draft rendering, domain alert rendering,
// and the full ordered `EvaluateMailWrite` gate. Pure: no DB, no disk, no network.

package core

import (
	"slices"
	"strings"
)

// StripSpaces trims leading and trailing whitespace the way Python's `str.strip()` does.
func StripSpaces(text string) string { return pythonStrip(text) }

// CheckManualMailTag refuses a hand-written assistant signature tag when the resolved mark is not `marquee`
// (`cmd_mail` manual-tag check).
func CheckManualMailTag(text, mark string, tr *Translator) []Refusal {
	if mark == MarkMarquee {
		return nil
	}
	if strings.HasPrefix(strings.TrimLeftFunc(text, searchSpace), DefaultMarkText) {
		return []Refusal{{
			Code:      CodeManualMark,
			RuleFirst: true,
			Rule:      tr.T("regle.marque_manuelle"),
			Reason:    tr.T("msg.services_mail.manual_tag", StringParam("marque", DefaultMarkText)),
		}}
	}
	return nil
}

// MailUnreadAttachments counts unread attachments on an original mail (`nb_pieces_non_lues`).
// A mail flagged as having attachments with no recorded attachment rows counts as 1 (fail closed).
func MailUnreadAttachments(hasAttachments bool, readTimes []*string) int {
	if !hasAttachments {
		return 0
	}
	if len(readTimes) == 0 {
		return 1
	}
	unread := 0
	for _, ts := range readTimes {
		if ts == nil || *ts == "" {
			unread++
		}
	}
	return unread
}

// TraceApprovals formats the unique approval labels a mail rests on, or "-" when none (`trace_paroles`).
func TraceApprovals(rows []*ApprovalRow, tr *Translator) string {
	var seen []string
	for _, row := range rows {
		if row == nil {
			continue
		}
		label := ApprovalLabel(*row, tr)
		if label != "" && !slices.Contains(seen, label) {
			seen = append(seen, label)
		}
	}
	if len(seen) == 0 {
		return "-"
	}
	return strings.Join(seen, " + ")
}

// MailChannelMissingRefusal refuses creating a mail when the `mail-nouveau` pseudo-channel is absent.
func MailChannelMissingRefusal(tr *Translator) Refusal {
	return Refusal{
		Code:      CodeMailChannelMissing,
		RuleFirst: true,
		Rule:      preflightRule,
		Reason:    tr.M("msg.services_mail.no_new_mail_channel"),
	}
}

// MailConnectorClosedRefusal refuses a real send when the connector only permits drafts (`mode_brouillon`).
func MailConnectorClosedRefusal(reason string, tr *Translator) Refusal {
	return Refusal{
		Code:      CodeDraftMode,
		RuleFirst: true,
		Rule:      tr.T("rule_label.connector"),
		Reason:    reason,
	}
}

// MailUncertainRefusal refuses a send blocked by an existing uncertain mail delivery reservation.
func MailUncertainRefusal(sendID int64, tr *Translator) Refusal {
	reason := tr.M("msg.services_mail.uncertain_send_pending", IntParam("id", sendID))
	if sendID == 0 { // a delivery the reach of the client key does not hold is not named (#794)
		reason = tr.T("msg.services_mail.uncertain_reservation")
	}
	return Refusal{
		Code:      CodeMailUncertain,
		RuleFirst: true,
		Rule:      tr.T("msg.services_mail.rule_single_send"),
		Reason:    reason,
	}
}

// MailAlreadySentWarning warns that an identical mail has already been sent.
func MailAlreadySentWarning(sendID int64, tr *Translator) string {
	return tr.T("msg.services_mail.identical_already_sent", IntParam("id", sendID))
}

// MailChannelTypeForProposal returns the channel type of a proposal: the original mail's channel type when
// the proposal targets the same message, otherwise the proposal's own channel type (`_type_canal`).
func MailChannelTypeForProposal(proposalChannelType string, proposalMessageID, originalMessageID *int64,
	originalChannelType string) string {
	if originalMessageID != nil && proposalMessageID != nil && *proposalMessageID == *originalMessageID {
		return originalChannelType
	}
	return proposalChannelType
}

// ParseMailFilesJSON decodes stored `preflight.pieces_jointes` JSON into `[]MailFile`.
func ParseMailFilesJSON(stored string) ([]MailFile, bool) {
	trimmed := strings.TrimSpace(stored)
	if trimmed == "" || trimmed == "null" {
		return []MailFile{}, true
	}
	val, err := decodeValue([]byte(trimmed))
	if err != nil || val.Kind != ValueList {
		return nil, false
	}
	files := make([]MailFile, 0, len(val.List))
	for _, item := range val.List {
		if item.Kind != ValueObject {
			return nil, false
		}
		nameVal, hasName := item.Object.Get("nom")    //nolint:misspell // stored key shared with Python
		sizeVal, hasSize := item.Object.Get("taille") //nolint:misspell // stored key shared with Python
		sealVal, _ := item.Object.Get("sha256")
		cidVal, _ := item.Object.Get("cid")
		if !hasName || nameVal.Kind != ValueString || !hasSize || sizeVal.Kind != ValueInt {
			return nil, false
		}
		files = append(files, MailFile{
			Name:      nameVal.Text,
			Size:      sizeVal.Int,
			Seal:      sealVal.Text,
			ContentID: cidVal.Text,
		})
	}
	return files, true
}

// MailDomainAlertsValue formats out-of-domain recipient alerts for the dry-run summary.
func MailDomainAlertsValue(alerts []DomainAlert) Value {
	items := make([]Value, len(alerts))
	for i, a := range alerts {
		items[i] = ObjectValue(NewOrderedObject(
			Field{Key: "adresse", Value: StringValue(a.Address)}, //nolint:misspell // internal key, translated at the boundary
			Field{Key: "role", Value: StringValue(a.Role)},
		))
	}
	return ListValue(items)
}

// MailExpectedDraftValue builds the `brouillon_attendu` object of the dry-run summary (`_brouillon_attendu`).
func MailExpectedDraftValue(subject string, recipients MailRecipients, files, original []MailFile) Value {
	toList := func(addrs []string) Value {
		vals := make([]Value, len(addrs))
		for i, addr := range addrs {
			vals[i] = StringValue(addr)
		}
		return ListValue(vals)
	}
	var pieceItems, inlineItems []Value
	for _, f := range files {
		if f.IsInline() {
			inlineItems = append(inlineItems, ObjectValue(NewOrderedObject(
				Field{Key: "nom", Value: StringValue(f.Name)}, //nolint:misspell // internal key, translated at the boundary
				Field{Key: "taille", Value: IntValue(f.Size)}, //nolint:misspell // internal key, translated at the boundary
				Field{Key: "cid", Value: StringValue(f.ContentID)},
			)))
			continue
		}
		pieceItems = append(pieceItems, ObjectValue(NewOrderedObject(
			Field{Key: "nom", Value: StringValue(f.Name)}, //nolint:misspell // internal key, translated at the boundary
			Field{Key: "taille", Value: IntValue(f.Size)}, //nolint:misspell // internal key, translated at the boundary
		)))
	}
	for _, orig := range original {
		pieceItems = append(pieceItems, ObjectValue(NewOrderedObject(
			Field{Key: "nom", Value: StringValue(orig.Name)}, //nolint:misspell // internal key, translated at the boundary
			Field{Key: "taille", Value: IntValue(orig.Size)}, //nolint:misspell // internal key, translated at the boundary
			Field{Key: "origine", Value: BoolValue(true)},    //nolint:misspell // internal key, translated at the boundary
		)))
	}
	return ObjectValue(NewOrderedObject(
		Field{Key: "sujet", Value: StringValue(subject)}, //nolint:misspell // internal key, translated at the boundary
		Field{Key: "to", Value: toList(recipients.To)},
		Field{Key: "cc", Value: toList(recipients.Cc)},
		Field{Key: "bcc", Value: toList(recipients.Bcc)},
		Field{Key: "pieces", Value: ListValue(pieceItems)},           //nolint:misspell // internal key, translated at the boundary
		Field{Key: "images_en_ligne", Value: ListValue(inlineItems)}, //nolint:misspell // internal key, translated at the boundary
	))
}

// MailWriteGateRequest holds every pure input required to evaluate all guardrails of `mail create`,
// `mail reply`, and `mail forward` in Python's exact `cmd_mail` refusal order.
type MailWriteGateRequest struct {
	Operation              string
	ChannelMissing         bool
	RecipientErrors        []string
	Recipients             MailRecipients
	Blocklist              []string
	FileRefusals           []Refusal
	HasInlineImages        bool
	InlineImagesSupported  bool
	Provider               string
	Mode                   SendMode
	AutoSuspended          bool
	VerifyMode             string
	Proposal               *ProposalDecision
	DecidedProposal        *DecidedProposal
	ProposalValidatedText  string
	Approval               ApprovalEvidence
	ApprovalGiven          bool
	MailApproval           *MailApproval
	ApprovalRefusals       []Refusal
	ExtraApproval          ApprovalEvidence
	ExtraMailApproval      *MailApproval
	ExtraApprovalRefusals  []Refusal
	Original               *OriginalMail
	Owner                  []string
	Subject                string
	Text                   string
	Files                  []MailFile
	UnreadAttachments      int
	BlindCopySupported     bool
	Draft                  bool
	ConnectorDraftOnlyMsg  string
	CheckPreflight         bool
	Preflight              *SealedPreflight
	PreflightUse           PreflightUse
	ConfirmedMail          *ConfirmedMail
	MovedRefusals          []Refusal
	UncertainSendID        *int64
	DryRun                 bool
	SourceAttachmentsError string
	SealedRecipients       []string // recipients who are sealed: refuse person_sealed
}

// EvaluateMailWrite evaluates every guardrail of `cmd_mail` in Python's exact accumulation order;
// an empty slice is the only authorization.
func EvaluateMailWrite(req MailWriteGateRequest, tr *Translator) []Refusal {
	var refusals []Refusal
	if req.ChannelMissing {
		refusals = append(refusals, MailChannelMissingRefusal(tr))
	}
	for _, msg := range req.RecipientErrors {
		refusals = append(refusals, invalidRecipients(tr, msg))
	}
	refusals = append(refusals, BlocklistRefusals(req.Recipients, req.Blocklist, tr)...)
	refusals = append(refusals, req.FileRefusals...)
	if req.HasInlineImages && !req.InlineImagesSupported {
		refusals = append(refusals, Refusal{
			Code:      CodeInlineImageRefused,
			RuleFirst: true,
			Rule:      tr.T("msg.mail.rule_inline_images"),
			Reason:    tr.T("msg.services_mail.inline_not_supported", StringParam("connecteur", req.Provider)),
		})
	}
	refusals = append(refusals, evalMailDecisionAndSend(req, tr)...)
	if !req.Draft && req.ConnectorDraftOnlyMsg != "" {
		refusals = append(refusals, MailConnectorClosedRefusal(req.ConnectorDraftOnlyMsg, tr))
	}
	refusals = append(refusals, CheckManualMailTag(req.Text, req.Mode.Mark, tr)...)
	if req.CheckPreflight {
		refusals = append(refusals, EvaluatePreflightUse(req.Preflight, req.PreflightUse, tr)...)
		if req.Preflight != nil {
			refusals = append(refusals, MailBindingRefusals(req.ConfirmedMail, MailContent{
				Operation:  req.Operation,
				Subject:    req.Subject,
				Recipients: req.Recipients,
				Files:      req.Files,
			}, tr)...)
		}
	}
	refusals = append(refusals, req.MovedRefusals...)
	if req.UncertainSendID != nil {
		refusals = append(refusals, MailUncertainRefusal(*req.UncertainSendID, tr))
	}
	if !req.DryRun && req.SourceAttachmentsError != "" {
		refusals = append(refusals, Refusal{
			Code:      CodeUnreadableSourceAttachments,
			RuleFirst: true,
			Rule:      tr.T("msg.services_mail.rule_draft_reread"),
			Reason:    req.SourceAttachmentsError,
		})
	}
	return refusals
}

func evalMailDecisionAndSend(req MailWriteGateRequest, tr *Translator) []Refusal {
	var refusals []Refusal
	approvalRefused := false
	var prop ProposalDecision
	if req.Proposal != nil {
		prop = *req.Proposal
		if len(req.ExtraApprovalRefusals) > 0 {
			refusals = append(refusals, req.ExtraApprovalRefusals...)
		} else if req.ExtraMailApproval != nil {
			refusals = append(refusals, MailApprovalRefusals(*req.ExtraMailApproval, tr)...)
		}
		if req.DecidedProposal != nil {
			refusals = append(refusals, ProposalMailRefusals(MailAgainstProposal{
				Proposal: *req.DecidedProposal,
				Mail: MailContent{
					Operation:  req.Operation,
					Subject:    req.Subject,
					Recipients: req.Recipients,
					Files:      req.Files,
				},
				Text:          req.Text,
				Original:      req.Original,
				Owner:         req.Owner,
				ExtraApproval: ApprovalAccepted(req.ExtraApproval, req.VerifyMode),
			}, tr)...)
		}
	} else if req.ApprovalGiven {
		if len(req.ApprovalRefusals) > 0 {
			refusals = append(refusals, req.ApprovalRefusals...)
			approvalRefused = true
		} else if req.MailApproval != nil {
			refusals = append(refusals, MailApprovalRefusals(*req.MailApproval, tr)...)
		}
	}
	sendRefusals := EvaluateMailSend(MailSendRequest{
		Operation:          req.Operation,
		Mode:               req.Mode,
		AutoSuspended:      req.AutoSuspended,
		Proposal:           prop,
		Approval:           req.Approval,
		VerifyMode:         req.VerifyMode,
		Recipients:         req.Recipients,
		UnreadAttachments:  req.UnreadAttachments,
		BlindCopySupported: req.BlindCopySupported,
		SealedRecipients:   req.SealedRecipients,
	}, tr)
	for _, r := range sendRefusals {
		if approvalRefused && r.Code == CodeProposalMissing {
			continue
		}
		refusals = append(refusals, r)
	}
	return refusals
}
