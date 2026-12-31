package core

import (
	"strings"
	"testing"
)

func TestStoredStateWords(t *testing.T) {
	for stored, want := range map[string]string{
		"ouvert": "open", "clos": "closed", "attente_tiers": "waiting_third_party", //nolint:misspell // stored
		"attente_titulaire": "waiting_owner", "abandonne": "abandoned", "autrui": "other_party", //nolint:misspell // stored
		"titulaire": "owner", "assistant": "assistant", "chat_1a1": "one_on_one_chat", //nolint:misspell // stored
	} {
		if got := StateWord(stored); got != want {
			t.Errorf("StateWord(%q) = %q, want %q", stored, got, want)
		}
	}
	for column, want := range map[string]string{
		"rattachement": "linking", "retiree": "removed", "source": "source", //nolint:misspell // stored
		"ouverture": "opening", "statut": "status", "valide_au": "valid_to", //nolint:misspell // stored
	} {
		if got := FieldWord(column); got != want {
			t.Errorf("FieldWord(%q) = %q, want %q", column, got, want)
		}
	}
}

func TestStoredReasonWords(t *testing.T) {
	for _, c := range []struct{ got, want string }{
		{CaseStateReason(true, "ouverture"), "opening"},                                          //nolint:misspell // stored
		{CaseStateReason(false, "ouverture"), "ouverture"},                                       //nolint:misspell // typed
		{CaseStateReason(true, "clos"), "clos"},                                                  //nolint:misspell // typed
		{MessageStateReason(true, "nouveau", "code", "collecte"), "collect"},                     //nolint:misspell // stored
		{MessageStateReason(true, "nouveau", "code", "collecte (agenda)"), "collect (calendar)"}, //nolint:misspell // stored
		{MessageStateReason(false, "nouveau", "code", "collecte"), "collecte"},                   //nolint:misspell // typed
		{MessageStateReason(true, "nouveau", "titulaire", "collecte"), "collecte"},               //nolint:misspell // typed
		{MessageStateReason(true, "clos", "code", "collecte"), "collecte"},                       //nolint:misspell // typed
		{SendReason(7), "send #7"},
	} {
		if c.got != c.want {
			t.Errorf("got %q, want %q", c.got, c.want)
		}
	}
	got := RuleAttachmentWords("moments: reply; topic: chat_1a1; conversation_type: chat_1a1, chat_groupe")
	if want := "moments: reply; topic: chat_1a1; conversation_type: one_on_one_chat, group_chat"; got != want {
		t.Errorf("RuleAttachmentWords = %q, want %q", got, want)
	}
}

func TestStoredSendReason(t *testing.T) {
	if id, ok := StoredSendReason("envoi #12"); !ok || id != 12 {
		t.Errorf("envoi #12: %d, %v", id, ok)
	}
	for _, typed := range []string{"envoi #12 done", "see envoi #12", "envoi #", "send #12", ""} {
		if _, ok := StoredSendReason(typed); ok {
			t.Errorf("%q read as a send reason", typed)
		}
	}
}

func TestStyleHistoryWordLeavesTypedColumns(t *testing.T) {
	word := func(column, value string) string { return *StyleHistoryWord(column, &value) }
	if got := word("tutoiement", "vous"); got != "formal_address" { //nolint:misspell // stored
		t.Errorf("tutoiement = %q", got)
	}
	for _, column := range []string{"ouverture", "cloture", "notes", "langue"} { //nolint:misspell // stored columns
		if got := word(column, "clos"); got != "clos" { //nolint:misspell // typed
			t.Errorf("%s = %q, a typed word was translated", column, got)
		}
	}
}

func TestStyleExplanationNamesTheCodesAndKeepsTypedWords(t *testing.T) {
	typed := "vous, clos"                                                           //nolint:misspell // typed
	line := StyleLine{ID: 4, Status: StyleStatusValidated, ChannelType: "chat_1a1", //nolint:misspell // stored
		AddressForm: "vous", Register: "formel", Opening: &typed, Examples: []string{"ouverture"}} //nolint:misspell // stored and typed
	tr, err := NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(ResolveStyle([]StyleLine{line}, StyleContext{ChannelType: "chat_1a1"}, tr).Explanation, "\n") //nolint:misspell // stored
	for _, want := range []string{
		"one_on_one_chat channels, valid]", "address_form=formal_address", "register=formal",
		"opening=vous, clos, examples=1 example(s)", "field closing: no line provides it",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %q", want, got)
		}
	}
}
