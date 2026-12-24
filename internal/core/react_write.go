// Pure: the receipt and the connector's failure arrive with the call. A failure that proves nothing left
// releases the reservation; any doubt keeps it.

//nolint:misspell // the Python names cited and the journal kinds are French, byte for byte
package core

import "unicode/utf8"

// Microsoft 365 keeps the historical teams-reaction kind; any other connector writes <connector>-reaction.
const (
	reactJournalKind          = "teams-reaction"
	reactJournalUncertainKind = "teams-reaction-incertain"
)

func ReactJournalKind(connector string) string {
	if connector == m365Connector || connector == "" {
		return reactJournalKind
	}
	return connector + "-reaction"
}

func ReactJournalUncertainKind(connector string) string {
	if connector == m365Connector || connector == "" {
		return reactJournalUncertainKind
	}
	return connector + "-reaction-incertain"
}

// A 5xx may have left (uncertain); anything else is a refusal (certain). nil below 300.
func ReactHTTPFailure(connector string, status int, tr *Translator) error {
	if status < 300 {
		return nil
	}
	failure := &ConnectorError{Code: CodeExternal, Status: status, Reason: tr.T("msg.services_reaction.http_error",
		StringParam("connecteur", connector), IntParam("http", int64(status)))}
	if status >= 500 {
		failure.Code = CodeWriteUncertain
	}
	return failure
}

// The reservation is kept and blocks any other reaction on the message until somebody checks at the source.
func UncertainReactionFailure(sendID int64, cause error, tr *Translator) error {
	detail := cause.Error()
	if utf8.RuneCountInString(detail) > sendUncertainDetailRunes {
		detail = string([]rune(detail)[:sendUncertainDetailRunes])
	}
	return &ConnectorError{Code: CodeWriteUncertain, Reason: tr.T("msg.services_reaction.uncertain_reaction",
		IntParam("id", sendID), StringParam("type", pythonFailureKind(cause)), StringParam("detail", detail))}
}

// Status is 0 when the connector gave none: the answer then carries null.
type ReactDone struct {
	SendID   int64
	Status   int
	Approval string
	Journal  string
	Deferred *OwedQualifications
}

// Fields in Python's key order.
func ReactDoneFields(done ReactDone) []Field {
	status := NullValue()
	if done.Status != 0 {
		status = IntValue(int64(done.Status))
	}
	fields := []Field{{Key: "envoye", Value: BoolValue(true)}, {Key: "envoi_id", Value: IntValue(done.SendID)},
		{Key: "http", Value: status}, {Key: "parole", Value: StringValue(done.Approval)},
		{Key: "journal", Value: StringValue(done.Journal)},
		{Key: "message_statut", Value: StringValue("inchange")}} //nolint:misspell // stored value shared with Python
	if done.Deferred != nil {
		fields = append(fields, Field{Key: "qualification_differee", Value: QualificationReminderValue(done.Deferred)})
	}
	return fields
}
