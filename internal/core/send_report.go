// The report of an automatic send to the owner (ported from `composer_compte_rendu` of
// `assistant/services_envoi.py` and `compte_rendu` of `assistant/notification.py`). Pure: the text of the report,
// where it went, and the link that takes the send out of the sends still to report.

//nolint:misspell // the internal keys and values are French, translated at the boundary
package core

import (
	"strconv"
	"strings"
	"time"
)

// The previews of a report: the message answered, then the text sent.
const (
	reportAnsweredPreview = 160
	reportSentPreview     = 500
)

// SentReport is where a report went: a message in the owner's bridge thread, or a send in the notes chat.
type SentReport struct {
	Bridge      bool
	Thread      int64
	ThreadRef   string // the owner's thread as configured, which the link keeps as written
	Message     Value  // the bridge message id, as the bridge answered it
	NotesSendID int64
}

// LinkValue is the value of the `compte_rendu` link of the send: `thread/message` over the bridge, `notes/send`
// in the notes chat.
func (s SentReport) LinkValue() string {
	if s.Bridge {
		return s.ThreadRef + "/" + pythonText(s.Message)
	}
	return "notes/" + strconv.FormatInt(s.NotesSendID, 10)
}

// SendReportText is what the report of one automatic send tells.
type SendReportText struct {
	SendID       int64
	MandateID    int64
	MandateTitle string
	Channel      string
	Recipients   string
	Answered     string // the text of the message answered, or else its subject
	Sent         string // the text that left, marked
	At           time.Time
	Location     *time.Location
}

// ComposeSendReport is the text of the report (`composer_compte_rendu`), one line per fact.
func ComposeSendReport(in SendReportText, tr *Translator) string {
	return strings.Join([]string{
		tr.T("msg.services_envoi.report_title", IntParam("envoi_id", in.SendID), IntParam("mandat_id", in.MandateID),
			StringParam("titre", in.MandateTitle)),
		tr.T("msg.services_envoi.report_to", StringParam("destinataires", orQuestionMark(in.Recipients)),
			StringParam("canal", orQuestionMark(in.Channel)), StringParam("heure", LocalISO(in.At, in.Location))),
		tr.T("msg.services_envoi.report_in_reply_to",
			StringParam("apercu", SendPreview(in.Answered, reportAnsweredPreview))),
		tr.T("msg.services_envoi.report_sent", StringParam("apercu", SendPreview(in.Sent, reportSentPreview))),
		tr.M("msg.services_envoi.report_how_to_stop", IntParam("id", in.MandateID)),
	}, "\n")
}

// SendReportSummary is the summary of the report, the line the bridge shows first.
func SendReportSummary(sendID int64, tr *Translator) string {
	return tr.T("msg.services_envoi.report_summary", IntParam("id", sendID))
}

// SendPreview is the flat one-line preview of the send (`services_envoi.apercu`): whitespace collapsed, then cut at
// limit characters with an ellipsis. Unlike PreviewText, the cut keeps a trailing space.
func SendPreview(text string, limit int) string {
	t := strings.TrimSpace(whitespaceRunes.ReplaceAllString(text, " "))
	runes := []rune(t)
	if len(runes) <= limit {
		return t
	}
	return string(runes[:max(limit-1, 0)]) + "…"
}

// orQuestionMark is a text, or "?" when it is empty.
func orQuestionMark(text string) string {
	if text == "" {
		return "?"
	}
	return text
}

// pythonText renders a value as Python's str() does: its text, its number, True or False, and None for null.
func pythonText(v Value) string {
	switch v.Kind {
	case ValueString:
		return v.Text
	case ValueInt:
		return strconv.FormatInt(v.Int, 10)
	case ValueFloat:
		return PythonRepr(v.Float)
	case ValueBool:
		if v.Bool {
			return "True"
		}
		return "False"
	case ValueNull:
		return "None"
	case ValueList, ValueObject:
		text, err := PythonJSON(v)
		if err != nil {
			return ""
		}
		return text
	default:
		return ""
	}
}
