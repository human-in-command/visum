package core

import "testing"

func TestAutoSwitchKey(t *testing.T) {
	mandate, key := int64(1), int64(7)
	active, proposed := MandateStateActive, MandateStateProposed
	line := func(send string, state *string, keyID *int64) []SendRule {
		return []SendRule{{Send: send, MandateID: &mandate, MandateState: state, MandateKeyID: keyID}}
	}
	typed := func(channelType string, topic *int64) []SendRule {
		return []SendRule{{Send: SendAuto, ChannelType: &channelType, TopicID: topic, MandateID: &mandate, MandateState: &active}}
	}
	stopped := line(SendAuto, &active, &key)
	stopped[0].KeyStopped = true
	owner := KeyCaller{ID: 2, Role: RoleOwner}
	agent := KeyCaller{ID: key, Role: "sender"}
	other := KeyCaller{ID: 8, Role: "sender"}
	const off, with, without = "accueil.interrupteur_coupe", "accueil.interrupteur_mandat", "accueil.interrupteur_sans_mandat"
	for _, c := range []struct {
		name      string
		suspended bool
		rules     []SendRule
		caller    KeyCaller
		want      string
	}{
		{"suspended", true, line(SendAuto, &active, nil), KeyCaller{}, off},
		{"no rule", false, nil, KeyCaller{}, without},
		{"auto line without a mandate", false, []SendRule{{Send: SendAuto}}, KeyCaller{}, without},
		{"proposal mandate", false, line(SendProposal, &active, nil), KeyCaller{}, without},
		{"mandate not active", false, line(SendAuto, &proposed, nil), KeyCaller{}, without},
		{"automatic mandate", false, line(SendAuto, &active, nil), KeyCaller{}, with},
		{"own mandate", false, line(SendAuto, &active, &key), agent, with},
		{"mandate of another key", false, line(SendAuto, &active, &key), other, without},
		{"mandate of no key, limited key", false, line(SendAuto, &active, nil), agent, without},
		{"owner sees every mandate", false, line(SendAuto, &active, &key), owner, with},
		{"no key sees every mandate", false, line(SendAuto, &active, &key), KeyCaller{}, with},
		{"mail line", false, typed(ChannelMail, nil), KeyCaller{}, without},
		{"mail line with a topic", false, typed(ChannelMail, &key), KeyCaller{}, without},
		{"team channel line", false, typed(ChannelTypeTeam, &key), KeyCaller{}, without},
		{"chat line without a topic", false, typed("chat_1a1", nil), KeyCaller{}, with},
		{"agenda line", false, typed(ChannelAgenda, nil), KeyCaller{}, with},
		{"notes line", false, typed(ChannelNotes, nil), KeyCaller{}, with},
		{"line of a stopped key, owner", false, stopped, owner, without},
		{"line of a stopped key, no key", false, stopped, KeyCaller{}, without},
		{"line of a stopped key, that key", false, stopped, agent, without},
		{"stopped key beside a mandate of no key", false, append(line(SendAuto, &active, nil), stopped...), owner, with},
	} {
		if got := AutoSwitchKey(c.suspended, AutoMandateInForce(c.rules, c.caller)); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
}

func TestAutoLineCases(t *testing.T) {
	topic := int64(3)
	line := func(channelType string, topicID *int64) AutoLine {
		return AutoLine{ChannelType: &channelType, TopicID: topicID}
	}
	for _, c := range []struct {
		name             string
		lines            []AutoLine
		noMessage, never bool
	}{
		{"chat without a topic", []AutoLine{line("chat_1a1", nil)}, true, false},
		{"group with a topic", []AutoLine{line("chat_groupe", &topic)}, false, false},
		{"no type, no topic", []AutoLine{{}}, true, false},
		{"mail with a topic", []AutoLine{line(ChannelMail, &topic)}, false, true},
		{"team channel without a topic", []AutoLine{line(ChannelTypeTeam, nil)}, false, true},
		{"notes and agenda", []AutoLine{line(ChannelNotes, nil), line(ChannelAgenda, nil)}, false, false},
		{"both cases", []AutoLine{line("chat_1a1", nil), line("chat_groupe", nil), line(ChannelMail, nil)}, true, true},
	} {
		if noMessage, never := AutoLineCases(c.lines); noMessage != c.noMessage || never != c.never {
			t.Errorf("%s: %v %v, want %v %v", c.name, noMessage, never, c.noMessage, c.never)
		}
	}
}
