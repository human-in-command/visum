//nolint:misspell // the internal keys and values are French, translated at the boundary
package core

import (
	"strconv"
	"strings"
	"time"
)

const (
	reportAnsweredPreview = 160
	reportSentPreview     = 500
)

type SentReport struct {
	Bridge      bool
	Thread      int64
	ThreadRef   string
	Message     Value
	NotesSendID int64
}

func (s SentReport) LinkValue() string {
	if s.Bridge {
		return s.ThreadRef + "/" + pythonText(s.Message)
	}
	return "notes/" + strconv.FormatInt(s.NotesSendID, 10)
}

type SendReportText struct {
	SendID       int64
	MandateID    int64
	MandateTitle string
	Channel      string
	Recipients   string
	Answered     string
	Sent         string
	At           time.Time
	Location     *time.Location
}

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

func SendReportSummary(sendID int64, tr *Translator) string {
	return tr.T("msg.services_envoi.report_summary", IntParam("id", sendID))
}

// Unlike PreviewText, the cut keeps a trailing space before the ellipsis.
func SendPreview(text string, limit int) string {
	t := strings.TrimSpace(whitespaceRunes.ReplaceAllString(text, " "))
	runes := []rune(t)
	if len(runes) <= limit {
		return t
	}
	return string(runes[:max(limit-1, 0)]) + "…"
}

func orQuestionMark(text string) string {
	if text == "" {
		return "?"
	}
	return text
}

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
