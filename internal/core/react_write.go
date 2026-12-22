// The write of a reaction, around the external call (ported from the write step of `cmd_reagir` in
// `assistant/services_reaction.py`, with `ligne_journal` of `assistant/services_envoi.py`). Pure: the receipt and the
// failure of the connector arrive with the call; the HTTP classification, the uncertain answer, the journal kinds and
// the fields a reaction that went out adds to its summary leave it. A failure that proves nothing left releases the
// reservation; any doubt keeps it.

//nolint:misspell // the Python names cited and the journal kinds are French, byte for byte
package core

import "unicode/utf8"

// The kinds of a line of the write journal of a reaction (`_journaliser` calls in `cmd_reagir`): the reaction that
// went out, and the one whose outcome is unknown. Microsoft 365 keeps the historical teams-reaction kind; any other
// connector writes <connector>-reaction.
const (
	reactJournalKind          = "teams-reaction"
	reactJournalUncertainKind = "teams-reaction-incertain"
)

// ReactJournalKind is the journal kind of a reaction that went out: Microsoft 365 keeps teams-reaction,
// any other connector writes <connector>-reaction.
func ReactJournalKind(connector string) string {
	if connector == m365Connector || connector == "" {
		return reactJournalKind
	}
	return connector + "-reaction"
}

// ReactJournalUncertainKind is the uncertain journal kind of a reaction: Microsoft 365 keeps
// teams-reaction-incertain, any other connector writes <connector>-reaction-incertain.
func ReactJournalUncertainKind(connector string) string {
	if connector == m365Connector || connector == "" {
		return reactJournalUncertainKind
	}
	return connector + "-reaction-incertain"
}

// ReactHTTPFailure is the failure of a reaction the external system answered with a status of 300 or more, nil below:
// a 5xx may have left (uncertain), anything else is a refusal of the system (certain).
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

// UncertainReactionFailure is what a reaction answers when its write may have left: the reservation is kept and
// blocks any other reaction on the message until somebody checks at the source. kind names the failure the way
// Python names its exception.
func UncertainReactionFailure(sendID int64, cause error, tr *Translator) error {
	detail := cause.Error()
	if utf8.RuneCountInString(detail) > sendUncertainDetailRunes {
		detail = string([]rune(detail)[:sendUncertainDetailRunes])
	}
	return &ConnectorError{Code: CodeWriteUncertain, Reason: tr.T("msg.services_reaction.uncertain_reaction",
		IntParam("id", sendID), StringParam("type", pythonFailureKind(cause)), StringParam("detail", detail))}
}

// ReactDone is what a reaction that went out adds to the answer of its summary. Status is 0 when the connector gave
// none: the answer then carries null, as Python keeps the missing status.
type ReactDone struct {
	SendID   int64
	Status   int
	Approval string
	Journal  string
	Deferred *OwedQualifications
}

// ReactDoneFields are the fields of a reaction that went out, in Python's key order: the proof of the write, then
// the reminder of the qualifications still owed when there is any.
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
