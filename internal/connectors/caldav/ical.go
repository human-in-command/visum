// Pure RFC 5545 iCalendar parser, recurrence expander, and generator for CalDAV.
package caldav

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/human-in-command/visum/internal/connectors/wire"
	"github.com/human-in-command/visum/internal/core"
)

type icalProp struct {
	Name   string
	Params map[string]string
	Value  string
}

type icalVEvent struct {
	UID          string
	Summary      string
	Description  string
	Location     string
	URL          string
	Conference   string
	Status       string
	Transp       string
	Class        string
	Sequence     int
	Start        time.Time
	StartLocal   time.Time
	End          time.Time
	HasEnd       bool
	AllDay       bool
	ModifiedAt   time.Time
	RecurrenceID *time.Time
	RRule        string
	RDates       []recurrenceDate
	ExDates      []time.Time
	Organizer    *icalActor
	Attendees    []icalActor
	UnknownZones []string
}

type icalActor struct {
	Mail   string
	Name   string
	Role   string
	Part   string
	CUType string
}

const icalMaxLineOctets = 75

func unfoldICal(raw string) []string {
	normalized := strings.ReplaceAll(raw, "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\r", "\n")
	rawLines := strings.Split(normalized, "\n")
	out := make([]string, 0, len(rawLines))
	for _, line := range rawLines {
		if (strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t")) && len(out) > 0 {
			out[len(out)-1] += line[1:]
			continue
		}
		if line != "" {
			out = append(out, line)
		}
	}
	return out
}

func foldICalLine(line string) string {
	if len(line) <= icalMaxLineOctets {
		return line
	}
	var b strings.Builder
	b.Grow(len(line) + (len(line)/(icalMaxLineOctets-1))*3)
	limit := icalMaxLineOctets
	start := 0
	for pos := 0; pos < len(line); {
		_, size := utf8.DecodeRuneInString(line[pos:])
		if pos-start+size > limit && pos > start {
			if start > 0 {
				b.WriteString("\r\n ")
			}
			b.WriteString(line[start:pos])
			start = pos
			limit = icalMaxLineOctets - 1
		}
		pos += size
	}
	if start > 0 {
		b.WriteString("\r\n ")
	}
	b.WriteString(line[start:])
	return b.String()
}

func joinICalLines(lines []string) string {
	folded := make([]string, len(lines))
	for i, line := range lines {
		folded[i] = foldICalLine(line)
	}
	return strings.Join(folded, "\r\n") + "\r\n"
}

func parseICalLine(line string) (icalProp, bool) {
	colonIdx := indexOutsideQuotes(line, ':')
	if colonIdx <= 0 {
		return icalProp{}, false
	}
	left := line[:colonIdx]
	value := line[colonIdx+1:]
	parts := splitOutsideQuotes(left, ';')
	name := strings.ToUpper(strings.TrimSpace(parts[0]))
	if name == "" {
		return icalProp{}, false
	}
	params := make(map[string]string, len(parts)-1)
	for _, p := range parts[1:] {
		k, v, ok := strings.Cut(p, "=")
		if !ok {
			continue
		}
		key := strings.ToUpper(strings.TrimSpace(k))
		val := strings.TrimSpace(v)
		if len(val) >= 2 && val[0] == '"' && val[len(val)-1] == '"' {
			val = val[1 : len(val)-1]
		}
		params[key] = val
	}
	return icalProp{Name: name, Params: params, Value: value}, true
}

func indexOutsideQuotes(s string, target byte) int {
	inQuotes := false
	for i := 0; i < len(s); i++ {
		if s[i] == '"' {
			inQuotes = !inQuotes
		} else if s[i] == target && !inQuotes {
			return i
		}
	}
	return -1
}

