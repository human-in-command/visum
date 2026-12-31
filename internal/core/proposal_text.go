package core

func ShownProposalText(draft *string, answer string, decided *string) *string {
	if answer != AnswerRefused && answer != AnswerNoFollowUp && decided != nil && *decided != "" {
		return decided
	}
	return draft
}
