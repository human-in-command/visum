// A write leaves only on a confirmed, valid, unused pre-flight bound to the very text, channel, recipients and action.
// An empty list of refusals is the only authorization. The zero value of a request refuses: where Python lets a
// missing or unreadable value pass, this file refuses.

package core

import (
	"slices"
	"strings"
)

const (
	CommitmentYes = "oui"
	CommitmentNo  = "non"
)

const preflightRule = "pre-flight"

// PersonID is nil for a recipient nobody identified.
type PreflightRecipient struct {
	PersonID *int64
	Name     string
}

// ExpiresAt is UTC ISO. TextSeal is "" before the confirmation.
// Members and MemberSeal are set only for a group without an exact-members guard.
type SealedPreflight struct {
	ID         int64
	State      string
	ExpiresAt  string
	Action     string
	ChannelID  int64
	SpaceID    *int64
	AccountID  *int64
	EventID    *int64
	MessageID  *int64
	SendID     *int64
	Recipients []PreflightRecipient
	Commitment string
	TextSeal   string
	Members    []string
	MemberSeal string
}

// RecipientIDs is empty when the source names none: the channel stands for them.
// OwnerIDs are left out on both sides.
type PreflightUse struct {
	Action            string
	ChannelID         int64
	SpaceID           *int64
	AccountID         *int64
	EventID           *int64
	MessageID         *int64
	TextSeal          string
	RecipientIDs      []int64
	OwnerIDs          []int64
	MemberSeal        string
	CommitmentMandate bool
	Agreement         OwnerAgreement
	MailOperation     string
	Now               string // UTC ISO
	Reserved          []PreflightTopic
}

// An unreadable end, or none comparable, counts as expired: either way of being over is enough.
func PreflightStateAt(state, expiresAt, nowISO string) string {
	if state != PreflightStateOpen && state != PreflightStateConfirmed {
		return state
	}
	end, endErr := ParseUTC(expiresAt)
	now, nowErr := ParseUTC(nowISO)
	if endErr != nil || nowErr != nil || !now.Before(end) {
		return PreflightStateExpired
	}
	return EffectivePreflightState(state, expiresAt, ToUTCISO(now))
}

// Absent ids print as None, as Python prints them.
func optionalIDParam(key string, id *int64) Param {
	if id == nil {
		return Param{Key: key}
	}
	return IntParam(key, *id)
}

func sameOptionalID(a, b *int64) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

