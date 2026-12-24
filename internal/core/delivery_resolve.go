// Rows in, values out: nothing is stored here.

package core

const (
	DeliverySent    = "envoye"     //nolint:misspell // stored outcome shared with Python
	DeliveryNotSent = "non_envoye" //nolint:misspell // stored outcome shared with Python
)

const ManualSentReference = "constate-a-la-main" //nolint:misspell // stored value shared with Python

func IsUncertainDelivery(simulated, hasReference, hasStatus bool) bool {
	return !simulated && !hasReference && !hasStatus
}

func DeliveryNotUncertain(id int64, tr *Translator) error {
	return &AppError{Code: "etat_conflit", Reason: tr.T("msg.services_envoi_reprise.not_uncertain", //nolint:misspell // internal error code
		IntParam("id", id))}
}

func ConfirmedSentReference(given string) string {
	if given == "" {
		return ManualSentReference
	}
	return given
}

func ChangesMessageState(sendType string) bool {
	return sendType == "message" || sendType == "mail"
}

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
