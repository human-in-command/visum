// The checks of a send that come on top of EvaluateSend (ported from `type_cible`, the local checks,
// `surcharge_marque`, `membres_du_chat` and the proposal checks of `cmd_envoyer` in `assistant/services_envoi.py`, from
// the reply mode of `assistant/services_regles.py` and from `gardes_par_compte` of `assistant/noyau/membres.py`). Pure:
// what the caller read arrives in the call, the refusals and the decisions leave it. Each refusal keeps the shape
// Python gives it, the order of its rule and its reason included.

//nolint:misspell // the Python names cited are French, byte for byte
package core

import (
	"regexp"
	"slices"
	"strings"
)

// The refusal codes of a send that the other guardrails of this package do not emit.
const (
	CodeForcedMark         = "forced_mark"
	CodeMailMark           = "mail_mark"
	CodeManualMark         = "manual_mark"
	CodeMessageAlreadySent = "message_already_sent"
)

// SendTargetKind is the kind of target a channel sends to (`type_cible`): a one-to-one chat with an exact-members guard
// is checked as a group. It is "" for a channel nothing is sent to (a calendar, a team channel).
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

// SendDeclaredTopic is the topic the pre-flight of a send declared. Present says a pre-flight was given; ID is nil when it
// declares no topic.
type SendDeclaredTopic struct {
	Present bool
	ID      *int64
}

// sendAutoObstacle is `obstacle_auto` with the topic the pre-flight declared: a declared topic that is not the one of
// the matrix line, "no topic" included, keeps the send waiting for the owner.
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

// SendMessageMode is the mode of a send that answers a message (`_mode` with the declared topic): ProposeMessageMode,
// where an automatic mode also waits for the owner when the pre-flight declared another topic than the matrix line.
func SendMessageMode(mode SendMode, channelType string, msg MessageForAuto, answeredAfter bool, ignored *IgnoredTopic,
	declared SendDeclaredTopic, tr *Translator) SendMode {
	if obstacle := sendAutoObstacle(mode, channelType, msg, answeredAfter, declared); obstacle != "" {
		mode = OnOwnerAgreement(mode, obstacle, &msg.ID)
	}
	return ProposeMessageMode(mode, channelType, msg, answeredAfter, ignored, tr)
}

// LocalSendCheck is what the checks proper to a send read (`controles_locaux`). HTML is the chat body that leaves, nil
// for a mail or a plain-text connector; MarkedText is the text with its mark, for a plain-text connector. Routed says
// the connector of the channel answers for its system. Closed is why the connector closes sending, "" when it is open.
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

// LocalSendRefusals are the refusals proper to a send (`controles_locaux`), in Python's order: the size, the connector,
// the kind of channel, the mark written by hand, then the connector that closes sending.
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
		refusals = append(refusals, Refusal{Code: CodeUnsupportedChannel, Rule: "connecteurs", //nolint:misspell // rule name shared with Python
			Reason: tr.T("msg.services_envoi.no_send_connector", StringParam("systeme", c.System))})
	}
	if SendTargetKind(c.ChannelType, false) == "" {
		refusals = append(refusals, Refusal{Code: CodeUnsupportedChannel, Rule: "connecteurs", //nolint:misspell // rule name shared with Python
			Reason: tr.T("msg.services_envoi.channel_type_unsupported", StringParam("type", c.ChannelType))})
	}
	if c.Mark != MarkMarquee && strings.HasPrefix(strings.TrimLeftFunc(c.Text, searchSpace), DefaultMarkText) {
		refusals = append(refusals, Refusal{Code: CodeManualMark, Rule: tr.T("regle.marque_manuelle"),
			Reason: tr.T("refus.preflight.marque_manuelle", StringParam("marque", DefaultMarkText))})
	}
	if c.Closed != "" {
		refusals = append(refusals, Refusal{Code: CodeUnsupportedChannel, RuleFirst: true, Rule: "connecteur", Reason: c.Closed}) //nolint:misspell // rule name shared with Python
	}
	return refusals
}

// sendClosedKeys are the sentences a connector gives when the owner left its sending closed (`refus_envoi`), by name.
var sendClosedKeys = map[string]string{
	"whatsapp":    "msg.whatsapp.send_disabled",
	"gmessages":   "msg.gmessages.send_disabled",
	"sms_gateway": "msg.sms_gateway.send_disabled",
	"gmail":       "msg.gmail_connecteur.draft_mode",
	"imap":        "msg.imap_connecteur.draft_mode",
}

// SendClosedReason is why a connector the owner left in draft mode refuses a send, "" when its sending is open or when
// it says nothing of it.
func SendClosedReason(connector string, draftOnly bool, tr *Translator) string {
	key, known := sendClosedKeys[connector]
	if !draftOnly || !known {
		return ""
	}
	return tr.M(key)
}

// MarkOverride is a mark asked with `--mark`, against the one of the matrix.
type MarkOverride struct {
	Chosen      string // "" when none was asked
	Default     string
	ChannelType string
	GuardTypes  []string
}

// MarkOverrideOutcome is what a mark asked becomes. Mark is the mark asked, "" when there is no override; it stands
// even when refused, as Python keeps it. NeedsApproval says the switch to ninja waits for the owner's approval.
type MarkOverrideOutcome struct {
	Mark          string
	Refusals      []Refusal
	NeedsApproval bool
}

