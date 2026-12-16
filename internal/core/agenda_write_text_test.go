package core

import (
	"errors"
	"strings"
	"testing"
)

// TestCanonicalCalendarText holds the texts, the seals and the keys `assistant/noyau/agenda.py` gives to the same
// writes, and reads each text back.
func TestCanonicalCalendarText(t *testing.T) {
	ida, bob := CalendarInvitee{"ida@example.com", InviteeRequired}, CalendarInvitee{"bob@example.com", InviteeRequired}
	zoe := CalendarInvitee{"zoe@example.org", InviteeOptional}
	for _, c := range []struct {
		name            string
		write           CalendarWrite
		text, seal, key string
	}{
		{"accept", CalendarWrite{Operation: CalendarReply, EventRef: "evt-1", Answer: CalendarAnswerAccept, Comment: " See you\x1f", SendAnswer: true},
			`agenda:{"commentaire":"See you","envoyer_reponse":true,"evenement":"evt-1","operation":"repondre","reponse":"accepter"}`, //nolint:misspell // test data in the words the code stores
			"e27285c4e1937e6f3a882fe67831a13c6d57f5461889006b8b885c84ae744f93", "repondre:evt-1"},
		{"decline in silence", CalendarWrite{Operation: CalendarReply, EventRef: "evt-1", Answer: CalendarAnswerDecline},
			`agenda:{"commentaire":"","envoyer_reponse":false,"evenement":"evt-1","operation":"repondre","reponse":"decliner"}`, //nolint:misspell // test data in the words the code stores
			"2f96932be0b6b6e4157b1b373c4d349a45697860d496078cdc86955665db0c3c", "repondre:evt-1"},
		{"tentative, every escape", CalendarWrite{Operation: CalendarReply, EventRef: "evt-1", Answer: CalendarAnswerTentative, SendAnswer: true,
			Comment: "\"a\"\\ b\n\r\t\f\b\x01\x1f.\x7f\u2028 <&> \u00e9\U0001f916"},
			"agenda:{\"commentaire\":\"\\\"a\\\"\\\\ b\\n\\r\\t\\f\\b\\u0001\\u001f.\x7f\u2028 <&> \u00e9\U0001f916\",\"envoyer_reponse\":true,\"evenement\":\"evt-1\",\"operation\":\"repondre\",\"reponse\":\"provisoire\"}", //nolint:misspell // test data in the words the code stores
			"80fe7cbacc46cbc21871b307ac2b8882d27a073894c5966235263e79d9fc8d28", "repondre:evt-1"},
		{"block", CalendarWrite{Operation: CalendarCreate, Fields: CalendarFields{Subject: strPtr("[Bloc assistant] Focus"),
			Start: strPtr("2026-11-06T13:00:00Z"), End: strPtr("2026-11-06T14:00:00Z"), ShownAs: strPtr("busy")}},
			`agenda:{"champs":{"debut":"2026-11-06T13:00:00Z","fin":"2026-11-06T14:00:00Z","montre_comme":"busy","sujet":"[Bloc assistant] Focus"},"evenement":null,"operation":"creer"}`,
			"1b87e342994009746db9ea585b3facbe260059be5baa49a236ea07a83406c547", "creer:1b87e342994009746db9ea58"},
		{"every field", CalendarWrite{Operation: CalendarCreate, Fields: CalendarFields{Subject: strPtr("S"), Start: strPtr("2026-11-06T13:00:00Z"), End: strPtr("2026-11-06T14:00:00Z"),
			Body: strPtr("B"), Location: strPtr("L"), ShownAs: strPtr("free"), Calendar: strPtr("cal-1"), AllDay: boolPtr(true), Private: boolPtr(true)}},
			`agenda:{"champs":{"agenda":"cal-1","corps":"B","debut":"2026-11-06T13:00:00Z","fin":"2026-11-06T14:00:00Z","journee":true,"lieu":"L","montre_comme":"free","prive":true,"sujet":"S"},"evenement":null,"operation":"creer"}`,
			"a8e9c79a699223c9ec6894caac5d6d7ccc28355eda6939070883f39db09d6c11", "creer:a8e9c79a699223c9ec6894ca"},
		{"modify", CalendarWrite{Operation: CalendarModify, EventRef: "evt-1", Fields: CalendarFields{Location: strPtr(""), Private: boolPtr(false)}},
			`agenda:{"champs":{"lieu":"","prive":false},"evenement":"evt-1","operation":"modifier"}`,
			"e1ea71bb5493ee26480e73acc9dc1bd5cdac2c66bdf870299e2e6f72dad99fad", "modifier:evt-1"},
		{"modify nothing", CalendarWrite{Operation: CalendarModify, EventRef: "evt-1"},
			`agenda:{"champs":{},"evenement":"evt-1","operation":"modifier"}`,
			"0fef5591c42a600f23238718dde20be1e831fa77a57c9e6cd55673b2c6b73c4f", "modifier:evt-1"},
		{"delete", CalendarWrite{Operation: CalendarDelete, EventRef: "evt-1"},
			`agenda:{"evenement":"evt-1","operation":"supprimer"}`,
			"71d0303417856fefeea0e1ece1eb02d1913b92c8310093cc1c46ac1645318f01", "supprimer:evt-1"},
		{"meeting", CalendarWrite{Operation: CalendarMeeting, Fields: CalendarFields{Subject: strPtr("Kick-off"), Start: strPtr("2026-11-06T13:00:00Z"),
			End: strPtr("2026-11-06T14:00:00Z"), ShownAs: strPtr("busy"), Teams: boolPtr(true), Invitees: []CalendarInvitee{zoe, ida, bob}}},
			`agenda:{"champs":{"debut":"2026-11-06T13:00:00Z","fin":"2026-11-06T14:00:00Z","invites":[{"adresse":"bob@example.com","role":"requis"},{"adresse":"ida@example.com","role":"requis"},{"adresse":"zoe@example.org","role":"facultatif"}],"montre_comme":"busy","sujet":"Kick-off","teams":true},"evenement":null,"operation":"reunion"}`,
			"ec160575083911f2ffa9659018833c8d9d2f254ef71963ce7d6c4e9b06d9c55c", "reunion:ec160575083911f2ffa96590"},
		{"meeting without a link", CalendarWrite{Operation: CalendarMeeting, Fields: CalendarFields{Subject: strPtr("Kick-off"), Invitees: []CalendarInvitee{ida}}},
			`agenda:{"champs":{"invites":[{"adresse":"ida@example.com","role":"requis"}],"sujet":"Kick-off","teams":false},"evenement":null,"operation":"reunion"}`,
			"c2cb1a03f41aa40c20b95cf1bb6dba6244e07778082f9a9d3c76b29095623564", "reunion:c2cb1a03f41aa40c20b95cf1"},
	} {
		if got, err := CanonicalCalendarText(c.write); err != nil || got != c.text {
			t.Errorf("%s: text %+q, %v\nwant %+q", c.name, got, err, c.text)
		}
		if got, err := SealCalendarWrite(c.write); err != nil || got != c.seal {
			t.Errorf("%s: seal %s, %v, want %s", c.name, got, err, c.seal)
		}
		if got, err := CalendarReservationKey(c.write); err != nil || got != c.key {
			t.Errorf("%s: key %s, %v, want %s", c.name, got, err, c.key)
		}
		read, ok := ReadCalendarText(c.text)
		if again, err := CanonicalCalendarText(read); !ok || err != nil || again != c.text {
			t.Errorf("%s: read back as %+v, %v, %v", c.name, read, ok, err)
		}
	}
}

