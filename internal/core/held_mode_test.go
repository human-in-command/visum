package core

import (
	"reflect"
	"testing"
)

func TestHeldByPreflight(t *testing.T) {
	mandate := int64(3)
	for _, c := range []struct {
		now, stored, want string
		keeps             bool
	}{
		{SendAuto, `{"envoi":"proposition"}`, SendProposal, false},
		{SendAuto, `{"envoi":"jamais"}`, SendNever, false},
		{SendProposal, `{"envoi":"auto","engagement_mandat_id":3}`, SendProposal, true},
		{SendNever, `{"envoi":"auto","engagement_mandat_id":3}`, SendNever, true},
		{SendAuto, `{"envoi":"auto","engagement_mandat_id":3}`, SendAuto, true},
		{SendAuto, `{"envoi":"auto"}`, SendAuto, false},
		{SendAuto, "", SendAuto, true},
	} {
		got := HeldByPreflight(SendMode{Send: c.now, CommitmentMandateID: &mandate}, c.stored)
		if got.Send != c.want || (got.CommitmentMandateID != nil) != c.keeps {
			t.Errorf("%s held by %q = %s, mandate %v", c.now, c.stored, got.Send, got.CommitmentMandateID)
		}
	}
}

func TestHeldByContextCommitment(t *testing.T) {
	tr, err := NewTranslator(LangEnglish)
	if err != nil {
		t.Fatal(err)
	}
	mandate := int64(3)
	for _, c := range []struct {
		held    string
		covered bool
		keeps   bool
	}{
		{SendProposal, true, true},
		{SendProposal, false, false},
		{SendAuto, true, true},
		{SendNever, true, false},
		{SendNever, false, false},
	} {
		whole := SendMode{Send: c.held}
		if c.covered {
			whole.CommitmentMandateID = &mandate
		}
		got := HeldByContext(SendMode{Send: SendAuto, CommitmentMandateID: &mandate}, whole)
		if got.Send != c.held || (got.CommitmentMandateID != nil) != c.keeps {
			t.Errorf("%s, covered %v: %s, mandate %v", c.held, c.covered, got.Send, got.CommitmentMandateID)
		}
		refused := len(CommitmentRefusals(CommitmentCheck{Commitment: CommitmentYes,
			Mandate: got.CommitmentMandateID != nil, Send: got.Send}, tr)) > 0
		if refused == c.keeps {
			t.Errorf("%s, covered %v: refused %v", c.held, c.covered, refused)
		}
	}
	if got := HeldByContext(SendMode{Send: SendAuto}, SendMode{Send: SendProposal, CommitmentMandateID: &mandate}); got.CommitmentMandateID != nil {
		t.Errorf("a mandate appeared: %v", got.CommitmentMandateID)
	}
}

func TestHeldByPreflightKeepsACoveredCommitment(t *testing.T) {
	mandate := int64(3)
	got := HeldByPreflight(SendMode{Send: SendAuto, CommitmentMandateID: &mandate},
		`{"envoi":"proposition","engagement_mandat_id":3}`)
	if got.Send != SendProposal || got.CommitmentMandateID == nil {
		t.Errorf("%s, mandate %v", got.Send, got.CommitmentMandateID)
	}
}

func TestWithDeclaredTopic(t *testing.T) {
	topic, kind := int64(4), ChannelMail
	rules := []SendRule{{ID: 1, Send: SendNever, TopicID: &topic}}
	ctx := SendContext{ChannelType: &kind}
	if got := WithDeclaredTopic(SendMode{Send: SendAuto}, rules, ctx, nil, MarkNinja); got.Send != SendAuto {
		t.Errorf("no declared topic: %s", got.Send)
	}
	if got := WithDeclaredTopic(SendMode{Send: SendAuto}, rules, ctx, &topic, MarkNinja); got.Send != SendNever {
		t.Errorf("a never on the declared topic: %s", got.Send)
	}
	if got := WithDeclaredTopic(SendMode{Send: SendNever}, nil, ctx, &topic, MarkNinja); got.Send != SendNever {
		t.Errorf("never loosened: %s", got.Send)
	}
}

func TestUnderCalendarRules(t *testing.T) {
	tr, err := NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ mode, aimed, want string }{
		{SendAuto, SendNever, SendProposal},
		{SendAuto, SendProposal, SendProposal},
		{SendAuto, SendAuto, SendAuto},
		{SendProposal, SendNever, SendProposal},
		{SendNever, SendAuto, SendNever},
	} {
		if got := UnderCalendarRules(SendMode{Send: c.mode}, SendMode{Send: c.aimed}, tr); got.Send != c.want {
			t.Errorf("mode %s under calendar rules %s: %s, want %s", c.mode, c.aimed, got.Send, c.want)
		}
	}
}

