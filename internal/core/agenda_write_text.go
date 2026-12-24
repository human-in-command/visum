// Bytes must match Python's: a changed word or hour changes the seal.

package core

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	CalendarReply   = "repondre"
	CalendarCreate  = "creer"
	CalendarModify  = "modifier"
	CalendarDelete  = "supprimer"
	CalendarMeeting = "reunion"
)

var CalendarOperations = []string{CalendarReply, CalendarCreate, CalendarModify, CalendarDelete, CalendarMeeting}

const (
	CalendarAnswerAccept    = "accepter"
	CalendarAnswerDecline   = "decliner"
	CalendarAnswerTentative = "provisoire"
)

var CalendarAnswers = []string{CalendarAnswerAccept, CalendarAnswerDecline, CalendarAnswerTentative}

const (
	InviteeRequired = "requis"
	InviteeOptional = "facultatif"
)

var ErrNoInvitee = errors.New("a meeting needs at least one invitee")

const calendarTextPrefix = "agenda:"

type CalendarInvitee struct {
	Address string `json:"adresse"`
	Role    string `json:"role"`
}

// A nil field is left alone; instants are UTC ISO.
type CalendarFields struct {
	Calendar *string           `json:"agenda"`
	Body     *string           `json:"corps"`
	Start    *string           `json:"debut"`
	End      *string           `json:"fin"`
	Invitees []CalendarInvitee `json:"invites"`
	AllDay   *bool             `json:"journee"`
	Location *string           `json:"lieu"`
	ShownAs  *string           `json:"montre_comme"`
	Private  *bool             `json:"prive"`
	Subject  *string           `json:"sujet"`
	Teams    *bool             `json:"teams"`
}

// EventRef is empty for a new event.
type CalendarWrite struct {
	Operation  string
	EventRef   string
	Answer     string
	Comment    string
	SendAnswer bool
	Fields     CalendarFields
}

// Escapes as Python's json.dumps(ensure_ascii=False) does, and nothing more.
func writeJSONString(out *strings.Builder, text string) {
	out.WriteByte('"')
	for _, r := range text {
		switch r {
		case '"':
			out.WriteString(`\"`)
		case '\\':
			out.WriteString(`\\`)
		case '\n':
			out.WriteString(`\n`)
		case '\r':
			out.WriteString(`\r`)
		case '\t':
			out.WriteString(`\t`)
		case '\f':
			out.WriteString(`\f`)
		case '\b':
			out.WriteString(`\b`)
		default:
			if r < 0x20 {
				_, _ = fmt.Fprintf(out, `\u%04x`, r)
				continue
			}
			out.WriteRune(r)
		}
	}
	out.WriteByte('"')
}

type canonicalObject struct {
	out   strings.Builder
	valid bool
}

func newCanonicalObject() *canonicalObject { return &canonicalObject{valid: true} }

func (o *canonicalObject) raw(key, value string) {
	if o.out.Len() > 0 {
		o.out.WriteByte(',')
	}
	writeJSONString(&o.out, key)
	o.out.WriteByte(':')
	o.out.WriteString(value)
}

func (o *canonicalObject) text(key string, value *string) {
	if value == nil {
		return
	}
	o.valid = o.valid && utf8.ValidString(*value)
	var quoted strings.Builder
	writeJSONString(&quoted, *value)
	o.raw(key, quoted.String())
}

func (o *canonicalObject) flag(key string, value *bool) {
	if value != nil {
		o.raw(key, strconv.FormatBool(*value))
	}
}

func (o *canonicalObject) String() string { return "{" + o.out.String() + "}" }

// Sorted so that the order of the options changes no seal.
func SortInvitees(invitees []CalendarInvitee) []CalendarInvitee {
	rank := func(role string) int {
		switch role {
		case InviteeRequired:
			return 0
		case InviteeOptional:
			return 1
		default:
			return 9
		}
	}
	sorted := slices.Clone(invitees)
	slices.SortStableFunc(sorted, func(a, b CalendarInvitee) int {
		if order := rank(a.Role) - rank(b.Role); order != 0 {
			return order
		}
		return strings.Compare(a.Address, b.Address)
	})
	return sorted
}

