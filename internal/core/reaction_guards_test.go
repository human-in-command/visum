package core

import (
	"reflect"
	"testing"
)

// allowedReactionChannel is a channel and a message every local check of a reaction lets go.
func allowedReactionChannel(change func(*ReactionChannel)) ReactionChannel {
	rc := ReactionChannel{ChannelSystem: "demo", ActiveSystem: "demo", ChannelType: ChannelTypeChat1a1,
		MessageRef: "123"}
	if change != nil {
		change(&rc)
	}
	return rc
}

// TestLocalReactionRefusals checks each local refusal of a reaction, in every language: a channel of another system, a
// kind no reaction lives in, a message without a source identifier.
func TestLocalReactionRefusals(t *testing.T) {
	cases := []struct {
		name string
		rc   ReactionChannel
		want []string
	}{
		{"allowed", allowedReactionChannel(nil), nil},
		{"other system", allowedReactionChannel(func(rc *ReactionChannel) { rc.ChannelSystem = "m365" }),
			[]string{CodeUnsupportedChannel}},
		{"unsupported kind", allowedReactionChannel(func(rc *ReactionChannel) { rc.ChannelType = "conversation_mail" }),
			[]string{CodeUnsupportedChannel}},
		{"no source id", allowedReactionChannel(func(rc *ReactionChannel) { rc.MessageRef = "" }),
			[]string{CodeReactionWithoutSourceID}},
		{"every refusal at once", allowedReactionChannel(func(rc *ReactionChannel) {
			rc.ChannelSystem, rc.ChannelType, rc.MessageRef = "m365", "canal_equipe", ""
		}), []string{CodeUnsupportedChannel, CodeUnsupportedChannel, CodeReactionWithoutSourceID}},
	}
	for _, lang := range []string{"en", "fr"} {
		tr := mustTranslator(t, lang)
		for _, c := range cases {
			got := refusalCodes(LocalReactionRefusals(c.rc, tr))
			if len(c.want) == 0 {
				if len(got) != 0 {
					t.Errorf("%s, %s: refusals %v, none wanted", lang, c.name, got)
				}
				continue
			}
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("%s, %s: codes %v, want %v", lang, c.name, got, c.want)
			}
		}
	}
}

// TestUncertainReactionRefusal checks the refusal of a reaction on a message whose earlier reaction is uncertain.
func TestUncertainReactionRefusal(t *testing.T) {
	for _, lang := range []string{"en", "fr"} {
		tr := mustTranslator(t, lang)
		refusal := UncertainReactionRefusal(12, tr)
		if refusal.Code != CodeReactionUncertain || refusal.Rule != tr.T("regle.envoi_unique") {
			t.Errorf("%s: refusal %+v", lang, refusal)
		}
		if refusal.Reason == "" || refusal.Reason == "msg.services_reaction.uncertain_reaction_pending" {
			t.Errorf("%s: reason not translated: %q", lang, refusal.Reason)
		}
	}
}

// TestReactionTargetKind checks the target kind of a reaction (`type_cible`).
func TestReactionTargetKind(t *testing.T) {
	cases := []struct {
		channelType, want string
		guarded           bool
	}{
		{ChannelTypeChat1a1, TargetChat, false},
		{ChannelTypeChat1a1, TargetGroup, true},
		{ChannelNotes, TargetChat, false},
		{ChannelNotes, TargetGroup, true},
		{ChannelTypeGroupChat, TargetGroup, false},
		{ChannelTypeGroupChat, TargetGroup, true},
		{"conversation_mail", "", false},
		{"canal_equipe", "", false},
	}
	for _, c := range cases {
		if got := ReactionTargetKind(c.channelType, c.guarded); got != c.want {
			t.Errorf("%s (guarded=%v): kind %q, want %q", c.channelType, c.guarded, got, c.want)
		}
	}
}
