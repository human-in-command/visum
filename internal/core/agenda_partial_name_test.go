package core

import "testing"

func TestNamesInFull(t *testing.T) {
	names := []string{"Zoé de la Tour", "Zouzou", "Marie Untel"}
	for ref, want := range map[string]bool{
		"12": true, "zoe@larkspur.example": true, "zoe-tour": true,
		"Zoé de la Tour": true, "zoe tour": true, "TOUR Zoé": true, "zouzou": true, "Untel Marie": true,
		"Zoé": false, "Tour": false, "Marie": false, "Zoé Untel": false, "Zoé Marie Untel": false, "": false,
	} {
		if got := NamesInFull(ref, "zoe-tour", names); got != want {
			t.Errorf("NamesInFull(%q) = %v, want %v", ref, got, want)
		}
	}
}

func TestOnlyAnAutomaticModeIsHeldForAPartialName(t *testing.T) {
	id := int64(3)
	partial := []MailRecipientDetail{{PersonID: &id, Name: "Zoé Untel"}}
	for send, want := range map[string]string{SendAuto: SendProposal, SendProposal: SendProposal, SendNever: SendNever} {
		if got := HoldPartialInvitees(SendMode{Send: send}, partial, translatorOrEnglish(nil)).Send; got != want {
			t.Errorf("send %q with a partial name = %q, want %q", send, got, want)
		}
	}
	if got := HoldPartialInvitees(SendMode{Send: SendAuto}, nil, translatorOrEnglish(nil)).Send; got != SendAuto {
		t.Errorf("full names keep the mode, got %q", got)
	}
}
