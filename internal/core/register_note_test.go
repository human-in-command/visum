package core

import "testing"

func autoMode() SendMode {
	topic := int64(4)
	rule := int64(7)
	return SendMode{Send: SendAuto, Mark: MarkNinja, RuleID: &rule, TopicID: &topic}
}

func TestRegisterMessageModeKeepsAnAutomaticModeForAWaitingMessage(t *testing.T) {
	sender := "autrui"
	got := RegisterMessageMode(autoMode(), "chat_1a1", MessageForAuto{ID: 1, Status: "a_repondre", Sender: &sender}, false)
	if got.Send != SendAuto || got.OnOwnerAgreement != "" {
		t.Fatalf("an open message somebody waits on keeps its automatic mode: %+v", got)
	}
}

func TestRegisterMessageModeFallsBackToAProposal(t *testing.T) {
	owner := "titulaire"
	someone := "autrui"
	noTopic := autoMode()
	noTopic.WithoutTopic = true
	cases := map[string]struct {
		mode     SendMode
		msg      MessageForAuto
		answered bool
	}{
		"own message":      {autoMode(), MessageForAuto{ID: 1, Status: "a_repondre", Sender: &someone, FromOwner: true}, false},
		"owner sender":     {autoMode(), MessageForAuto{ID: 1, Status: "a_repondre", Sender: &owner}, false},
		"closed message":   {autoMode(), MessageForAuto{ID: 1, Status: "clos", Sender: &someone}, false},
		"already answered": {autoMode(), MessageForAuto{ID: 1, Status: "a_repondre", Sender: &someone}, true},
		"no topic":         {noTopic, MessageForAuto{ID: 1, Status: "a_repondre", Sender: &someone}, false},
	}
	for name, c := range cases {
		got := RegisterMessageMode(c.mode, "chat_1a1", c.msg, c.answered)
		if got.Send != SendProposal || got.OnOwnerAgreement == "" {
			t.Errorf("%s: must fall back to a proposal with a reason, got %+v", name, got)
		}
	}
}

func TestRegisterMessageModeNeverLoosensAMode(t *testing.T) {
	someone := "autrui"
	for _, send := range []string{SendNever, SendProposal} {
		got := RegisterMessageMode(SendMode{Send: send, Mark: MarkNinja}, "chat_1a1",
			MessageForAuto{ID: 1, Status: "a_repondre", Sender: &someone}, false)
		if got.Send != send {
			t.Errorf("a %q mode must stay %q, got %q", send, send, got.Send)
		}
	}
}

func TestRegisterMessageModeForcesTheMarkInTheNotesChat(t *testing.T) {
	text := "sent by the assistant"
	mode := SendMode{Send: SendProposal, Mark: MarkNinja, MarkedText: &text}
	got := RegisterMessageMode(mode, ChannelNotes, MessageForAuto{ID: 1}, false)
	if got.Mark != MarkMarquee || got.MarkedText != nil {
		t.Fatalf("the notes chat always carries the mark: %+v", got)
	}
	other := RegisterMessageMode(mode, "chat_1a1", MessageForAuto{ID: 1}, false)
	if other.Mark != MarkNinja {
		t.Fatalf("another chat keeps its mark: %+v", other)
	}
}

func TestRegisterNoteTextIsStrippedLikePython(t *testing.T) {
	if got := RegisterNoteText(" \u3000 \r\n"); got != nil {
		t.Fatalf("a blank text, Unicode spaces included, is no text: %q", *got)
	}
	got := RegisterNoteText("  Reply.\r\n ")
	if got == nil || *got != "Reply." {
		t.Fatalf("outer blanks are stripped: %v", got)
	}
}

func TestRegisterNoteOptionsReadLikePythonJSON(t *testing.T) {
	if got, err := RegisterNoteOptions(nil); err != nil || got != nil {
		t.Fatalf("no option is stored as none: %v %v", got, err)
	}
	got, err := RegisterNoteOptions([]string{"café", `say "hi"`})
	if err != nil || got == nil || *got != `["café", "say \"hi\""]` {
		t.Fatalf("options are stored as json.dumps(ensure_ascii=False): %v %v", got, err)
	}
}

func TestRegisterRecipients(t *testing.T) {
	if got := RegisterRecipients([]string{"A", "B"}, "Author"); got != "A, B" {
		t.Fatalf("names are joined: %q", got)
	}
	if got := RegisterRecipients(nil, "Author"); got != "Author" {
		t.Fatalf("nobody identified falls back to the author: %q", got)
	}
}
