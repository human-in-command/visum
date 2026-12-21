// The use of a pre-flight (ported from `verifier_consommation` and `controler_engagement` of
// `assistant/noyau/preflight.py`): a write leaves only on a confirmed pre-flight, still valid, never used, and bound to
// the very text, channel, recipients and action that leave. Pure: the stored row and the request arrive with the call,
// the answer is every refusal that applies, and an empty list is the only authorization.
//
// The zero value of a request refuses. Where Python lets a missing or unreadable value pass, this file refuses.

package core

import (
	"slices"
	"strings"
)

// The declared commitment of a pre-flight, as stored.
const (
	CommitmentYes = "oui"
	CommitmentNo  = "non"
)

// preflightRule names the pre-flight in a refusal.
const preflightRule = "pre-flight"

// PreflightRecipient is one declared recipient of a pre-flight. PersonID is nil for a recipient nobody identified.
type PreflightRecipient struct {
	PersonID *int64
	Name     string
}

// SealedPreflight is a stored pre-flight as its use is checked. ExpiresAt is UTC ISO. TextSeal is the seal of the
// confirmed text, "" before the confirmation. Members and MemberSeal are the composition confirmed for a group without
// an exact-members guard, empty otherwise.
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

// PreflightUse is the write that presents a pre-flight. RecipientIDs are the people who really receive it, empty when
// the source names none (the channel stands for them); OwnerIDs are left out on both sides. CommitmentMandate says an
// active mandate that allows commitments covers this context; Agreement is the owner's agreement on this very send.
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
}

// PreflightStateAt is the state of a pre-flight at nowISO (`etat_effectif`): an open or confirmed one whose end is
// reached, unreadable, or that no current instant can be compared with, is expired. The instants are compared, then the
// stored texts as Python does: either way of being over is enough.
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

// optionalIDParam is an id as a message parameter, `None` when it is absent, as Python prints it.
func optionalIDParam(key string, id *int64) Param {
	if id == nil {
		return Param{Key: key}
	}
	return IntParam(key, *id)
}

// sameOptionalID reports whether two ids are both absent, or present and equal.
func sameOptionalID(a, b *int64) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

// idsWithout is the ids not in the ignored ones, each once, sorted.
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

// preflightRefusal is a refusal of the pre-flight rule.
func preflightRefusal(code, reason string) Refusal {
	return Refusal{Code: code, Reason: reason, Rule: preflightRule}
}

// EvaluatePreflightUse answers every reason why a pre-flight may not be used for a write (`verifier_consommation`); an
// empty list authorizes it. A nil pre-flight is the only refusal told alone.
func EvaluatePreflightUse(preflight *SealedPreflight, use PreflightUse, tr *Translator) []Refusal {
	if preflight == nil {
		return []Refusal{preflightRefusal(CodePreflightMissing, tr.M("preflight.absent"))}
	}
	state := PreflightStateAt(preflight.State, preflight.ExpiresAt, use.Now)
	refusals := preflightStateRefusals(preflight, state, tr)
	refusals = append(refusals, preflightTargetRefusals(preflight, use, tr)...)
	refusals = append(refusals, preflightRecipientRefusals(preflight, use, tr)...)
	if differentSealedText(preflight, state, use.TextSeal) {
		refusals = append(refusals, preflightRefusal(CodePreflightTextDifferent, tr.T("preflight.texte_different")))
	}
	if differentSealedMembers(preflight, use.MemberSeal) {
		refusals = append(refusals, Refusal{Code: CodePreflightMembersDifferent, Reason: tr.T("preflight.membres_differents"),
			Rule: tr.T("regles.regle_membres_preflight")})
	}
	return append(refusals, CommitmentRefusals(CommitmentCheck{Commitment: preflight.Commitment, Mandate: use.CommitmentMandate,
		Agreement: use.Agreement, MailOperation: use.MailOperation}, tr)...)
}

// preflightStateRefusals checks that the pre-flight is confirmed, still valid, and never used. A state nobody knows is
// not a confirmation.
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

// boundTarget is one id the pre-flight is bound to. A strict one must be equal on both sides; the others only bind a
// write when the pre-flight names one, and then a write that names none is refused too.
type boundTarget struct {
	declared, actual *int64
	strict           bool
	code             string
	reason           func(declared, actual Param) string
}

// preflightTargetRefusals checks the action, the channel, the space, the account, the event and the message.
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
	// The two texts below are written in the code in Python too, in English only.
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

// preflightRecipientRefusals compares the people who really receive the write with the declared ones, the owner left
// out. When the source names nobody, the channel stands for them.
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

// differentSealedText reports whether the text that leaves is not the sealed one. A confirmed pre-flight without a
// readable seal confirms no text; one that was only opened is refused for its state, not for its text.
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

// differentSealedMembers reports whether the chat is not composed as confirmed. Once a composition is sealed, a write
// that does not say who is there is refused, and so is a seal that is not the one of the confirmed members.
func differentSealedMembers(preflight *SealedPreflight, seal string) bool {
	if preflight.MemberSeal == "" {
		return false
	}
	if len(preflight.Members) > 0 && SealMembers(preflight.Members) != preflight.MemberSeal {
		return true
	}
	return !sameSeal(preflight.MemberSeal, seal)
}

// CommitmentCheck is a text to send and what may allow it to commit the owner. Send is the send mode, "" when the
// caller does not say it. MailOperation is one of the mail operations, "" for a message.
type CommitmentCheck struct {
	Commitment    string
	Mandate       bool
	Agreement     OwnerAgreement
	Send          string
	MailOperation string
}

// CommitmentRefusals is the commitment barrier (`controler_engagement`): a text that commits the owner leaves under an
// active mandate that allows it, or with the owner's agreement on this very send, and never in the mode never. Anything
// but a declared CommitmentNo commits.
func CommitmentRefusals(check CommitmentCheck, tr *Translator) []Refusal {
	if check.Commitment == CommitmentNo {
		return []Refusal{}
	}
	refusal := Refusal{Code: CodeCommitmentWithoutMandate, RuleFirst: true, Rule: tr.T("preflight.engagement_regle")}
	if check.Send == SendNever {
		fix := tr.T("preflight.engagement_jamais_remede")
		refusal.Reason, refusal.Fix = tr.T("preflight.engagement_jamais"), &fix
		return []Refusal{refusal}
	}
	if check.Mandate || check.Agreement.Covers() {
		return []Refusal{}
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