func TestUnsealableCalendarWrites(t *testing.T) {
	ida := []CalendarInvitee{{"ida@example.com", InviteeRequired}}
	for _, c := range []struct {
		name  string
		write CalendarWrite
		want  error
	}{
		{"nothing filled in", CalendarWrite{}, ErrUnsealable},
		{"unknown operation", CalendarWrite{Operation: "move", EventRef: "e"}, ErrUnsealable},
		{"no answer", CalendarWrite{Operation: CalendarReply, EventRef: "e"}, ErrUnsealable},
		{"unknown answer", CalendarWrite{Operation: CalendarReply, EventRef: "e", Answer: "accept"}, ErrUnsealable},
		{"reply to no event", CalendarWrite{Operation: CalendarReply, Answer: CalendarAnswerAccept}, ErrUnsealable},
		{"modify no event", CalendarWrite{Operation: CalendarModify}, ErrUnsealable},
		{"delete no event", CalendarWrite{Operation: CalendarDelete}, ErrUnsealable},
		{"meeting of nobody", CalendarWrite{Operation: CalendarMeeting}, ErrNoInvitee},
		{"block with an invitee", CalendarWrite{Operation: CalendarCreate, Fields: CalendarFields{Invitees: ida}}, ErrUnsealable},
		{"unknown role", CalendarWrite{Operation: CalendarMeeting, Fields: CalendarFields{Invitees: []CalendarInvitee{{"ida@example.com", "required"}}}}, ErrUnsealable},
		{"subject that is not valid UTF-8", CalendarWrite{Operation: CalendarCreate, Fields: CalendarFields{Subject: strPtr("\xff")}}, ErrUnsealable},
		{"address that is not valid UTF-8", CalendarWrite{Operation: CalendarMeeting, Fields: CalendarFields{Invitees: []CalendarInvitee{{"\xff", InviteeRequired}}}}, ErrUnsealable},
	} {
		if got, err := CanonicalCalendarText(c.write); !errors.Is(err, c.want) || got != "" {
			t.Errorf("%s: text %q, %v", c.name, got, err)
		}
		if got, err := SealCalendarWrite(c.write); !errors.Is(err, c.want) || got != "" {
			t.Errorf("%s: seal %q, %v", c.name, got, err)
		}
		if got, err := CalendarReservationKey(c.write); !errors.Is(err, c.want) || got != "" {
			t.Errorf("%s: key %q, %v", c.name, got, err)
		}
	}
}

func TestReadCalendarTextRefusesAnythingElse(t *testing.T) {
	const good = `agenda:{"evenement":"evt-1","operation":"supprimer"}`
	if _, ok := ReadCalendarText(good); !ok {
		t.Error("a canonical text does not read")
	}
	for _, text := range []string{
		"", "Good evening", "agenda:", "agenda:{}", "agenda:null", strings.TrimPrefix(good, "agenda:"), good + " ", " " + good,
		`agenda:{"evenement": "evt-1", "operation": "supprimer"}`,
		`agenda:{"operation":"supprimer","evenement":"evt-1"}`,
		`agenda:{"evenement":"evt-1","operation":"supprimer","x":1}`,
		`agenda:{"evenement":"evt-0","evenement":"evt-1","operation":"supprimer"}`,
		`agenda:{"EVENEMENT":"evt-1","operation":"supprimer"}`,
		`agenda:{"evenement":"\u0065vt-1","operation":"supprimer"}`,
		`agenda:{"evenement":1,"operation":"supprimer"}`,
	} {
		if write, ok := ReadCalendarText(text); ok {
			t.Errorf("%q reads as %+v", text, write)
		}
	}
}

func TestStoredCalendarOperation(t *testing.T) {
	if StoredCalendarOperation(CalendarMeeting) != CalendarCreate || StoredCalendarOperation(CalendarReply) != CalendarReply {
		t.Error("the stored operation of a calendar write changed")
	}
}
