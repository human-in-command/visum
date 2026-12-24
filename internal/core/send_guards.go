//nolint:misspell // the Python names cited are French, byte for byte
package core

import (
	"regexp"
	"slices"
	"strings"
)

const (
	CodeForcedMark         = "forced_mark"
	CodeMailMark           = "mail_mark"
	CodeMessageAlreadySent = "message_already_sent"
)

// "" for a channel nothing is sent to (a calendar, a team channel).
func SendTargetKind(channelType string, guarded bool) string {
	switch channelType {
	case ChannelMail:
		return TargetMail
	case ChannelTypeChat1a1, ChannelNotes:
		if guarded {
			return TargetGroup
		}
		return TargetChat
	case ChannelTypeGroupChat:
		return TargetGroup
	default:
		return ""
	}
}

// ID is nil when the pre-flight declares no topic.
type SendDeclaredTopic struct {
	Present bool
	ID      *int64
}

// A declared topic other than the matrix line's, "no topic" included, keeps the send waiting for the owner.
func sendAutoObstacle(mode SendMode, channelType string, msg MessageForAuto, answeredAfter bool, declared SendDeclaredTopic) string {
	var ids []int64
	if declared.Present && declared.ID != nil {
		ids = []int64{*declared.ID}
	}
	obstacle := AutoObstacle(mode, channelType, &msg, answeredAfter, ids)
	if obstacle == "" && declared.Present && declared.ID == nil && mode.Send == SendAuto &&
		channelType != ChannelNotes && channelType != ChannelAgenda && mode.TopicID != nil {
		return AutoObstacleTopicToDeclare
	}
	return obstacle
}

// An automatic mode also waits for the owner when the pre-flight declares another topic.
func SendMessageMode(mode SendMode, channelType string, msg MessageForAuto, answeredAfter bool, ignored *IgnoredTopic,
	declared SendDeclaredTopic, tr *Translator) SendMode {
	if obstacle := sendAutoObstacle(mode, channelType, msg, answeredAfter, declared); obstacle != "" {
		mode = OnOwnerAgreement(mode, obstacle, &msg.ID)
	}
	return ProposeMessageMode(mode, channelType, msg, answeredAfter, ignored, tr)
}

// HTML is nil for a mail or a plain-text connector; Closed is "" when the connector leaves sending open.
type LocalSendCheck struct {
	Plain       bool
	Limit       int
	MarkedText  string
	HTML        *string
	Routed      bool
	System      string
	ChannelType string
	Mark        string
	Text        string
	Closed      string
}

func LocalSendRefusals(c LocalSendCheck, tr *Translator) []Refusal {
	refusals := []Refusal{}
	switch {
	case c.Plain:
		refusals = append(refusals, PlainSizeRefusals(c.MarkedText, c.Limit, tr)...)
	case c.HTML != nil:
		size, _ := TeamsSizeRefusals(*c.HTML, tr)
		refusals = append(refusals, size...)
	}
	if !c.Routed {
		refusals = append(refusals, Refusal{Code: CodeUnsupportedChannel, Rule: tr.T("rule_label.connectors"),
			Reason: tr.T("msg.services_envoi.no_send_connector", StringParam("systeme", c.System))})
	}
	if SendTargetKind(c.ChannelType, false) == "" {
		refusals = append(refusals, Refusal{Code: CodeUnsupportedChannel, Rule: tr.T("rule_label.connectors"),
			Reason: tr.T("msg.services_envoi.channel_type_unsupported", StringParam("type", c.ChannelType))})
	}
	if c.Mark != MarkMarquee && strings.HasPrefix(strings.TrimLeftFunc(c.Text, searchSpace), DefaultMarkText) {
		refusals = append(refusals, Refusal{Code: CodeManualMark, Rule: tr.T("regle.marque_manuelle"),
			Reason: tr.T("refus.preflight.marque_manuelle", StringParam("marque", DefaultMarkText))})
	}
	if c.Closed != "" {
		refusals = append(refusals, Refusal{Code: CodeUnsupportedChannel, RuleFirst: true, Rule: tr.T("rule_label.connector"), Reason: c.Closed})
	}
	return refusals
}

// "" when sending is open or the connector says nothing of it.
func SendClosedReason(connector string, draftOnly bool, tr *Translator) string {
	descriptor, _ := ConnectorDescriptorOf(connector)
	if !draftOnly || descriptor.SendClosedKey == "" {
		return ""
	}
	return tr.M(descriptor.SendClosedKey)
}

type MarkOverride struct {
	Chosen      string // "" when none was asked
	Default     string
	ChannelType string
	GuardTypes  []string
}

// Mark is "" with no override; it stands even when refused.
// NeedsApproval: the switch to ninja waits for the owner's approval.
type MarkOverrideOutcome struct {
	Mark          string
	Refusals      []Refusal
	NeedsApproval bool
}

