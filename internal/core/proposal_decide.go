// The pure rules of `proposal decide` (ported from `cmd_proposition_decider`, `texte_de_la_decision` and the settling
// constants of `assistant/services_envoi.py`): which proposals the owner may still answer, the text an answer
// authorizes, and what a negative answer does to the messages that waited on the proposal. The approval tied to the
// question is `ApprovalDecisionRefusals`. Rows in, values out; nothing is stored here.

package core

import (
	"errors"
	"time"
)

// Reasons a negative decision gives the messages that waited on the proposal, stable codes with the proposal id.
const (
	ReasonProposalNoFollowUp = "proposal_no_follow_up"
	ReasonProposalRefused    = "proposal_refused"
	MessageStatusClosed      = "clos"       //nolint:misspell // stored status shared with Python
	MessageStatusToReply     = "a_repondre" //nolint:misspell // stored status shared with Python
)

// proposalActionPropose is the stored action of a proposal asked to the owner.
const proposalActionPropose = "propose"

// ProposalDecidable says whether the owner may still answer a proposal: asked to them, and still open.
func ProposalDecidable(state, action string) bool {
	return state == ProposalStateOpen && action == proposalActionPropose
}

// ProposalNotDecidable is the conflict of a proposal the owner cannot answer: already decided, sent, dropped, or
// never asked to them.
func ProposalNotDecidable(id int64, state, action string, tr *Translator) error {
	return &AppError{Code: "etat_conflit", Reason: tr.T("msg.services_envoi.decide_bad_state", //nolint:misspell // internal error code
		IntParam("id", id), StringParam("etat", tr.Value(state)), StringParam("action", tr.Value(action)))} //nolint:misspell // locale parameter names
}

// DecisionText is the text an answer authorizes (`texte_de_la_decision`). A correction needs the final text;
// "validated as is" authorizes the proposed text and refuses another one, which would be a correction; the other
// answers keep the final text, when there is one.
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

// Settlement is what a negative decision does to the messages that waited on the proposal.
type Settlement struct {
	Status string // the status they get
	Code   string // the coded reason, followed by the proposal id
	Words  string // the words of `proposal drop --reason`, after the coded reason; "" for a decision
}

// DecisionSettlement answers how an answer settles the waiting messages: "no follow-up" closes them, "refused" puts
// them back to handle. The other answers settle nothing here.
func DecisionSettlement(answer string) (Settlement, bool) {
	switch answer {
	case AnswerNoFollowUp: //nolint:misspell // stored answer shared with Python
		return Settlement{Status: MessageStatusClosed, Code: ReasonProposalNoFollowUp}, true
	case AnswerRefused: //nolint:misspell // stored answer shared with Python
		return Settlement{Status: MessageStatusToReply, Code: ReasonProposalRefused}, true
	}
	return Settlement{}, false
}

// SettlementReason is the reason a settled message carries: the code and the proposal id.
func SettlementReason(code string, proposalID int64) string {
	return code + " #" + itoa64(proposalID)
}

// DecisionTeachesRules says whether an answer asks which rule should have said more (`REFUS_REPONSES`).
func DecisionTeachesRules(answer string) bool {
	return answer == AnswerCorrected || answer == AnswerRefused //nolint:misspell // stored answers shared with Python
}

// LaterInstant is the later of two stored instants (`max(..., key=temps.analyser)`): an empty one is left out, and on a
// tie the first stands. It is the moment a proposal was asked: its creation, or the last time a decision-log entry
// was taken up as a proposal.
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

// RequiredSetting is a setting the code cannot do without (`config.exiger`): the value stripped, or a configuration
// error naming the setting and the file that should hold it.
func RequiredSetting(raw, section, key, path string, tr *Translator) (string, error) {
	value := pythonStrip(raw)
	if value == "" {
		return "", &AppError{Code: codeConfigInvalid, Reason: tr.T("erreur.config.reglage_absent",
			StringParam("section", section), StringParam("cle", key), StringParam("chemin", path))} //nolint:misspell // locale parameter names
	}
	return value, nil
}
