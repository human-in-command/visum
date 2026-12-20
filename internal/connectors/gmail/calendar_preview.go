// Pure Google Calendar request preview (ported from `requete_agenda` and `corps_*` of
// `assistant/connecteurs/gmail/agenda.py`): builds the HTTP method, path, and ordered JSON body for `--dry-run`
// without touching the network.

package gmail

import (
	"net/http"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

// PreviewCalendarRequest builds the HTTP call that `WriteCalendar` would make, without network I/O.
func PreviewCalendarRequest(write core.CalendarWrite, loc *time.Location, tr *core.Translator) (core.CalendarRequestPreview, error) {
	target := textOf(write.Fields.Calendar)
	if target == "" {
		target = "primary"
	}
	switch write.Operation {
	case core.CalendarReply:
		googleAnswer, ok := googleAnswerMap[write.Answer]
		if !ok {
			return core.CalendarRequestPreview{}, &core.AppError{
				Reason: tr.T("msg.gmail_agenda.unknown_answer", core.StringParam("answer", write.Answer)),
			}
		}
		sendUpdates := "none"
		if write.SendAnswer {
			sendUpdates = "all"
		}
		comment := core.NullValue()
		if trimmed := strings.TrimSpace(write.Comment); trimmed != "" {
			comment = core.StringValue(trimmed)
		}
		body := core.ObjectValue(core.NewOrderedObject(
			core.Field{Key: "responseStatus", Value: core.StringValue(googleAnswer)},
			core.Field{Key: "comment", Value: comment},
		))
		return core.CalendarRequestPreview{
			Method: http.MethodPatch,
			Path:   "/calendars/" + target + "/events/{id}?sendUpdates=" + sendUpdates,
			Body:   body,
		}, nil
	case core.CalendarCreate:
		body, err := previewCreationBody(write.Fields, true, loc, tr)
		if err != nil {
			return core.CalendarRequestPreview{}, err
		}
		return core.CalendarRequestPreview{Method: http.MethodPost, Path: "/calendars/" + target + "/events", Body: body}, nil
	case core.CalendarMeeting:
		body, err := previewMeetingBody(write.Fields, loc, tr)
		if err != nil {
			return core.CalendarRequestPreview{}, err
		}
		return core.CalendarRequestPreview{Method: http.MethodPost, Path: "/calendars/" + target + "/events?sendUpdates=all", Body: body}, nil
	case core.CalendarModify:
		body, err := previewModificationBody(write.Fields, loc, tr)
		if err != nil {
			return core.CalendarRequestPreview{}, err
		}
		return core.CalendarRequestPreview{Method: http.MethodPatch, Path: "/calendars/" + target + "/events/{id}", Body: body}, nil
	case core.CalendarDelete:
		return core.CalendarRequestPreview{Method: http.MethodDelete, Path: "/calendars/" + target + "/events/{id}", Body: core.NullValue()}, nil
	default:
		return core.CalendarRequestPreview{}, &core.AppError{
			Reason: tr.T("msg.mail.unknown_operation", core.StringParam("operation", core.PythonRepr(write.Operation))),
		}
	}
}

func previewCreationBody(fields core.CalendarFields, isBlock bool, loc *time.Location, tr *core.Translator) (core.Value, error) {
	subject := strings.TrimSpace(textOf(fields.Subject))
	startText := strings.TrimSpace(textOf(fields.Start))
	endText := strings.TrimSpace(textOf(fields.End))
	if subject == "" || startText == "" || endText == "" {
		return core.Value{}, &core.AppError{Reason: tr.T("msg.gmail_agenda.fields_required")}
	}
	if isBlock {
		subject = core.BlockSubject(subject)
	}
	allDay := isSet(fields.AllDay)
	startVal, err := previewEventDate(startText, allDay, loc)
	if err != nil {
		return core.Value{}, err
	}
	endVal, err := previewEventDate(endText, allDay, loc)
	if err != nil {
		return core.Value{}, err
	}
	obj := core.NewOrderedObject(
		core.Field{Key: "summary", Value: core.StringValue(subject)},
		core.Field{Key: "start", Value: startVal},
		core.Field{Key: "end", Value: endVal},
		core.Field{Key: "transparency", Value: core.StringValue(googleTransparency(textOf(fields.ShownAs)))},
	)
	if desc := textOf(fields.Body); desc != "" {
		obj.Set("description", core.StringValue(desc))
	}
	if locText := textOf(fields.Location); locText != "" {
		obj.Set("location", core.StringValue(locText))
	}
	if isSet(fields.Private) {
		obj.Set("visibility", core.StringValue("private"))
	}
	return core.ObjectValue(obj), nil
}

func previewMeetingBody(fields core.CalendarFields, loc *time.Location, tr *core.Translator) (core.Value, error) {
	base, err := previewCreationBody(fields, false, loc, tr)
	if err != nil {
		return core.Value{}, err
	}
	attendees := make([]core.Value, 0, len(fields.Invitees))
	for _, inv := range fields.Invitees {
		addr := strings.ToLower(strings.TrimSpace(inv.Address))
		if addr == "" || !strings.Contains(addr, "@") {
			continue
		}
		attendees = append(attendees, core.ObjectValue(core.NewOrderedObject(
			core.Field{Key: "email", Value: core.StringValue(addr)},
			core.Field{Key: "optional", Value: core.BoolValue(inv.Role == core.InviteeOptional)},
		)))
	}
	obj := base.Object.Clone()
	obj.Set("attendees", core.ListValue(attendees))
	return core.ObjectValue(obj), nil
}

func previewModificationBody(fields core.CalendarFields, loc *time.Location, tr *core.Translator) (core.Value, error) {
	obj := core.NewOrderedObject()
	allDay := isSet(fields.AllDay)
	if fields.Subject != nil {
		if s := strings.TrimSpace(*fields.Subject); s != "" {
			obj.Set("summary", core.StringValue(s))
		}
	}
	if fields.Start != nil {
		v, err := previewEventDate(*fields.Start, allDay, loc)
		if err != nil {
			return core.Value{}, err
		}
		obj.Set("start", v)
	}
	if fields.End != nil {
		v, err := previewEventDate(*fields.End, allDay, loc)
		if err != nil {
			return core.Value{}, err
		}
		obj.Set("end", v)
	}
	if fields.Body != nil {
		obj.Set("description", core.StringValue(*fields.Body))
	}
	if fields.Location != nil {
		obj.Set("location", core.StringValue(*fields.Location))
	}
	if fields.ShownAs != nil {
		obj.Set("transparency", core.StringValue(googleTransparency(*fields.ShownAs)))
	}
	if isSet(fields.Private) {
		obj.Set("visibility", core.StringValue("private"))
	}
	if len(obj.Fields()) == 0 {
		return core.Value{}, &core.AppError{Reason: tr.T("msg.gmail_agenda.nothing_to_modify")}
	}
	return core.ObjectValue(obj), nil
}

func previewEventDate(isoUTC string, allDay bool, loc *time.Location) (core.Value, error) {
	parsed, err := core.ParseUTC(isoUTC)
	if err != nil {
		return core.Value{}, &core.AppError{Reason: err.Error()}
	}
	if allDay {
		return core.ObjectValue(core.NewOrderedObject(
			core.Field{Key: "date", Value: core.StringValue(core.LocalISO(parsed, loc)[:10])},
		)), nil
	}
	return core.ObjectValue(core.NewOrderedObject(
		core.Field{Key: "dateTime", Value: core.StringValue(core.ToUTCISO(parsed))},
		core.Field{Key: "timeZone", Value: core.StringValue("UTC")},
	)), nil
}
