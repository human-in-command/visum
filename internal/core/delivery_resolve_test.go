package core

import (
	"errors"
	"testing"
)

func TestIsUncertainDelivery(t *testing.T) {
	if !IsUncertainDelivery(false, false, false) {
		t.Fatal("a real send with no reference and no status is an uncertain reservation")
	}
	for name, c := range map[string][3]bool{
		"simulated":     {true, false, false},
		"has reference": {false, true, false},
		"has status":    {false, false, true},
		"completed":     {false, true, true},
	} {
		if IsUncertainDelivery(c[0], c[1], c[2]) {
			t.Errorf("%s is not an uncertain reservation", name)
		}
	}
}

func TestDeliveryNotUncertainIsAStateConflict(t *testing.T) {
	err := DeliveryNotUncertain(7, approvalTestTranslator(t))
	var app *AppError
	if !errors.As(err, &app) || app.Code != "etat_conflit" || ExitCode(app.Code) != 6 { //nolint:misspell // internal error code
		t.Fatalf("a settled or unknown send is a state conflict (exit 6): %v", err)
	}
}

func TestConfirmedSentReference(t *testing.T) {
	if got := ConfirmedSentReference(""); got != ManualSentReference {
		t.Fatalf("no reference given keeps the manual one: %q", got)
	}
	if got := ConfirmedSentReference("ref-1"); got != "ref-1" {
		t.Fatalf("the reference given is kept: %q", got)
	}
}

func TestChangesMessageStateIsForMessagesAndMailsOnly(t *testing.T) {
	for _, kind := range []string{"message", "mail"} {
		if !ChangesMessageState(kind) {
			t.Errorf("a %s send settles its proposal and message", kind)
		}
	}
	for _, kind := range []string{"reaction", "agenda", ""} {
		if ChangesMessageState(kind) {
			t.Errorf("a %q send settles neither a proposal nor a message", kind)
		}
	}
}

func TestSendProposalIDsKeepsTheOwnFirstAndSkipsLaterOnes(t *testing.T) {
	proposals := []ProposalRecord{
		{ID: 3, MessageID: 9, CreatedAt: "2026-10-20T08:00:00Z"},
		{ID: 4, MessageID: 9, CreatedAt: "2026-10-20T08:30:00Z"},
		{ID: 5, MessageID: 9, CreatedAt: "2026-10-20T10:30:00Z"}, // created after the send: it does not belong to it
		{ID: 6, MessageID: 8, CreatedAt: "2026-10-20T08:00:00Z"}, // another message
	}
	got, err := SendProposalIDs(4, 9, proposals, "2026-10-20T09:00:00Z")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0] != 4 || got[1] != 3 {
		t.Fatalf("the send's own proposal first, then the earlier ones of the same message: %v", got)
	}
	none, err := SendProposalIDs(0, 9, nil, "2026-10-20T09:00:00Z")
	if err != nil || len(none) != 0 {
		t.Fatalf("no proposal at all covers nothing: %v %v", none, err)
	}
	if _, err := SendProposalIDs(0, 9, []ProposalRecord{{ID: 3, MessageID: 9, CreatedAt: "x"}}, "2026-10-20T09:00:00Z"); err == nil {
		t.Fatal("an unreadable creation instant is an error, never a guess")
	}
}
