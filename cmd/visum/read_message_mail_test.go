package main

import (
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

func TestMessageShowMailFields(t *testing.T) {
	tr, err := core.NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	native := nativeRead{rt: runtimeConfig{tr: tr}}
	shown := func(mail *core.SourceMailFacts) string {
		text, err := core.EncodeJSON(messageShowValue(store.MessageShowResult{Mail: mail}, store.MessageNotes{}, nil, native), false)
		if err != nil {
			t.Fatal(err)
		}
		return strings.Join(strings.Fields(text), "")
	}
	if got := shown(nil); strings.Contains(got, "mail_fields") {
		t.Errorf("a mail stored without its typed fields: %s", got)
	}
	mail := core.SourceMailFacts{Kind: "ordinary", AutoSubmitted: "auto_generated", Precedence: "absent",
		ListID: "news.example.com", Unsubscribe: "none", Importance: "absent", DMARC: "pass", NotificationReason: "absent",
		Addresses: []core.SourceRecipient{{Name: "Desk", Mail: "desk@example.com", Role: "reply_to"}}}
	got := shown(&mail)
	for _, want := range []string{`"list_id":"news.example.com"`, `"auto_submitted":"auto_generated"`,
		`"role":"reply_to"`} {
		if !strings.Contains(got, want) {
			t.Errorf("trusted: %s missing in %s", want, got)
		}
	}
	if strings.Contains(got, `"ignored"`) {
		t.Errorf("nothing is ignored with a pass: %s", got)
	}
	mail.DMARC = "fail"
	got = shown(&mail)
	for _, want := range []string{`"list_id":null`, `"auto_submitted":"absent"`,
		`"ignored":["auto_submitted","list_id"]`, `"role":"reply_to"`} {
		if !strings.Contains(got, want) {
			t.Errorf("ignored: %s missing in %s", want, got)
		}
	}
}

func TestMessageShowRecipientNoteTranslations(t *testing.T) {
	for _, lang := range []string{"en", "fr"} {
		t.Run(lang, func(t *testing.T) {
			tr, err := core.NewTranslator(lang)
			if err != nil {
				t.Fatal(err)
			}
			native := nativeRead{rt: runtimeConfig{tr: tr}}
			text, err := core.EncodeJSON(recipientsValue(&store.MessageRecipients{}, native), false)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(text, "19/10/2026") || strings.Contains(text, "Graph") {
				t.Errorf("stale or provider-specific note: %s", text)
			}
			if !strings.Contains(text, "message show --fresh") {
				t.Errorf("missing source reread guidance: %s", text)
			}
		})
	}
}
