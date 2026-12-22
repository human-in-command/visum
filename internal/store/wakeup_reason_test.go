// Pure tests of the reason of a wake-up as a client key reads it (#797). No database is opened.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"slices"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

// autoLine is an automatic mode line on one conversation, under a mandate that names key (nil for none).
func autoLine(id, channel int64, key *int64) core.SendRule {
	active, mandate := core.MandateStateActive, id+100
	return core.SendRule{ID: id, ChannelID: &channel, Send: core.SendAuto, MandateID: &mandate, MandateState: &active,
		MandateKeyID: key}
}

func TestAWakeupIsToldToAKeyWithTheReasonItReads(t *testing.T) {
	four, five := int64(4), int64(5)
	rules := []core.SendRule{autoLine(1, 7, &four), autoLine(2, 8, &five)}
	groups := map[int64][]int64{3: {30}}
	on := func(channel int64) core.WokenMessage {
		return wokenMessageFrom(map[string]any{"id": int64(1), "canal_id": channel, "canal_type": "chat_1a1",
			"auteur_personne_id": int64(3), "sujet_id": nil}, groups)
	}
	if got := on(7).Send.Interlocutors[0].Groups; !slices.Equal(got, []int64{30}) {
		t.Errorf("groups of the author: %v", got)
	}
	row := func(detail string) map[string]any {
		return map[string]any{"id": int64(9), "motif": core.WakeupAutoChannel, "detail": detail}
	}
	for _, c := range []struct {
		name    string
		key     int64
		channel int64
		want    string
	}{
		{"key 4, its own channel", four, 7, core.WakeupAutoChannel},
		{"key 4, the channel of key 5", four, 8, core.WakeupIncoming},
		{"key 5, the channel of key 4", five, 7, core.WakeupIncoming},
		{"a key with no mandate", 6, 7, core.WakeupIncoming},
	} {
		got := row("why")
		showWakeupRow(got, rules, core.KeyCaller{ID: c.key, Role: core.RoleSender}, []core.WokenMessage{on(c.channel)})
		if got["motif"] != c.want || (c.want == core.WakeupIncoming) != (got["detail"] == nil) {
			t.Errorf("%s: %v", c.name, got)
		}
	}
	dry := row("ombre")
	showWakeupRow(dry, rules, core.KeyCaller{ID: 6, Role: core.RoleSender}, []core.WokenMessage{on(7)})
	if dry["detail"] != "ombre" {
		t.Errorf("the mark of a dry wake-up went away: %v", dry)
	}
	line := reportLineRow(WakeupReportLine{WakeupID: 9, Reason: core.WakeupAutoChannel, Detail: "why"})
	showWakeupRow(line, rules, core.KeyCaller{ID: 6, Role: core.RoleDrafter}, []core.WokenMessage{on(7)})
	if line["motif"] != core.WakeupIncoming || rowString(line, "detail") != "" {
		t.Errorf("the report of a pass tells a key the channel of another: %v", line)
	}
	keys := []core.WakeupKey{{ID: four, Role: core.RoleSender}, {ID: five, Role: core.RoleSender}, {ID: 6, Role: core.RoleOwner}}
	if got := autoForOthers(rules, keys, on(7)); !slices.Equal(got, []int64{five, 6}) {
		t.Errorf("the channel of key 4 is another's to %v", got)
	}
	if got := autoForOthers([]core.SendRule{autoLine(1, 7, nil)}, keys[2:], on(7)); got != nil {
		t.Errorf("the only mandates are those of an owner key: %v", got)
	}
}
