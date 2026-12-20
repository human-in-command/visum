// Google Calendar event normalization and Python-compatible SHA-256 signatures (ported from `analyser_evenement` of
// `assistant/connecteurs/gmail/agenda.py`). Pure: no network, no store, and no clock reads.

package gmail

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

const (
	eventSignatureLength = 16

	requiredAttendee = "requis"     //nolint:misspell // stored value, shared with Python
	optionalAttendee = "facultatif" //nolint:misspell // stored value, shared with Python
	resourceAttendee = "ressource"  //nolint:misspell // stored value, shared with Python
)

var visumAnswerMap = map[string]string{
	"accepted":    "accepted",
	"declined":    "declined",
	"tentative":   "tentativelyAccepted",
	"needsAction": "notResponded",
}

type googleEvent struct {
	ID               string           `json:"id"`
	ICalUID          string           `json:"iCalUID"`
	Summary          string           `json:"summary"`
	Status           string           `json:"status"`
	Transparency     string           `json:"transparency"`
	Updated          string           `json:"updated"`
	HangoutLink      string           `json:"hangoutLink"`
	ConferenceData   json.RawMessage  `json:"conferenceData"`
	RecurringEventID string           `json:"recurringEventId"`
	Start            *googleEventTime `json:"start"`
	End              *googleEventTime `json:"end"`
	Organizer        *googleActor     `json:"organizer"`
	Attendees        []googleAttendee `json:"attendees"`
}

type googleEventTime struct {
	DateTime string `json:"dateTime"`
	Date     string `json:"date"`
}

type googleActor struct {
	Email       string `json:"email"`
	DisplayName string `json:"displayName"`
	Self        bool   `json:"self"`
}

type googleAttendee struct {
	Email          string `json:"email"`
	DisplayName    string `json:"displayName"`
	ResponseStatus string `json:"responseStatus"`
	Optional       bool   `json:"optional"`
	Resource       bool   `json:"resource"`
	Self           bool   `json:"self"`
}

func parseEventTime(block *googleEventTime, loc *time.Location) (iso string, allDay bool) {
	if block == nil {
		return "", false
	}
	if block.DateTime != "" {
		parsed, err := core.ParseUTC(block.DateTime)
		if err != nil {
			return "", false
		}
		return core.ToUTCISO(parsed), false
	}
	if block.Date != "" {
		dateOnly := block.Date
		if len(dateOnly) > 10 {
			dateOnly = dateOnly[:10]
		}
		parsed, err := core.ParseHuman(dateOnly, loc)
		if err != nil {
			return "", true
		}
		return core.ToUTCISO(parsed), true
	}
	return "", false
}