func TestCalendarSendMode(t *testing.T) {
	tr, err := NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	channel, topic, person, mandate := int64(1), int64(3), int64(7), int64(9)
	agenda, state := ChannelAgenda, MandateStateActive
	type line struct {
		send                  string
		typed, onTopic, onOne bool
	}
	for _, c := range []struct {
		name     string
		lines    []line
		declared bool
		want     string
		rule     bool
		covered  bool
	}{
		{"no topic declared", []line{{SendAuto, false, false, false}}, false, SendAuto, true, true},
		{"no rule at all", nil, true, SendProposal, false, false},
		{"calendar topic line alone", []line{{SendAuto, true, true, false}}, true, SendAuto, true, true},
		{"untyped topic line alone", []line{{SendAuto, false, true, false}}, true, SendProposal, true, true},
		{"topic proposal alone", []line{{SendProposal, true, true, false}}, true, SendProposal, true, true},
		{"general never holds", []line{{SendNever, true, false, false}, {SendAuto, true, true, false}}, true, SendNever, true, false},
		{"general proposal holds", []line{{SendProposal, true, false, false}, {SendAuto, true, true, false}}, true, SendProposal, true, true},
		{"untyped person never holds", []line{{SendNever, false, false, true}, {SendAuto, true, true, false}}, true, SendNever, true, false},
		{"topic tightens a general line", []line{{SendAuto, true, false, false}, {SendProposal, true, true, false}}, true, SendProposal, true, true},
	} {
		rules := []SendRule{}
		for i, l := range c.lines {
			r := SendRule{ID: int64(i + 1), Send: l.send, Mark: MarkNinja, MandateState: &state, MandateCommitment: true}
			own := mandate + int64(i)
			r.MandateID = &own
			if l.typed {
				r.ChannelType = &agenda
			}
			if l.onTopic {
				r.TopicID = &topic
			}
			if l.onOne {
				r.PersonID = &person
			}
			rules = append(rules, r)
		}
		ctx := SendContext{ChannelID: &channel, ChannelType: &agenda, Interlocutors: []SendInterlocutor{{PersonID: &person}}}
		if c.declared {
			ctx.TopicID = &topic
		}
		got := CalendarSendMode(rules, ctx, MarkNinja, tr)
		if got.Send != c.want || (got.RuleID != nil) != c.rule || (got.CommitmentMandateID != nil) != c.covered {
			t.Errorf("%s: send %s, rule %v, commitment %v", c.name, got.Send, got.RuleID, got.CommitmentMandateID)
		}
	}
}

func TestAgendaContacts(t *testing.T) {
	id := int64(7)
	attendees := []AgendaAttendee{
		{Role: "organisateur", PersonID: &id}, {IsOwner: true}, {PersonID: &id}, {},
	}
	if got, want := AgendaContacts(CalendarMeeting, attendees), [][]int64{{7}, nil}; !reflect.DeepEqual(got, want) {
		t.Errorf("contacts %v, want %v", got, want)
	}
	if got, want := AgendaContacts(CalendarReply, attendees), [][]int64{{7}}; !reflect.DeepEqual(got, want) {
		t.Errorf("a reply goes to the organizer alone: %v, want %v", got, want)
	}
}

func TestHeldByContextNeverRule(t *testing.T) {
	four, five := int64(4), int64(5)
	proposed := SendMode{Send: SendProposal}
	ruled := SendMode{Send: SendNever, RuleID: &four}
	other := SendMode{Send: SendProposal, RuleID: &five}
	held := HeldByContext(proposed, ruled)
	byDefault := SendMode{Send: SendNever, neverDefault: true}
	hidden := SendMode{Send: SendNever, RuleID: &five, HiddenRule: true}
	for _, c := range []struct {
		name     string
		invitees []SendMode
		rule     int64
		coded    bool
	}{
		{"two, refused then not", []SendMode{held, other}, 4, false},
		{"two, not then refused", []SendMode{other, held}, 4, false},
		{"a plain proposal then refused", []SendMode{proposed, held}, 4, false},
		{"three, refused first", []SendMode{held, other, proposed}, 4, false},
		{"three, refused in the middle", []SendMode{other, held, proposed}, 4, false},
		{"three, refused last", []SendMode{proposed, other, held}, 4, false},
		{"rule then default", []SendMode{held, byDefault}, 4, false},
		{"default then rule", []SendMode{byDefault, held}, 4, false},
		{"default then not", []SendMode{byDefault, other}, 0, true},
		{"not then default", []SendMode{other, byDefault}, 0, true},
		{"hidden then not", []SendMode{hidden, other}, 0, false},
		{"not then hidden", []SendMode{other, hidden}, 0, false},
		{"held hidden then not", []SendMode{HeldByContext(proposed, hidden), other}, 0, false},
	} {
		got := c.invitees[0]
		for _, next := range c.invitees[1:] {
			got = HeldByContext(got, next)
		}
		coded, id := got.NeverCause()
		var rule int64
		if id != nil {
			rule = *id
		}
		if got.Send != SendNever || coded != c.coded || rule != c.rule {
			t.Errorf("%s: %s, by default %v, rule %d", c.name, got.Send, coded, rule)
		}
	}
}
