package wire

import "testing"

func TestExtractICal(t *testing.T) {
	for _, tc := range []struct {
		name, ics, wantUID, wantType string
	}{
		{"empty", "", "", ""},
		{"request", "BEGIN:VCALENDAR\r\nMETHOD:REQUEST\r\nBEGIN:VEVENT\r\nUID:abc-1\r\nEND:VEVENT\r\nEND:VCALENDAR", "abc-1", "request"},
		{"cancel", "METHOD:CANCEL\nBEGIN:VEVENT\nUID:abc-2\nEND:VEVENT", "abc-2", "cancel"},
		{"ignored method", "METHOD:PUBLISH\nBEGIN:VEVENT\nUID:abc-3\nEND:VEVENT", "abc-3", ""},
		{"folded uid crlf space", "METHOD:REQUEST\r\nBEGIN:VEVENT\r\nUID:abc-\r\n 4\r\nEND:VEVENT", "abc-4", "request"},
		{"folded uid lf tab", "BEGIN:VEVENT\nUID:abc-\n\t5\nEND:VEVENT", "abc-5", ""},
		{"alarm uid ignored", "BEGIN:VEVENT\nBEGIN:VALARM\nUID:alarm-1\nEND:VALARM\nUID:event-1\nEND:VEVENT", "event-1", ""},
		{"uid with parameters", "BEGIN:VEVENT\nUID;VALUE=TEXT:abc-6\nEND:VEVENT", "abc-6", ""},
		{"uid outside event ignored", "UID:outside\nMETHOD:REQUEST", "", "request"},
		{"mixed line endings", "METHOD:CANCEL\rBEGIN:VEVENT\nUID:abc-7\r\nEND:VEVENT\r", "abc-7", "cancel"},
		{"first uid and method win", "METHOD:REQUEST\nMETHOD:CANCEL\nBEGIN:VEVENT\nUID:first\nUID:second\nEND:VEVENT", "first", "request"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			uid, meetingType := ExtractICal(tc.ics)
			if uid != tc.wantUID || meetingType != tc.wantType {
				t.Errorf("ExtractICal() = (%q, %q), want (%q, %q)", uid, meetingType, tc.wantUID, tc.wantType)
			}
		})
	}
}