// DecideMarkOverride is `surcharge_marque` up to the approval: a mail has no mark, marked is free, ninja is imposed
// by the code in the owner's notes chat and in a guarded channel, and needs the owner's approval elsewhere.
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
		out.Refusals = append(out.Refusals, Refusal{Code: CodeForcedMark, RuleFirst: true, Rule: "canal_garde", //nolint:misspell // rule name shared with Python
			Reason: prefix + tr.T("msg.services_envoi.guarded_mark_imposed_by_code")})
	default:
		out.NeedsApproval = true
	}
	return out
}

// OverrideApprovalRefusals are the refusals of the approval gate behind a switch to ninja, their reasons prefixed.
func OverrideApprovalRefusals(refusals []Refusal, tr *Translator) []Refusal {
	prefix := tr.T("msg.services_envoi.override_to_ninja_prefix")
	out := make([]Refusal, len(refusals))
	for i, r := range refusals {
		r.Reason = prefix + r.Reason
		out[i] = r
	}
	return out
}

// SendProposalCheck is the proposal and the message a send is about, as the last checks of `cmd_envoyer` read them.
type SendProposalCheck struct {
	Proposal            ProposalDecision
	AlreadyNotValidated bool // a refusal proposal_not_validated already stands
	MessageSent         bool // the message is marked sent
}

// SendProposalRefusals refuse, whatever the mode, a proposal already sent or refused by the owner, and a reply without
// a proposal to a message already answered.
func SendProposalRefusals(c SendProposalCheck, tr *Translator) []Refusal {
	refusals := []Refusal{}
	p := c.Proposal
	refusedByOwner := p.Answer != nil && (*p.Answer == "refuse" || *p.Answer == "sans_suite") //nolint:misspell // stored answers shared with Python
	if p.Present && !c.AlreadyNotValidated && (p.State == ProposalStateSent || refusedByOwner) {
		detail := tr.T("msg.services_envoi.refused_by_owner")
		if p.State == ProposalStateSent {
			detail = tr.T("regles.proposition_deja_envoyee")
		}
		refusals = append(refusals, Refusal{Code: CodeProposalNotValidated, RuleFirst: true, Rule: "proposition",
			Reason: tr.T("regles.proposition_non_validee", StringParam("detail", detail))})
	}
	if !p.Present && c.MessageSent {
		refusals = append(refusals, Refusal{Code: CodeMessageAlreadySent, RuleFirst: true, Rule: tr.T("regle.envoi_unique"),
			Reason: tr.T("msg.services_envoi.message_already_sent_reply")})
	}
	return refusals
}

// SendMembersRead says whether a send reads the members of its conversation again (`membres_du_chat`): a group, and a
// one-to-one chat (the owner's notes chat included).
func SendMembersRead(channelType, target string) bool {
	return target == TargetGroup || (target == TargetChat && (channelType == ChannelTypeChat1a1 || channelType == ChannelNotes))
}

// notesSelfRef is the reference of the owner's own notes chat, which holds the owner alone by construction.
var notesSelfRef = regexp.MustCompile(`^\d+:notes$`)

// OwnNotesChat says whether a channel is the owner's own notes chat, whose exact reference stands for its members.
func OwnNotesChat(channelType, ref string) bool {
	return channelType == ChannelNotes && notesSelfRef.MatchString(ref)
}

// ExpectedSendMembers is who is meant to be in the conversation (`membres_du_chat`): the guard, or for a group without
// one the members confirmed at the pre-flight. Nil says nobody confirmed them.
func ExpectedSendMembers(channelType string, guard, confirmed []string) []string {
	if channelType == ChannelTypeGroupChat && len(guard) == 0 {
		if len(confirmed) == 0 {
			return nil
		}
		return slices.Clone(confirmed)
	}
	return append([]string{}, guard...)
}

// WithOwnerMail adds the owner's address to the members expected, when they are known and it is not among them.
func WithOwnerMail(expected []string, ownerMail string) []string {
	if expected == nil || ownerMail == "" || slices.Contains(expected, ownerMail) {
		return expected
	}
	return append(expected, ownerMail)
}

// KnownMemberAccount is a member without an address noted in a conversation, with their account id.
type KnownMemberAccount struct {
	Name    string
	Account string
}

// guardByName says whether an expected member is written by their name alone (`par_nom`).
func guardByName(expected string) bool {
	return strings.HasSuffix(foldKey(expected), foldKey(noAddressMark))
}

// AnyGuardByName says whether one expected member is written by their name alone.
func AnyGuardByName(expected []string) bool { return slices.ContainsFunc(expected, guardByName) }

// GuardsByAccount replaces each expected member written by their name alone by the account it designates
// (`gardes_par_compte`): the only one noted under that name in this conversation, or else the only member read again
// under it. Several accounts for one name leave the guard as it is, so the send is refused.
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

// HasSealedFiles says whether the stored files of a pre-flight name any, or cannot be read.
func HasSealedFiles(stored string) bool {
	if strings.TrimSpace(stored) == "" {
		return false
	}
	value, err := decodeValue([]byte(stored))
	if err != nil {
		return true
	}
	if value.Kind == ValueNull {
		return false
	}
	return value.Kind != ValueList || len(value.List) > 0
}