// Ninja is imposed in the owner's notes chat and in a guarded channel; elsewhere it needs the owner's approval.
func DecideMarkOverride(o MarkOverride, tr *Translator) MarkOverrideOutcome {
	if o.Chosen == "" || o.Chosen == o.Default {
		return MarkOverrideOutcome{Refusals: []Refusal{}}
	}
	out := MarkOverrideOutcome{Mark: o.Chosen, Refusals: []Refusal{}}
	prefix := tr.T("msg.services_envoi.override_to_ninja_prefix")
	switch {
	case o.ChannelType == ChannelMail:
		out.Refusals = append(out.Refusals, Refusal{Code: CodeMailMark, RuleFirst: true, Reason: tr.T("regles.raison_marque_mail")})
	case o.Chosen == MarkMarquee:
	case o.ChannelType == ChannelNotes:
		out.Refusals = append(out.Refusals, Refusal{Code: CodeForcedMark, RuleFirst: true, Rule: tr.T("regle.chat_notes"),
			Reason: prefix + tr.T("msg.services_envoi.notes_mark_imposed_by_code")})
	case slices.Contains(o.GuardTypes, "terme_interdit") || slices.Contains(o.GuardTypes, "membres_exacts"): //nolint:misspell // stored guard types shared with Python
		out.Refusals = append(out.Refusals, Refusal{Code: CodeForcedMark, RuleFirst: true, Rule: tr.T("rule_label.guarded_channel"),
			Reason: prefix + tr.T("msg.services_envoi.guarded_mark_imposed_by_code")})
	default:
		out.NeedsApproval = true
	}
	return out
}

func OverrideApprovalRefusals(refusals []Refusal, tr *Translator) []Refusal {
	prefix := tr.T("msg.services_envoi.override_to_ninja_prefix")
	out := make([]Refusal, len(refusals))
	for i, r := range refusals {
		r.Reason = prefix + r.Reason
		out[i] = r
	}
	return out
}

type SendProposalCheck struct {
	Proposal            ProposalDecision
	AlreadyNotValidated bool
	MessageSent         bool
	FirstMessage        bool
}

func SendProposalRefusals(c SendProposalCheck, tr *Translator) []Refusal {
	refusals := []Refusal{}
	p := c.Proposal
	refusedByOwner := p.Answer != nil && (*p.Answer == "refuse" || *p.Answer == "sans_suite") //nolint:misspell // stored answers shared with Python
	if p.Present && !c.AlreadyNotValidated && (p.State == ProposalStateSent || refusedByOwner) {
		key := "msg.services_envoi.refused_by_owner"
		if c.FirstMessage {
			key = "msg.services_chat.refused_by_owner"
		}
		detail := tr.T(key)
		if p.State == ProposalStateSent {
			detail = tr.T("regles.proposition_deja_envoyee")
		}
		refusals = append(refusals, Refusal{Code: CodeProposalNotValidated, RuleFirst: true, Rule: tr.T("rule_label.proposal"),
			Reason: tr.T("regles.proposition_non_validee", StringParam("detail", detail))})
	}
	if !p.Present && c.MessageSent {
		refusals = append(refusals, Refusal{Code: CodeMessageAlreadySent, RuleFirst: true, Rule: tr.T("regle.envoi_unique"),
			Reason: tr.T("msg.services_envoi.message_already_sent_reply")})
	}
	return refusals
}

func SendMembersRead(channelType, target string) bool {
	return target == TargetGroup || (target == TargetChat && (channelType == ChannelTypeChat1a1 || channelType == ChannelNotes))
}

var notesSelfRef = regexp.MustCompile(`^\d+:notes$`)

func OwnNotesChat(channelType, ref string) bool {
	return channelType == ChannelNotes && notesSelfRef.MatchString(ref)
}

// Nil says nobody confirmed them.
func ExpectedSendMembers(channelType string, guard, confirmed []string) []string {
	if channelType == ChannelTypeGroupChat && len(guard) == 0 {
		if len(confirmed) == 0 {
			return nil
		}
		return slices.Clone(confirmed)
	}
	return append([]string{}, guard...)
}

func WithOwnerMail(expected []string, ownerMail string) []string {
	if expected == nil || ownerMail == "" || slices.Contains(expected, ownerMail) {
		return expected
	}
	return append(expected, ownerMail)
}

type KnownMemberAccount struct {
	Name    string
	Account string
}

func guardByName(expected string) bool {
	return strings.HasSuffix(foldKey(expected), foldKey(noAddressMark))
}

func AnyGuardByName(expected []string) bool { return slices.ContainsFunc(expected, guardByName) }

// Several accounts under one name leave the guard as it is, so the send is refused.
func GuardsByAccount(expected []string, members []SourcePerson, known []KnownMemberAccount) []string {
	out := make([]string, 0, len(expected))
	for _, guard := range expected {
		if !guardByName(guard) {
			out = append(out, guard)
			continue
		}
		key := foldKey(guard)
		accounts := []string{}
		for _, k := range known {
			if k.Account != "" && foldKey(k.Name+" "+noAddressMark) == key && !slices.Contains(accounts, k.Account) {
				accounts = append(accounts, k.Account)
			}
		}
		if len(accounts) == 0 {
			for _, m := range members {
				if m.Mail == "" && m.AccountID != "" && foldKey(m.Name+" "+noAddressMark) == key &&
					!slices.Contains(accounts, m.AccountID) {
					accounts = append(accounts, m.AccountID)
				}
			}
		}
		if len(accounts) == 1 {
			out = append(out, strings.TrimFunc(guard, searchSpace)+" ["+accounts[0]+"]")
		} else {
			out = append(out, guard)
		}
	}
	return out
}
