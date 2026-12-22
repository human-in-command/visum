// What a write takes from what Visum already holds, so that nobody types it again: the text of a decided proposal bound
// to a pre-flight, the text a confirmed pre-flight sealed, and the topic of the message answered. The SHA-256 seal
// stays the guarantee. Pure: values in, texts and refusals out.

package core

// CodeTopicMissing is the code of a pre-flight that answers a message without a qualified topic (exit 3).
const CodeTopicMissing = "topic_missing"

// The keys of the stored context of a pre-flight opened on a proposal.
const (
	boundProposalKey = "proposition_liee"
	boundTextKey     = "texte_lie"
)

// BoundProposal is the decided proposal a pre-flight was opened on, and the text it binds.
type BoundProposal struct {
	ID   int64
	Text string
}

// ProposalToBind is a proposal as `preflight open --proposal` reads it: its state, the owner's answer and final text
// ("" when there is none), and the text proposed.
type ProposalToBind struct {
	ID        int64
	State     string
	Answer    string
	FinalText string
	Text      string
}

// BindProposal is the text a pre-flight binds for a proposal: the final one, the corrected one when the owner corrected
// it. A proposal the owner has not decided, refused, dropped or already sent is refused.
func BindProposal(p ProposalToBind, tr *Translator) (BoundProposal, error) {
	id := IntParam("id", p.ID)
	detail := ""
	switch {
	case p.State == ProposalStateSent:
		detail = tr.T("regles.proposition_deja_envoyee")
	case p.Answer == AnswerRefused || p.Answer == AnswerNoFollowUp:
		detail = tr.T("msg.services_envoi.refused_by_owner")
	case p.State != ProposalStateDecided || p.Answer == "":
		detail = tr.T("msg.services_preflight.proposal_undecided", id)
	}
	if detail != "" {
		fix := tr.T("msg.services_preflight.proposal_show_fix", id)
		return BoundProposal{}, NewRefusals(Refusal{Code: CodeProposalNotValidated, Rule: tr.T("rule_label.proposal"),
			Reason: tr.T("regles.proposition_non_validee", StringParam("detail", detail)), Fix: &fix})
	}
	final := p.FinalText
	if final == "" {
		final = p.Text
	}
	text := SealedText(final)
	if text == "" {
		return BoundProposal{}, &AppError{Reason: tr.T("msg.services_envoi.empty_text")}
	}
	return BoundProposal{ID: p.ID, Text: text}, nil
}

// SetBoundProposal notes a bound proposal in the stored context of a pre-flight.
func SetBoundProposal(context *OrderedObject, bound BoundProposal) {
	context.Set(boundProposalKey, IntValue(bound.ID))
	context.Set(boundTextKey, StringValue(bound.Text))
}

// BoundProposalOf reads the proposal a stored context is bound to, false when it is bound to none.
func BoundProposalOf(context OrderedObject) (BoundProposal, bool) {
	id, hasID := context.Get(boundProposalKey)
	text, hasText := context.Get(boundTextKey)
	if !hasID || !hasText || id.Kind != ValueInt || text.Kind != ValueString {
		return BoundProposal{}, false
	}
	return BoundProposal{ID: id.Int, Text: text.Text}, true
}

// BoundTextRefusal refuses a text given at the confirmation that is not the one the pre-flight bound, nil when it is.
func BoundTextRefusal(bound, given string, tr *Translator) error {
	if sameSeal(SealText(bound), SealText(given)) {
		return nil
	}
	return NewRefusals(preflightRefusal(CodePreflightTextDifferent, tr.T("preflight.texte_different")))
}

// SendBytes is the text a send under a pre-flight carries. Without a text given, it is the sealed one. A text given
// that has the seal leaves as it was sealed, byte for byte. Any other is kept as given, for the guardrail to refuse.
func SendBytes(given, sealed, seal string) string {
	if given == "" {
		return sealed
	}
	if sameSeal(seal, SealText(given)) {
		return SealedText(given)
	}
	return given
}
