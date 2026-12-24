// The SHA-256 seal stays the guarantee of the text.

package core

const CodeTopicMissing = "topic_missing"

const (
	boundProposalKey = "proposition_liee"
	boundTextKey     = "texte_lie"
)

type BoundProposal struct {
	ID   int64
	Text string
}

// FinalText is "" when there is none.
type ProposalToBind struct {
	ID        int64
	State     string
	Answer    string
	FinalText string
	Text      string
}

// A proposal the owner has not decided, refused, dropped or already sent is refused.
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

func SetBoundProposal(context *OrderedObject, bound BoundProposal) {
	context.Set(boundProposalKey, IntValue(bound.ID))
	context.Set(boundTextKey, StringValue(bound.Text))
}

// False when the context is bound to no proposal.
func BoundProposalOf(context OrderedObject) (BoundProposal, bool) {
	id, hasID := context.Get(boundProposalKey)
	text, hasText := context.Get(boundTextKey)
	if !hasID || !hasText || id.Kind != ValueInt || text.Kind != ValueString {
		return BoundProposal{}, false
	}
	return BoundProposal{ID: id.Int, Text: text.Text}, true
}

// nil when the given text is the bound one.
func BoundTextRefusal(bound, given string, tr *Translator) error {
	if sameSeal(SealText(bound), SealText(given)) {
		return nil
	}
	return NewRefusals(preflightRefusal(CodePreflightTextDifferent, tr.T("preflight.texte_different")))
}

// An empty text given means the sealed one. A text with the seal leaves byte for byte as sealed;
// any other is kept as given, for the guardrail to refuse.
func SendBytes(given, sealed, seal string) string {
	if given == "" {
		return sealed
	}
	if sameSeal(seal, SealText(given)) {
		return SealedText(given)
	}
	return given
}
