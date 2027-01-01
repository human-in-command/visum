package gmail

import (
	"encoding/base64"
	"testing"
)

func charsetPart(mimeType, charset, raw string) gmailPart {
	return gmailPart{
		MimeType: mimeType,
		Headers:  []gmailHeader{{Name: "Content-Type", Value: mimeType + "; charset=" + charset}},
		Body:     &gmailBody{Data: base64.RawURLEncoding.EncodeToString([]byte(raw))},
	}
}

func TestPartTextReadsValidUTF8WhateverTheHeaderSays(t *testing.T) {
	cases := []struct {
		name, charset, raw, want string
	}{
		{"UTF-8 announced Latin-1", "iso-8859-1", "Réunion décalée", "Réunion décalée"},
		{"Latin-1 announced Latin-1", "iso-8859-1", "Caf\xe9", "Café"},
		{"UTF-8 announced windows-1251", "windows-1251", "Привет", "Привет"},
		{"ASCII", "iso-8859-1", "See you at 10", "See you at 10"},
	}
	for _, c := range cases {
		part := charsetPart("text/plain", c.charset, c.raw)
		got, err := decodePartText(&part, nil)
		if err != nil || got != c.want {
			t.Errorf("%s: got %q (%v), want %q", c.name, got, err, c.want)
		}
	}
}

func TestInvitationInUTF8AnnouncedLatin1(t *testing.T) {
	calendar := charsetPart("text/calendar", "iso-8859-1",
		"BEGIN:VCALENDAR\r\nMETHOD:REQUEST\r\nBEGIN:VEVENT\r\nUID:réunion-1@example.test\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n")
	if uid, _ := inlineICal(&calendar); uid != "réunion-1@example.test" {
		t.Errorf("uid = %q", uid)
	}
}