func splitOutsideQuotes(s string, sep byte) []string {
	var out []string
	start := 0
	inQuotes := false
	for i := 0; i < len(s); i++ {
		if s[i] == '"' {
			inQuotes = !inQuotes
		} else if s[i] == sep && !inQuotes {
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	return append(out, s[start:])
}

func unescapeICalText(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			switch s[i+1] {
			case 'n', 'N':
				b.WriteByte('\n')
				i++
				continue
			case ',', ';', '\\':
				b.WriteByte(s[i+1])
				i++
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func escapeICalText(s string) string {
	r := strings.NewReplacer(
		`\`, `\\`,
		";", `\;`,
		",", `\,`,
		"\r\n", `\n`,
		"\n", `\n`,
		"\r", `\n`,
	)
	return r.Replace(s)
}

func parseICalTime(val string, params map[string]string, defaultLoc *time.Location) (time.Time, bool, error) {
	v := strings.TrimSpace(val)
	if v == "" {
		return time.Time{}, false, fmt.Errorf("empty iCalendar time")
	}
	if isICalDate(v, params) && len(v) >= 8 {
		isoDate := v[0:4] + "-" + v[4:6] + "-" + v[6:8]
		parsed, err := core.ParseHuman(isoDate, defaultLoc)
		if err != nil {
			return time.Time{}, true, err
		}
		if defaultLoc != nil {
			return parsed.In(defaultLoc), true, nil
		}
		return parsed, true, nil
	}
	if strings.HasSuffix(v, "Z") || strings.HasSuffix(v, "z") {
		t, err := time.Parse("20060102T150405Z", strings.ToUpper(v))
		if err != nil {
			return time.Time{}, false, err
		}
		return t.UTC(), false, nil
	}
	loc := resolveICalLocation(params["TZID"], defaultLoc)
	t, err := time.ParseInLocation("20060102T150405", v, loc)
	if err != nil {
		return time.Time{}, false, err
	}
	return t, false, nil
}

func isICalDate(value string, params map[string]string) bool {
	return strings.EqualFold(params["VALUE"], "DATE") || (len(value) == 8 && !strings.Contains(value, "T"))
}

func resolveICalLocation(tzid string, fallback *time.Location) *time.Location {
	if loc, ok := knownICalLocation(tzid); ok {
		return loc
	}
	if fallback != nil {
		return fallback
	}
	return time.Local
}

func knownICalLocation(tzid string) (*time.Location, bool) {
	cleaned := strings.TrimSpace(tzid)
	if mapped, ok := wire.WindowsToIANA[cleaned]; ok {
		cleaned = mapped
	}
	if cleaned == "" || strings.EqualFold(cleaned, "Local") {
		return nil, false
	}
	loc, err := time.LoadLocation(cleaned)
	return loc, err == nil
}

func (ev *icalVEvent) noteUnknownZone(prop icalProp) {
	if !slices.Contains([]string{"DTSTART", "DTEND", "RECURRENCE-ID", "RDATE", "EXDATE"}, prop.Name) {
		return
	}
	tzid := strings.TrimSpace(prop.Params["TZID"])
	value := strings.ToUpper(strings.TrimSpace(prop.Value))
	if tzid == "" || isICalDate(value, prop.Params) || strings.HasSuffix(value, "Z") || slices.Contains(ev.UnknownZones, tzid) {
		return
	}
	if _, known := knownICalLocation(tzid); !known {
		ev.UnknownZones = append(ev.UnknownZones, tzid)
	}
}

func parseICalDuration(raw string) (time.Duration, bool) {
	s := strings.TrimSpace(strings.ToUpper(raw))
	if s == "" {
		return 0, false
	}
	sign := time.Duration(1)
	if strings.HasPrefix(s, "-") {
		sign = -1
		s = s[1:]
	} else if strings.HasPrefix(s, "+") {
		s = s[1:]
	}
	if !strings.HasPrefix(s, "P") {
		return 0, false
	}
	s = s[1:]
	var total time.Duration
	inTime := false
	numStart := 0
	for i := 0; i < len(s); i++ {
		if s[i] == 'T' {
			inTime = true
			numStart = i + 1
			continue
		}
		if s[i] >= '0' && s[i] <= '9' {
			continue
		}
		val, err := strconv.Atoi(s[numStart:i])
		if err != nil {
			return 0, false
		}
		numStart = i + 1
		switch s[i] {
		case 'W':
			total += time.Duration(val) * 7 * 24 * time.Hour
		case 'D':
			total += time.Duration(val) * 24 * time.Hour
		case 'H':
			if !inTime {
				return 0, false
			}
			total += time.Duration(val) * time.Hour
		case 'M':
			if !inTime {
				return 0, false
			}
			total += time.Duration(val) * time.Minute
		case 'S':
			if !inTime {
				return 0, false
			}
			total += time.Duration(val) * time.Second
		default:
			return 0, false
		}
	}
	return sign * total, true
}

func parseVEvents(rawICS string, loc *time.Location) []icalVEvent {
	lines := unfoldICal(rawICS)
	var events []icalVEvent
	var cur *icalVEvent
	var durationRaw string
	depth := 0

	for _, line := range lines {
		prop, ok := parseICalLine(line)
		if !ok {
			continue
		}
		switch prop.Name {
		case "BEGIN":
			if strings.EqualFold(prop.Value, "VEVENT") && depth == 0 {
				cur = &icalVEvent{Status: "CONFIRMED", Transp: "OPAQUE"}
				durationRaw = ""
			}
			if cur != nil {
				depth++
			}
			continue
		case "END":
			if cur != nil {
				depth--
				if depth == 0 && strings.EqualFold(prop.Value, "VEVENT") {
					finalizeVEvent(cur, durationRaw)
					events = append(events, *cur)
					cur = nil
				}
			}
			continue
		}
		if cur != nil && depth == 1 {
			applyVEventProp(cur, prop, loc, &durationRaw)
			cur.noteUnknownZone(prop)
		}
	}
	return events
}

func finalizeVEvent(ev *icalVEvent, durationRaw string) {
	if !ev.HasEnd && !ev.Start.IsZero() {
		if dur, ok := parseICalDuration(durationRaw); ok {
			ev.End = ev.Start.Add(dur)
		} else if ev.AllDay {
			ev.End = ev.Start.AddDate(0, 0, 1)
		} else {
			ev.End = ev.Start
		}
	}
}

func applyVEventProp(ev *icalVEvent, prop icalProp, loc *time.Location, durationRaw *string) {
	switch prop.Name {
	case "UID":
		ev.UID = strings.TrimSpace(prop.Value)
	case "SUMMARY":
		ev.Summary = unescapeICalText(prop.Value)
	case "DESCRIPTION":
		ev.Description = unescapeICalText(prop.Value)
	case "LOCATION":
		ev.Location = unescapeICalText(prop.Value)
	case "URL":
		ev.URL = strings.TrimSpace(prop.Value)
	case "CONFERENCE":
		ev.Conference = strings.TrimSpace(prop.Value)
	case "STATUS":
		ev.Status = strings.ToUpper(strings.TrimSpace(prop.Value))
	case "TRANSP":
		ev.Transp = strings.ToUpper(strings.TrimSpace(prop.Value))
	case "CLASS":
		ev.Class = strings.ToUpper(strings.TrimSpace(prop.Value))
	case "SEQUENCE":
		ev.Sequence, _ = strconv.Atoi(strings.TrimSpace(prop.Value))
	case "RRULE":
		ev.RRule = strings.TrimSpace(prop.Value)
	case "DURATION":
		*durationRaw = prop.Value
	case "DTSTART":
		if t, allDay, err := parseICalTime(prop.Value, prop.Params, loc); err == nil {
			ev.StartLocal = t
			ev.Start = t.UTC()
			ev.AllDay = allDay
		}
	case "DTEND":
		if t, _, err := parseICalTime(prop.Value, prop.Params, loc); err == nil {
			ev.End = t.UTC()
			ev.HasEnd = true
		}
	case "LAST-MODIFIED":
		if t, _, err := parseICalTime(prop.Value, prop.Params, loc); err == nil {
			ev.ModifiedAt = t.UTC()
		}
	case "DTSTAMP":
		if ev.ModifiedAt.IsZero() {
			if t, _, err := parseICalTime(prop.Value, prop.Params, loc); err == nil {
				ev.ModifiedAt = t.UTC()
			}
		}
	case "RECURRENCE-ID":
		if t, _, err := parseICalTime(prop.Value, prop.Params, loc); err == nil {
			u := t.UTC()
			ev.RecurrenceID = &u
		}
	case "RDATE":
		ev.RDates = append(ev.RDates, parseRDates(prop, loc)...)
	case "EXDATE":
		for _, part := range strings.Split(prop.Value, ",") {
			if t, _, err := parseICalTime(part, prop.Params, loc); err == nil {
				ev.ExDates = append(ev.ExDates, t.UTC())
			}
		}
	case "ORGANIZER":
		actor := parseICalActor(prop)
		ev.Organizer = &actor
	case "ATTENDEE":
		ev.Attendees = append(ev.Attendees, parseICalActor(prop))
	}
}

func parseICalActor(prop icalProp) icalActor {
	raw := strings.TrimSpace(prop.Value)
	if len(raw) >= 7 && strings.EqualFold(raw[:7], "mailto:") {
		raw = raw[7:]
	}
	mail := strings.ToLower(strings.TrimSpace(raw))
	name := strings.TrimSpace(unescapeICalText(prop.Params["CN"]))
	return icalActor{
		Mail:   mail,
		Name:   cmp.Or(name, mail),
		Role:   strings.ToUpper(strings.TrimSpace(prop.Params["ROLE"])),
		Part:   strings.ToUpper(strings.TrimSpace(prop.Params["PARTSTAT"])),
		CUType: strings.ToUpper(strings.TrimSpace(prop.Params["CUTYPE"])),
	}
}

func buildVCalendar(
	fields core.CalendarFields,
	uid string,
	ownerEmail string,
	now time.Time,
	loc *time.Location,
	isMeeting bool,
	tr *core.Translator,
) (string, error) {
	subject := strings.TrimSpace(textOf(fields.Subject))
	startText := strings.TrimSpace(textOf(fields.Start))
	endText := strings.TrimSpace(textOf(fields.End))
	if subject == "" || startText == "" || endText == "" {
		return "", &core.ConnectorError{Code: core.CodeExternal, Reason: tr.M("msg.caldav.fields_required")}
	}
	if !isMeeting {
		subject = core.BlockSubject(subject)
	}
	allDay := isSet(fields.AllDay)
	startLine, err := formatICalDateProp("DTSTART", startText, allDay, loc)
	if err != nil {
		return "", &core.ConnectorError{Code: core.CodeExternal, Reason: err.Error()}
	}
	endLine, err := formatICalDateProp("DTEND", endText, allDay, loc)
	if err != nil {
		return "", &core.ConnectorError{Code: core.CodeExternal, Reason: err.Error()}
	}
	transp := "OPAQUE"
	if strings.EqualFold(strings.TrimSpace(textOf(fields.ShownAs)), "free") {
		transp = "TRANSPARENT"
	}

	lines := []string{
		"BEGIN:VCALENDAR",
		"VERSION:2.0",
		"PRODID:-//Visum//CalDAV//EN",
		"BEGIN:VEVENT",
		"UID:" + uid,
		"DTSTAMP:" + now.UTC().Format("20060102T150405Z"),
		"SUMMARY:" + escapeICalText(subject),
		startLine,
		endLine,
		"TRANSP:" + transp,
		"SEQUENCE:0",
	}
	if isSet(fields.Private) {
		lines = append(lines, "CLASS:PRIVATE")
	}
	if desc := textOf(fields.Body); desc != "" {
		lines = append(lines, "DESCRIPTION:"+escapeICalText(desc))
	}
	if locText := textOf(fields.Location); locText != "" {
		lines = append(lines, "LOCATION:"+escapeICalText(locText))
	}
	if isMeeting {
		if ownerEmail != "" {
			lines = append(lines, "ORGANIZER:mailto:"+ownerEmail)
		}
		for _, inv := range fields.Invitees {
			addr := strings.ToLower(strings.TrimSpace(inv.Address))
			if addr == "" || !strings.Contains(addr, "@") {
				continue
			}
			role := "REQ-PARTICIPANT"
			if inv.Role == core.InviteeOptional {
				role = "OPT-PARTICIPANT"
			}
			lines = append(lines, fmt.Sprintf("ATTENDEE;ROLE=%s;PARTSTAT=NEEDS-ACTION:mailto:%s", role, addr))
		}
	}
	lines = append(lines, "END:VEVENT", "END:VCALENDAR")
	return joinICalLines(lines), nil
}

func formatICalDateProp(propName, isoUTC string, allDay bool, loc *time.Location) (string, error) {
	parsed, err := core.ParseUTC(isoUTC)
	if err != nil {
		return "", err
	}
	if allDay {
		localDate := strings.ReplaceAll(core.LocalISO(parsed, loc)[:10], "-", "")
		return propName + ";VALUE=DATE:" + localDate, nil
	}
	return propName + ":" + parsed.UTC().Format("20060102T150405Z"), nil
}