func parseEvent(raw googleEvent, cal googleCalendar, ownerAddresses []string, loc *time.Location) (core.SourceEvent, error) {
	calID := cmp.Or(cal.ID, "primary")
	primary := cal.Primary || calID == "primary"
	agendaName := calendarDisplayName(cal)
	agendaID := calID
	if primary {
		agendaID = "primary"
	}
	start, allDayStart := parseEventTime(raw.Start, loc)
	end, allDayEnd := parseEventTime(raw.End, loc)
	allDay := allDayStart || allDayEnd

	var orgMail, orgName string
	var ownerOrganizes bool
	if raw.Organizer != nil {
		orgMail = strings.ToLower(strings.TrimSpace(raw.Organizer.Email))
		orgName = strings.TrimSpace(cmp.Or(raw.Organizer.DisplayName, raw.Organizer.Email))
		ownerOrganizes = raw.Organizer.Self || (orgMail != "" && slices.Contains(ownerAddresses, orgMail))
	}

	attendees, ownerAnswer := parseAttendees(raw.Attendees, ownerAddresses, ownerOrganizes)
	subject := strings.TrimSpace(raw.Summary)
	cancelled := raw.Status == "cancelled"
	online := hasOnlineMeeting(raw.HangoutLink, raw.ConferenceData)
	shownAs := "busy"
	if raw.Transparency == "transparent" {
		shownAs = "free"
	}
	eventType := "singleInstance"
	if raw.RecurringEventID != "" {
		eventType = "occurrence"
	}
	ref := encodeEventRef(calID, raw.ID, primary)

	sig, err := hashEventValues(
		core.StringValue(ref), core.StringValue(subject), textOrNull(start), textOrNull(end),
		core.BoolValue(cancelled), core.BoolValue(online), textOrNull(orgMail), core.StringValue(agendaID),
	)
	if err != nil {
		return core.SourceEvent{}, err
	}
	sigAgenda, err := hashCalendarSignature(ownerAnswer, ownerOrganizes, shownAs, allDay, eventType, agendaID, agendaName, attendees)
	if err != nil {
		return core.SourceEvent{}, err
	}

	var modifiedAt string
	if raw.Updated != "" {
		if parsed, err := core.ParseUTC(raw.Updated); err == nil {
			modifiedAt = core.ToUTCISO(parsed)
		}
	}

	return core.SourceEvent{
		Ref:               ref,
		ICalUID:           raw.ICalUID,
		SeriesRef:         raw.RecurringEventID,
		Type:              eventType,
		Subject:           subject,
		Start:             start,
		End:               end,
		AllDay:            allDay,
		OrganizerName:     orgName,
		OrganizerMail:     orgMail,
		OwnerOrganizes:    ownerOrganizes,
		OwnerAnswer:       ownerAnswer,
		ShownAs:           shownAs,
		Online:            online,
		Cancelled:         cancelled,
		ModifiedAt:        modifiedAt,
		Signature:         sig,
		CalendarSignature: sigAgenda,
		AgendaID:          agendaID,
		AgendaName:        agendaName,
		Attendees:         attendees,
		Change:            core.EventUnchanged,
	}, nil
}

func parseAttendees(raw []googleAttendee, ownerAddresses []string, ownerOrganizes bool) ([]core.SourceAttendee, string) {
	ownerAnswer := "none"
	if ownerOrganizes {
		ownerAnswer = "organizer"
	}
	attendees := make([]core.SourceAttendee, 0, len(raw))
	for _, att := range raw {
		mail := strings.ToLower(strings.TrimSpace(att.Email))
		name := strings.TrimSpace(cmp.Or(att.DisplayName, att.Email))
		answer := cmp.Or(visumAnswerMap[att.ResponseStatus], "none")
		role := requiredAttendee
		switch {
		case att.Resource:
			role = resourceAttendee
		case att.Optional:
			role = optionalAttendee
		}
		attendees = append(attendees, core.SourceAttendee{
			Name:   name,
			Mail:   mail,
			Answer: answer,
			Role:   role,
		})
		if !ownerOrganizes && (att.Self || (mail != "" && slices.Contains(ownerAddresses, mail))) {
			ownerAnswer = answer
		}
	}
	return attendees, ownerAnswer
}

func hasOnlineMeeting(hangoutLink string, conferenceData json.RawMessage) bool {
	if strings.TrimSpace(hangoutLink) != "" {
		return true
	}
	trimmed := strings.TrimSpace(string(conferenceData))
	return trimmed != "" && trimmed != "null" && trimmed != "{}"
}

func hashCalendarSignature(
	ownerAnswer string,
	ownerOrganizes bool,
	shownAs string,
	allDay bool,
	eventType string,
	agendaID string,
	agendaName string,
	attendees []core.SourceAttendee,
) (string, error) {
	attValues := make([]core.Value, len(attendees))
	for i, att := range attendees {
		attValues[i] = core.ListValue([]core.Value{
			textOrNull(att.Mail),
			core.StringValue(att.Answer),
			core.StringValue(att.Role),
		})
	}
	return hashEventValues(
		core.StringValue(ownerAnswer), core.BoolValue(ownerOrganizes), core.StringValue(shownAs),
		core.BoolValue(allDay), core.StringValue(eventType), core.StringValue(agendaID),
		core.StringValue(agendaName), core.ListValue(attValues),
	)
}

func hashEventValues(parts ...core.Value) (string, error) {
	encoded, err := core.PythonJSON(core.ListValue(parts))
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(encoded))
	return hex.EncodeToString(sum[:])[:eventSignatureLength], nil
}

func textOrNull(text string) core.Value {
	if text == "" {
		return core.NullValue()
	}
	return core.StringValue(text)
}
