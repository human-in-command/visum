package wire

import (
	"regexp"
	"strings"
)

var (
	icalFoldRe  = regexp.MustCompile(`\r?\n[ \t]`)
	icalBreakRe = regexp.MustCompile(`\r\n|\n|\r`)
)

// ExtractICal reads the UID and METHOD (REQUEST or CANCEL) of an iCalendar
// VEVENT. A UID inside a VALARM block, or outside any VEVENT, is ignored.
func ExtractICal(ics string) (uid, meetingType string) {
	if ics == "" {
		return "", ""
	}
	unfolded := icalFoldRe.ReplaceAllString(ics, "")
	inEvent, inAlarm := false, false
	for _, rawLine := range icalBreakRe.Split(unfolded, -1) {
		line := strings.TrimSpace(rawLine)
		upper := strings.ToUpper(line)
		switch upper {
		case "BEGIN:VEVENT":
			inEvent, inAlarm = true, false
			continue
		case "END:VEVENT":
			inEvent, inAlarm = false, false
			continue
		case "BEGIN:VALARM":
			inAlarm = inEvent
			continue
		case "END:VALARM":
			inAlarm = false
			continue
		}
		if inAlarm {
			continue
		}
		colon := strings.IndexByte(line, ':')
		if colon < 0 {
			continue
		}
		propPart := line[:colon]
		if semi := strings.IndexByte(propPart, ';'); semi >= 0 {
			propPart = propPart[:semi]
		}
		prop := strings.ToUpper(strings.TrimSpace(propPart))
		val := strings.TrimSpace(line[colon+1:])
		if prop == "METHOD" && meetingType == "" {
			switch strings.ToUpper(val) {
			case "REQUEST":
				meetingType = "request"
			case "CANCEL":
				meetingType = "cancel"
			}
		} else if prop == "UID" && inEvent && uid == "" && val != "" {
			uid = val
		}
	}
	return uid, meetingType
}