func canonicalFields(operation string, fields CalendarFields) (*canonicalObject, error) {
	teams := fields.Teams
	if operation == CalendarMeeting {
		if len(fields.Invitees) == 0 {
			return nil, ErrNoInvitee
		}
		withLink := teams != nil && *teams
		teams = &withLink
	} else if len(fields.Invitees) > 0 {
		return nil, fmt.Errorf("%w: only a meeting has invitees", ErrUnsealable)
	}
	object := newCanonicalObject()
	object.text("agenda", fields.Calendar)
	object.text("corps", fields.Body)
	object.text("debut", fields.Start)
	object.text("fin", fields.End)
	if len(fields.Invitees) > 0 {
		list := make([]string, 0, len(fields.Invitees))
		for _, invitee := range SortInvitees(fields.Invitees) {
			if invitee.Role != InviteeRequired && invitee.Role != InviteeOptional {
				return nil, fmt.Errorf("%w: unknown role %q", ErrUnsealable, invitee.Role)
			}
			item := newCanonicalObject()
			item.text("adresse", &invitee.Address)
			item.text("role", &invitee.Role)
			object.valid = object.valid && item.valid
			list = append(list, item.String())
		}
		object.raw("invites", "["+strings.Join(list, ",")+"]")
	}
	object.flag("journee", fields.AllDay)
	object.text("lieu", fields.Location)
	object.text("montre_comme", fields.ShownAs)
	object.flag("prive", fields.Private)
	object.text("sujet", fields.Subject)
	object.flag("teams", teams)
	return object, nil
}

// An unknown operation, answer or role has no text, nor does a write about an unnamed event.
func CanonicalCalendarText(write CalendarWrite) (string, error) {
	if !slices.Contains(CalendarOperations, write.Operation) {
		return "", fmt.Errorf("%w: unknown calendar operation %q", ErrUnsealable, write.Operation)
	}
	object := newCanonicalObject()
	reply := write.Operation == CalendarReply
	switch write.Operation {
	case CalendarCreate, CalendarModify, CalendarMeeting:
		fields, err := canonicalFields(write.Operation, write.Fields)
		if err != nil {
			return "", err
		}
		object.valid = fields.valid
		object.raw("champs", fields.String())
	case CalendarReply:
		if !slices.Contains(CalendarAnswers, write.Answer) {
			return "", fmt.Errorf("%w: unknown answer %q", ErrUnsealable, write.Answer)
		}
		comment := strings.TrimFunc(write.Comment, searchSpace)
		object.text("commentaire", &comment)
		object.flag("envoyer_reponse", &write.SendAnswer) //nolint:misspell // name shared with Python
	}
	if write.EventRef != "" {
		object.text("evenement", &write.EventRef)
	} else if write.Operation == CalendarCreate || write.Operation == CalendarMeeting {
		object.raw("evenement", "null")
	} else {
		return "", fmt.Errorf("%w: a %s write names its event", ErrUnsealable, write.Operation)
	}
	object.text("operation", &write.Operation)
	if reply {
		object.text("reponse", &write.Answer) //nolint:misspell // name shared with Python
	}
	if !object.valid {
		return "", fmt.Errorf("%w: text that is not valid UTF-8", ErrUnsealable)
	}
	return calendarTextPrefix + object.String(), nil
}

func SealCalendarWrite(write CalendarWrite) (string, error) {
	text, err := CanonicalCalendarText(write)
	if err != nil {
		return "", err
	}
	return SealText(text), nil
}

// False unless the text is exactly its own canonical form: other keys, order or blanks are refused.
func ReadCalendarText(text string) (CalendarWrite, bool) {
	raw, ok := strings.CutPrefix(text, calendarTextPrefix)
	if !ok {
		return CalendarWrite{}, false
	}
	var read struct {
		Operation  string         `json:"operation"`
		EventRef   string         `json:"evenement"`
		Answer     string         `json:"reponse"` //nolint:misspell // name shared with Python
		Comment    string         `json:"commentaire"`
		SendAnswer bool           `json:"envoyer_reponse"` //nolint:misspell // name shared with Python
		Fields     CalendarFields `json:"champs"`
	}
	if err := json.Unmarshal([]byte(raw), &read); err != nil {
		return CalendarWrite{}, false
	}
	write := CalendarWrite{Operation: read.Operation, EventRef: read.EventRef, Answer: read.Answer, Comment: read.Comment,
		SendAnswer: read.SendAnswer, Fields: read.Fields}
	if again, err := CanonicalCalendarText(write); err != nil || again != text {
		return CalendarWrite{}, false
	}
	return write, true
}

func CalendarReservationKey(write CalendarWrite) (string, error) {
	text, err := CanonicalCalendarText(write)
	if err != nil {
		return "", err
	}
	if write.EventRef != "" {
		return write.Operation + ":" + write.EventRef, nil
	}
	return write.Operation + ":" + sealOf(text)[:24], nil
}

func StoredCalendarOperation(operation string) string {
	if operation == CalendarMeeting {
		return CalendarCreate
	}
	return operation
}
