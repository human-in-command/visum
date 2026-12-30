package core

import (
	"errors"
	"strings"
	"testing"
)

func TestAcceptedWriteNotRecordedExitsFour(t *testing.T) {
	cause := errors.New("database is locked")
	for _, lang := range []string{LangEnglish, "fr"} {
		tr, err := NewTranslator(lang)
		if err != nil {
			t.Fatal(err)
		}
		for want, got := range map[string]error{
			"#77":     DeliveredNotRecorded(77, cause, tr),
			"draft-1": MailDraftNotRecorded(9, "draft-1", cause, tr),
			"PF-9":    MailDraftNotRecorded(9, "draft-1", cause, tr),
		} {
			var failure *ConnectorError
			if !errors.As(got, &failure) || failure.Exit() != ExitExternal || failure.Code != CodeWriteUncertain {
				t.Fatalf("%s: %#v", lang, got)
			}
			if !strings.Contains(got.Error(), want) || !strings.Contains(got.Error(), cause.Error()) ||
				strings.ContainsAny(got.Error(), "{}") {
				t.Errorf("%s: %q must name %s", lang, got, want)
			}
		}
	}
}

func TestDeliveryMayBeInFlight(t *testing.T) {
	const now = "2026-02-01T08:02:00Z"
	for reservedAt, want := range map[string]bool{
		"2026-02-01T08:02:00Z": true,
		"2026-02-01T08:00:01Z": true,
		"2026-02-01T08:00:00Z": false,
		"2026-02-01T08:02:30Z": true,
		"2026-02-01T09:02:00Z": false,
		"":                     false,
		"unreadable":           false,
	} {
		if got := DeliveryMayBeInFlight(reservedAt, now); got != want {
			t.Errorf("%q: %v, want %v", reservedAt, got, want)
		}
	}
	if DeliveryMayBeInFlight(now, "unreadable") {
		t.Error("an unreadable present blocks nothing")
	}
}
