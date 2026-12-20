// A calendar event of Graph and its normalization (ported from `analyser_evenement` and its two signatures, of
// `assistant/connecteurs/m365/analyse.py`). The signatures are stored and compared from one pass to the next: they are
// the ones Python computes, to the byte, or every known meeting would be told as modified.

package m365

import (
	"cmp"
	"crypto/sha1" //nolint:gosec // a change marker shared with Python, not a protection
	"encoding/hex"
	"slices"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

const (
	eventFields = "id,iCalUId,subject,start,end,lastModifiedDateTime,organizer,attendees,isCancelled," +
		"isOnlineMeeting,isAllDay,responseStatus,isOrganizer,showAs,type,seriesMasterId"
	signatureLength = 16
)

// attendeeRoles are the stored roles of the kinds Graph gives. Any other kind is a required attendee.
var attendeeRoles = map[string]string{"optional": "facultatif", "resource": "ressource"} //nolint:misspell // stored values, shared with Python

const requiredAttendee = "requis" //nolint:misspell // stored value, shared with Python

var ownerAnswers = []string{"none", "organizer", "tentativelyAccepted", "accepted", "declined", "notResponded"}

// windowsZones are the Windows names Graph may give a zone by.
var windowsZones = map[string]string{"Romance Standard Time": "Europe/Paris", "W. Europe Standard Time": "Europe/Berlin",
	"GMT Standard Time": "Europe/London", "Central Europe Standard Time": "Europe/Budapest"}

type graphEvent struct {
	ID         string          `json:"id"`
	ICalUID    string          `json:"iCalUId"`
	Subject    *string         `json:"subject"` // its signature tells an empty subject from none
	Start      graphTime       `json:"start"`
	End        graphTime       `json:"end"`
	ModifiedAt string          `json:"lastModifiedDateTime"`
	Organizer  graphRecipient  `json:"organizer"`
	Attendees  []graphAttendee `json:"attendees"`
	Cancelled  bool            `json:"isCancelled"`
	Online     bool            `json:"isOnlineMeeting"`
	AllDay     bool            `json:"isAllDay"`
	Answer     graphAnswer     `json:"responseStatus"`
	Organizes  bool            `json:"isOrganizer"`
	ShownAs    string          `json:"showAs"`
	Type       string          `json:"type"`
	SeriesRef  string          `json:"seriesMasterId"`
}

// graphTime is a wall time and its zone.
type graphTime struct {
	DateTime string `json:"dateTime"`
	Zone     string `json:"timeZone"`
}

type graphAnswer struct {
	Response string `json:"response"`
}

type graphAttendee struct {
	graphRecipient
	Type   string      `json:"type"`
	Status graphAnswer `json:"status"`
}

// utc is the instant as it is stored, "" when it cannot be read.
func (g graphTime) utc() string {
	read, err := core.ParseHuman(g.DateTime, zoneNamed(g.Zone))
	if err != nil {
		return ""
	}
	return core.ToUTCISO(read)
}

// zoneNamed is a zone of Graph, UTC when it is not known.
func zoneNamed(name string) *time.Location {
	if known := windowsZones[name]; known != "" {
		name = known
	}
	if name == "Local" { // Go reads it as the zone of the machine
		return time.UTC
	}
	location, err := time.LoadLocation(name)
	if err != nil {
		return time.UTC
	}
	return location
}

// event is the event, with nothing to tell of it: what changed is known only by a pass.
func (g graphEvent) event() (core.SourceEvent, error) {
	event := core.SourceEvent{Ref: g.ID, ICalUID: g.ICalUID, SeriesRef: g.SeriesRef, Type: g.Type,
		Start: g.Start.utc(), End: g.End.utc(), AllDay: g.AllDay,
		OrganizerName: g.Organizer.Address.Name, OrganizerMail: g.Organizer.Address.Address, OwnerOrganizes: g.Organizes,
		ShownAs: g.ShownAs, Online: g.Online, Cancelled: g.Cancelled, ModifiedAt: utcISO(g.ModifiedAt),
		Attendees: make([]core.SourceAttendee, 0, len(g.Attendees)), Change: core.EventUnchanged}
	subject := core.NullValue()
	if g.Subject != nil {
		event.Subject, subject = *g.Subject, core.StringValue(*g.Subject)
	}
	if slices.Contains(ownerAnswers, g.Answer.Response) {
		event.OwnerAnswer = g.Answer.Response
	}
	for _, one := range g.Attendees {
		event.Attendees = append(event.Attendees, core.SourceAttendee{Name: one.Address.Name, Mail: one.Address.Address,
			Answer: one.Status.Response, Role: cmp.Or(attendeeRoles[one.Type], requiredAttendee)})
	}
	var err error
	if event.Signature, err = signature(subject, textOrNull(event.Start), textOrNull(event.End),
		textOrNull(event.ModifiedAt), core.BoolValue(event.Cancelled)); err != nil {
		return core.SourceEvent{}, err
	}
	event.CalendarSignature, err = calendarSignature(event)
	return event, err
}

// calendarSignature covers what updates a stored event without a word to the owner: their answer, the organizer, how the
// time is shown, and the attendees in any order (`signature_agenda`).
func calendarSignature(event core.SourceEvent) (string, error) {
	rows := make([][]string, len(event.Attendees))
	for i, one := range event.Attendees {
		rows[i] = []string{cmp.Or(one.Mail, one.Name), one.Role, one.Answer}
	}
	slices.SortFunc(rows, slices.Compare[[]string])
	attendees := make([]core.Value, len(rows))
	for i, row := range rows {
		attendees[i] = core.ListValue([]core.Value{core.StringValue(row[0]), core.StringValue(row[1]), core.StringValue(row[2])})
	}
	return signature(textOrNull(event.OwnerAnswer), core.BoolValue(event.OwnerOrganizes), textOrNull(event.ShownAs),
		textOrNull(event.Type), core.BoolValue(event.AllDay), core.ListValue(attendees))
}

func signature(parts ...core.Value) (string, error) {
	text, err := core.PythonJSON(core.ListValue(parts))
	if err != nil {
		return "", err
	}
	sum := sha1.Sum([]byte(text)) //nolint:gosec // a change marker shared with Python, not a protection
	return hex.EncodeToString(sum[:])[:signatureLength], nil
}

func textOrNull(text string) core.Value {
	if text == "" {
		return core.NullValue()
	}
	return core.StringValue(text)
}
