// Rows in, values out: nothing is stored here.

package core

import (
	"errors"
	"time"
)

const (
	ReasonProposalNoFollowUp = "proposal_no_follow_up"
	ReasonProposalRefused    = "proposal_refused"
	MessageStatusClosed      = "clos"       //nolint:misspell // stored status shared with Python
	MessageStatusToReply     = "a_repondre" //nolint:misspell // stored status shared with Python
)

const proposalActionPropose = "propose"

func ProposalDecidable(state, action string) bool {
	return state == ProposalStateOpen && action == proposalActionPropose
}

func ProposalNotDecidable(id int64, state, action string, tr *Translator) error {
	return &AppError{Code: "etat_conflit", Reason: tr.T("msg.services_envoi.decide_bad_state", //nolint:misspell // internal error code
		IntParam("id", id), StringParam("etat", tr.Value(state)), StringParam("action", tr.Value(action)))} //nolint:misspell // locale parameter names
}

func ProposalNotDroppable(id int64, state, action string, tr *Translator) error {
	return &AppError{Code: "etat_conflit", Reason: tr.T("msg.services_envoi.drop_bad_state", //nolint:misspell // internal error code
		IntParam("id", id), StringParam("etat", tr.Value(state)), StringParam("action", tr.Value(action)))} //nolint:misspell // locale parameter names
}

func ProposalAlreadyDecided(id int64, state, action string, keyMayDrop bool, tr *Translator) error {
	failure := &AppError{Code: "etat_conflit", Reason: tr.T("msg.services_envoi.decide_bad_state", //nolint:misspell // internal error code
		IntParam("id", id), StringParam("etat", tr.Value(state)), StringParam("action", tr.Value(action)))} //nolint:misspell // locale parameter names
	failure.Fix = tr.T("msg.services_brouillon.drop_by_owner_or_creator")
	if keyMayDrop {
		failure.Fix = tr.T("msg.services_envoi.decide_taken_back_fix", IntParam("id", id))
	}
	return failure
}

func ProposalNotSendable(id int64, state, answer string, tr *Translator) error {
	if answer == AnswerRefused || answer == AnswerNoFollowUp {
		state = answer
	}
	return &AppError{Code: "etat_conflit", Reason: tr.T("msg.services_envoi.proposal_not_sendable", //nolint:misspell // internal error code
		IntParam("id", id), StringParam("etat", tr.Value(state)))} //nolint:misspell // locale parameter names
}

// A correction needs the final text. "Validated as is" refuses any other text than the proposed one, which would be a correction.
func DecisionText(answer string, proposed *string, finalText string, tr *Translator) (*string, error) {
	final := pythonStrip(finalText)
	if answer == AnswerCorrected && final == "" { //nolint:misspell // stored answer shared with Python
		return nil, &AppError{Code: "usage", Reason: tr.T("msg.services_envoi.corrected_needs_final_text")}
	}
	if answer != AnswerValidatedAsIs { //nolint:misspell // stored answer shared with Python
		if final == "" {
			return nil, nil
		}
		return &final, nil
	}
	sealedProposed := ""
	if proposed != nil {
		sealedProposed = SealedText(*proposed)
	}
	if final != "" && SealedText(final) != sealedProposed {
		return nil, &AppError{Code: "usage", Reason: tr.T("msg.services_envoi.as_is_with_other_text")}
	}
	return proposed, nil
}

type Settlement struct {
	Status string
	Code   string
}

func DecisionSettlement(answer string) (Settlement, bool) {
	switch answer {
	case AnswerNoFollowUp: //nolint:misspell // stored answer shared with Python
		return Settlement{Status: MessageStatusClosed, Code: ReasonProposalNoFollowUp}, true
	case AnswerRefused: //nolint:misspell // stored answer shared with Python
		return Settlement{Status: MessageStatusToReply, Code: ReasonProposalRefused}, true
	}
	return Settlement{}, false
}

func SettlementReason(code string, proposalID int64) string {
	return code + " #" + itoa64(proposalID)
}

func DecisionTeachesRules(answer string) bool {
	return answer == AnswerCorrected || answer == AnswerRefused //nolint:misspell // stored answers shared with Python
}

// An empty instant is left out; on a tie the first stands.
func LaterInstant(first, second string) (string, error) {
	best := ""
	var bestTime time.Time
	for _, instant := range []string{first, second} {
		if instant == "" {
			continue
		}
		parsed, err := ParseUTC(instant)
		if err != nil {
			return "", err
		}
		if best == "" || parsed.After(bestTime) {
			best, bestTime = instant, parsed
		}
	}
	if best == "" {
		return "", errors.New("no instant to compare")
	}
	return best, nil
}

func RequiredSetting(raw, section, key, path string, tr *Translator) (string, error) {
	value := pythonStrip(raw)
	if value == "" {
		return "", &AppError{Code: codeConfigInvalid, Reason: tr.T("erreur.config.reglage_absent",
			StringParam("section", section), StringParam("cle", key), StringParam("chemin", path))} //nolint:misspell // locale parameter names
	}
	return value, nil
}
