// CalDAV calendar request preview for dry-run and pre-flight confirmation.
package caldav

import (
	"net/http"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

func PreviewCalendarRequest(write core.CalendarWrite, loc *time.Location, tr *core.Translator) (core.CalendarRequestPreview, error) {
	target := strings.TrimSpace(textOf(write.Fields.Calendar))
	if target == "" {
		target = "default"
	}
	switch write.Operation {
	case core.CalendarReply:
		partstat, ok := caldavAnswerMap[write.Answer]
		if !ok {
			return core.CalendarRequestPreview{}, &core.AppError{
				Reason: tr.T("msg.caldav.unknown_answer", core.StringParam("answer", write.Answer)),
			}
		}
		body := core.ObjectValue(core.NewOrderedObject(
			core.Field{Key: "partstat", Value: core.StringValue(partstat)},
			core.Field{Key: "comment", Value: previewOptionalString(write.Comment)},
		))
		return core.CalendarRequestPreview{
			Method: http.MethodPut,
			Path:   "/calendars/" + target + "/{uid}.ics",
			Body:   body,
		}, nil
	case core.CalendarCreate:
		body, err := previewCreationBody(write.Fields, true, loc, tr)
		if err != nil {
			return core.CalendarRequestPreview{}, err
		}
		return core.CalendarRequestPreview{
			Method: http.MethodPut,
			Path:   "/calendars/" + target + "/<uid>.ics",
			Body:   body,
		}, nil
	case core.CalendarMeeting:
		body, err := previewMeetingBody(write.Fields, loc, tr)
		if err != nil {
			return core.CalendarRequestPreview{}, err
		}
		return core.CalendarRequestPreview{
			Method: http.MethodPut,
			Path:   "/calendars/" + target + "/<uid>.ics",
			Body:   body,
		}, nil
	case core.CalendarModify:
		body, err := previewModificationBody(write.Fields, loc, tr)
		if err != nil {
			return core.CalendarRequestPreview{}, err
		}
		return core.CalendarRequestPreview{
			Method: http.MethodPut,
			Path:   "/calendars/" + target + "/{uid}.ics",
			Body:   body,
		}, nil
	case core.CalendarDelete:
		if _, _, occID := decodeEventRef(strings.TrimSpace(write.EventRef)); occID != "" {
			return core.CalendarRequestPreview{
				Method: http.MethodPut,
				Path:   "/calendars/" + target + "/{uid}.ics",
				Body:   core.ObjectValue(core.NewOrderedObject(core.Field{Key: "exdate", Value: core.StringValue(occID)})),
			}, nil
		}
		return core.CalendarRequestPreview{
			Method: http.MethodDelete,
			Path:   "/calendars/" + target + "/{uid}.ics",
			Body:   core.NullValue(),
		}, nil
	default:
		return core.CalendarRequestPreview{}, &core.AppError{
			Reason: tr.T("msg.mail.unknown_operation", core.StringParam("operation", core.PythonRepr(write.Operation))),
		}
	}
}

func previewOptionalString(s string) core.Value {
	if trimmed := strings.TrimSpace(s); trimmed != "" {
		return core.StringValue(trimmed)
	}
	return core.NullValue()
}

func previewCreationBody(fields core.CalendarFields, isBlock bool, loc *time.Location, tr *core.Translator) (core.Value, error) {
	subject := strings.TrimSpace(textOf(fields.Subject))
	startText := strings.TrimSpace(textOf(fields.Start))
	endText := strings.TrimSpace(textOf(fields.End))
	if subject == "" || startText == "" || endText == "" {
		return core.Value{}, &core.AppError{Reason: tr.M("msg.caldav.fields_required")}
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
	transp := "OPAQUE"
	if strings.EqualFold(strings.TrimSpace(textOf(fields.ShownAs)), "free") {
		transp = "TRANSPARENT"
	}
	obj := core.NewOrderedObject(
		core.Field{Key: "summary", Value: core.StringValue(subject)},
		core.Field{Key: "dtstart", Value: startVal},
		core.Field{Key: "dtend", Value: endVal},
		core.Field{Key: "transp", Value: core.StringValue(transp)},
	)
	if desc := textOf(fields.Body); desc != "" {
		obj.Set("description", core.StringValue(desc))
	}
	if locText := textOf(fields.Location); locText != "" {
		obj.Set("location", core.StringValue(locText))
	}
	if isSet(fields.Private) {
		obj.Set("class", core.StringValue("PRIVATE"))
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
		obj.Set("dtstart", v)
	}
	if fields.End != nil {
		v, err := previewEventDate(*fields.End, allDay, loc)
		if err != nil {
			return core.Value{}, err
		}
		obj.Set("dtend", v)
	}
	if fields.Body != nil {
		obj.Set("description", core.StringValue(*fields.Body))
	}
	if fields.Location != nil {
		obj.Set("location", core.StringValue(*fields.Location))
	}
	if fields.ShownAs != nil {
		transp := "OPAQUE"
		if strings.EqualFold(strings.TrimSpace(*fields.ShownAs), "free") {
			transp = "TRANSPARENT"
		}
		obj.Set("transp", core.StringValue(transp))
	}
	if isSet(fields.Private) {
		obj.Set("class", core.StringValue("PRIVATE"))
	}
	if len(obj.Fields()) == 0 {
		return core.Value{}, &core.AppError{Reason: tr.M("msg.caldav.nothing_to_modify")}
	}
	return core.ObjectValue(obj), nil
}

func previewEventDate(isoUTC string, allDay bool, loc *time.Location) (core.Value, error) {
	parsed, err := core.ParseUTC(isoUTC)
	if err != nil {
		return core.Value{}, &core.AppError{Reason: err.Error()}
	}
	if allDay {
		return core.StringValue(core.LocalISO(parsed, loc)[:10]), nil
	}
	return core.StringValue(core.ToUTCISO(parsed)), nil
}
