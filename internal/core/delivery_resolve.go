// The pure rules of `delivery resolve` (ported from `envoi_resoudre` of `assistant/services_envoi_reprise.py` and the
// proposal selection of `clore_rafale_envoi` in `assistant/services_envoi.py`): which reservations are still
// uncertain, what a send the agent confirmed as gone changes, and which proposals a completed send covers when it
// closes the messages of its burst. Rows in, values out; nothing is stored here.

package core

// Outcomes the agent gives of an uncertain send, as stored by the registry.
const (
	DeliverySent    = "envoye"     //nolint:misspell // stored outcome shared with Python
	DeliveryNotSent = "non_envoye" //nolint:misspell // stored outcome shared with Python
)

// ManualSentReference is the message reference an uncertain send gets when the agent confirms it without giving one.
const ManualSentReference = "constate-a-la-main" //nolint:misspell // stored value shared with Python

// IsUncertainDelivery says whether a send is still an uncertain reservation: really attempted (not simulated), with
// neither a provider reference nor an HTTP status. Anything else is settled or was never sent.
func IsUncertainDelivery(simulated, hasReference, hasStatus bool) bool {
	return !simulated && !hasReference && !hasStatus
}

// DeliveryNotUncertain is the conflict of a send that is not an uncertain reservation (or does not exist).
func DeliveryNotUncertain(id int64, tr *Translator) error {
	return &AppError{Code: "etat_conflit", Reason: tr.T("msg.services_envoi_reprise.not_uncertain", //nolint:misspell // internal error code
		IntParam("id", id))}
}

// ConfirmedSentReference is the reference stored for a send confirmed by hand: the one given, else the manual one.
func ConfirmedSentReference(given string) string {
	if given == "" {
		return ManualSentReference
	}
	return given
}

// ChangesMessageState says whether a send of this type settles the proposal and the message it answers: a reaction
// changes neither.
func ChangesMessageState(sendType string) bool {
	return sendType == "message" || sendType == "mail"
}

// SendProposalIDs are the proposals a completed send covers when it closes its burst: its own proposal first, then
// every other proposal of the same message that was not created after the send.
func SendProposalIDs(sendProposalID int64, targetID int64, proposals []ProposalRecord, sentAt string) ([]int64, error) {
	ids := []int64{}
	if sendProposalID != 0 {
		ids = append(ids, sendProposalID)
	}
	for _, p := range proposals {
		if p.MessageID != targetID || containsInt64(ids, p.ID) {
			continue
		}
		later, err := ProposalCreatedAfter(p, sentAt)
		if err != nil {
			return nil, err
		}
		if !later {
			ids = append(ids, p.ID)
		}
	}
	return ids, nil
}