func idsWithout(ids, ignored []int64) []int64 {
	out := []int64{}
	for _, id := range ids {
		if !slices.Contains(ignored, id) {
			out = append(out, id)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func preflightRefusal(code, reason string) Refusal {
	return Refusal{Code: code, Reason: reason, Rule: preflightRule}
}

// An empty list authorizes the write. A nil pre-flight is the only refusal told alone.
func EvaluatePreflightUse(preflight *SealedPreflight, use PreflightUse, tr *Translator) []Refusal {
	if preflight == nil {
		return []Refusal{preflightRefusal(CodePreflightMissing, tr.M("preflight.absent"))}
	}
	state := PreflightStateAt(preflight.State, preflight.ExpiresAt, use.Now)
	refusals := preflightStateRefusals(preflight, state, tr)
	refusals = append(refusals, preflightTargetRefusals(preflight, use, tr)...)
	refusals = append(refusals, preflightRecipientRefusals(preflight, use, tr)...)
	refusals = append(refusals, reserveRefusals(use.Reserved, tr)...)
	if differentSealedText(preflight, state, use.TextSeal) {
		refusals = append(refusals, preflightRefusal(CodePreflightTextDifferent, tr.T("preflight.texte_different")))
	}
	if differentSealedMembers(preflight, use.MemberSeal) {
		refusals = append(refusals, Refusal{Code: CodePreflightMembersDifferent, Reason: tr.T("preflight.membres_differents"),
			Rule: tr.T("regles.regle_membres_preflight")})
	}
	return append(refusals, CommitmentRefusals(CommitmentCheck{Action: use.Action, Commitment: preflight.Commitment, Mandate: use.CommitmentMandate,
		Agreement: use.Agreement, MailOperation: use.MailOperation}, tr)...)
}

// A state nobody knows is not a confirmation.
func preflightStateRefusals(preflight *SealedPreflight, state string, tr *Translator) []Refusal {
	refusals := []Refusal{}
	if state == PreflightStateExpired {
		refusals = append(refusals, preflightRefusal(CodePreflightExpired,
			tr.T("preflight.expire", StringParam("expire_le", preflight.ExpiresAt))))
	}
	if state == PreflightStateConsumed || preflight.SendID != nil {
		refusals = append(refusals, preflightRefusal(CodePreflightAlreadyUsed,
			tr.T("preflight.deja_utilise", optionalIDParam("envoi_id", preflight.SendID))))
	}
	switch state {
	case PreflightStateConfirmed, PreflightStateConsumed, PreflightStateExpired:
	default:
		label := "preflight.etat_non_confirme"
		if state == PreflightStateCancelled {
			label = "preflight.etat_annule"
		}
		refusals = append(refusals, preflightRefusal(CodePreflightNotConfirmed,
			tr.T("preflight.non_confirme", StringParam("etat", tr.T(label)))))
	}
	return refusals
}

// A strict target must be equal on both sides; a loose one binds only when the pre-flight names it, and a write naming none is refused.
type boundTarget struct {
	declared, actual *int64
	strict           bool
	code             string
	reason           func(declared, actual Param) string
}

func preflightTargetRefusals(preflight *SealedPreflight, use PreflightUse, tr *Translator) []Refusal {
	refusals := []Refusal{}
	if preflight.Action != use.Action || !slices.Contains(PreflightActions, use.Action) {
		refusals = append(refusals, preflightRefusal(CodePreflightActionDifferent, tr.T("preflight.action_differente", //nolint:misspell // name shared with Python
			StringParam("attendu", preflight.Action), StringParam("recu", use.Action))))
	}
	if preflight.ChannelID != use.ChannelID || use.ChannelID == 0 {
		refusals = append(refusals, preflightRefusal(CodePreflightChannelDifferent, tr.T("preflight.canal_different",
			IntParam("attendu", preflight.ChannelID), IntParam("recu", use.ChannelID))))
	}
	translated := func(key string) func(declared, actual Param) string {
		return func(declared, actual Param) string { return tr.T(key, declared, actual) }
	}
	// These two texts are in English only, as in Python: a translation would break the parity.
	english := func(what string) func(declared, actual Param) string {
		return func(declared, actual Param) string {
			return "pre-flight opened for " + what + " #" + pythonStr(declared.Value) + ", not #" + pythonStr(actual.Value)
		}
	}
	for _, target := range []boundTarget{
		{preflight.SpaceID, use.SpaceID, false, CodePreflightSpaceDifferent, english("space")},
		{preflight.AccountID, use.AccountID, false, CodePreflightAccountDifferent, english("account")},
		{preflight.EventID, use.EventID, true, CodePreflightEventDifferent, translated("preflight.evenement_different")},
		{preflight.MessageID, use.MessageID, false, CodePreflightMessageDifferent, translated("preflight.message_different")},
	} {
		if sameOptionalID(target.declared, target.actual) || (!target.strict && (target.declared == nil || target.actual == nil)) {
			continue
		}
		refusals = append(refusals, preflightRefusal(target.code,
			target.reason(optionalIDParam("attendu", target.declared), optionalIDParam("recu", target.actual))))
	}
	return refusals
}

// When the source names nobody, the channel stands for them.
func preflightRecipientRefusals(preflight *SealedPreflight, use PreflightUse, tr *Translator) []Refusal {
	ids := []int64{}
	for _, recipient := range preflight.Recipients {
		if recipient.PersonID != nil {
			ids = append(ids, *recipient.PersonID)
		}
	}
	declared, actual := idsWithout(ids, use.OwnerIDs), idsWithout(use.RecipientIDs, use.OwnerIDs)
	if len(actual) == 0 || slices.Equal(actual, declared) {
		return nil
	}
	label := Param{Key: "declares", Value: declared}
	if len(declared) == 0 {
		label.Value = tr.T("preflight.aucun")
	}
	return []Refusal{preflightRefusal(CodePreflightRecipientsDifferent,
		tr.T("preflight.destinataires_differents", label, Param{Key: "reels", Value: actual}))}
}

// A confirmed pre-flight without a readable seal confirms no text; an opened one is refused for its state, not its text.
func differentSealedText(preflight *SealedPreflight, state, seal string) bool {
	switch state {
	case PreflightStateConfirmed:
		return !sameSeal(preflight.TextSeal, seal)
	case PreflightStateConsumed, PreflightStateExpired:
		return preflight.TextSeal != "" && !sameSeal(preflight.TextSeal, seal)
	default:
		return false
	}
}

// Once a composition is sealed, a write that does not say who is there is refused, and so is a wrong seal.
func differentSealedMembers(preflight *SealedPreflight, seal string) bool {
	if preflight.MemberSeal == "" {
		return false
	}
	if len(preflight.Members) > 0 && SealMembers(preflight.Members) != preflight.MemberSeal {
		return true
	}
	return !sameSeal(preflight.MemberSeal, seal)
}

// Send is "" when the caller does not say it; MailOperation is "" for a message.
type CommitmentCheck struct {
	Action        string
	Commitment    string
	Mandate       bool
	Agreement     OwnerAgreement
	Send          string
	MailOperation string
	NeverDefault  bool
	NeverRuleID   *int64
}

// A commitment leaves only under an active mandate or the owner's agreement on this very send, never in the mode never.
// Anything but a declared CommitmentNo commits.
func CommitmentRefusals(check CommitmentCheck, tr *Translator) []Refusal {
	if check.Commitment == CommitmentNo {
		return []Refusal{}
	}
	refusal := Refusal{Code: CodeCommitmentWithoutMandate, RuleFirst: true, Rule: tr.T("preflight.engagement_regle")}
	if check.Send == SendNever {
		reason, remedy := tr.T("preflight.engagement_jamais_regle"), "preflight.engagement_jamais_regle_remede"
		switch {
		case check.NeverDefault:
			reason, remedy = tr.T("preflight.engagement_jamais_defaut"), "preflight.engagement_jamais_remede"
		case check.NeverRuleID != nil:
			reason = tr.T("preflight.engagement_jamais_regle_numero", IntParam("id", *check.NeverRuleID))
		}
		fix := tr.M(remedy)
		refusal.Reason, refusal.Fix = reason, &fix
		return []Refusal{refusal}
	}
	if check.Mandate || check.Agreement.Covers() {
		return []Refusal{}
	}
	if check.Action == PreflightActionAgenda || check.Action == PreflightActionReaction {
		fix := tr.M("preflight.engagement_mandat_seul_remede")
		refusal.Reason, refusal.Fix = tr.T("preflight.engagement_mandat_seul"), &fix
		return []Refusal{refusal}
	}
	refusal.Reason = tr.T("preflight.engagement_sans_mandat")
	if len(check.Agreement.Gaps) > 0 {
		gaps := make([]string, len(check.Agreement.Gaps))
		for i, gap := range check.Agreement.Gaps {
			if gap == AgreementGapApproval && mailWithoutProposal(check.MailOperation) {
				gap = agreementGapWord
			}
			gaps[i] = tr.T("preflight.engagement_ecart_" + gap)
		}
		refusal.Reason += " " + tr.T("preflight.engagement_ecarts", StringParam("ecarts", strings.Join(gaps, tr.ListSeparator())))
	}
	return []Refusal{refusal}
}
