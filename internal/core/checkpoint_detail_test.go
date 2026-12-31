package core

import "testing"

func TestJoinCheckpointDetail(t *testing.T) {
	for _, lang := range []string{"en", "fr"} {
		tr, err := NewTranslator(lang)
		if err != nil {
			t.Fatal(err)
		}
		named := func(point, parts string) string {
			return tr.T("msg.regles.wakeup_checkpoint", StringParam("point", point), StringParam("parts", parts))
		}
		morning, noon := named("8h", "non_urgents=3"), named("12h30", "non_urgents=4, comptes_rendus=1")
		for name, c := range map[string]struct{ previous, want string }{
			"an empty wake-up":      {"", noon},
			"after a message":       {"conversation 4 (1)", "conversation 4 (1) ; " + noon},
			"over an earlier one":   {morning, noon},
			"between other details": {"conversation 4 (1) ; " + morning + " ; 1 event", "conversation 4 (1) ; 1 event ; " + noon},
		} {
			if got := JoinCheckpointDetail(c.previous, noon, tr); got != c.want {
				t.Errorf("%s, %s: got %q, want %q", lang, name, got, c.want)
			}
		}
	}
}

func TestWithoutCheckpointDetail(t *testing.T) {
	for in, want := range map[string]string{
		"1 new message ; 13h checkpoint: non_urgent=3":                                    "1 new message",
		"1 nouveau message ; point de 8h30 : non_urgents=1":                               "1 nouveau message",
		"1 new message ; 13h checkpoint: new non_urgent=1 (waiting in all: non_urgent=3)": "1 new message",
		"2 urgent messages in 1 channel":                                                  "2 urgent messages in 1 channel",
		"8h checkpoint: non_urgent=2":                                                     "",
	} {
		if got := WithoutCheckpointDetail(in); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
}

func TestRefreshWakeupDetail(t *testing.T) {
	for _, lang := range []string{"en", "fr"} {
		tr, err := NewTranslator(lang)
		if err != nil {
			t.Fatal(err)
		}
		before := wakeupDetail(WakeupIncoming, &reasonBucket{ids: []int64{1}, channels: map[int64]bool{7: true}}, tr)
		after := wakeupDetail(WakeupIncoming, &reasonBucket{ids: []int64{1, 2, 3}, channels: map[int64]bool{7: true, 8: true}}, tr)
		checkpoint := tr.T("msg.regles.wakeup_checkpoint", StringParam("point", "8h"), StringParam("parts", "non_urgents=4"))
		suffix := tr.T("msg.regles.wakeup_reactive", IntParam("n", 1)) + " ; " + checkpoint
		total := wakeupCounts(tr.T("msg.regles.wakeup_all_messages"), 3, 2, tr)
		urgent := wakeupCounts(tr.T(wakeupLabelKeys[WakeupUrgent]), 1, 1, tr)
		incoming := wakeupCounts(tr.T(wakeupLabelKeys[WakeupIncoming]), 2, 1, tr)
		exchange := tr.T("msg.regles.wakeup_echange", IntParam("n", 2), IntParam("canaux", 1)) //nolint:misspell // catalogue parameters shared with Python
		mixed := wakeupCounts(tr.T("msg.regles.wakeup_all_messages"), 4, 2, tr)
		for _, c := range []struct{ reason, first, rest string }{
			{WakeupUrgent, urgent, " ; " + incoming},
			{WakeupIncoming, before, " ; " + exchange},
			{WakeupUrgent, urgent, suffix + " ; " + incoming},
		} {
			previous := c.first + c.rest
			if got := RefreshWakeupDetail(previous, c.reason, c.reason, 4, 2, tr); got != mixed+c.rest {
				t.Errorf("%s: refreshed %q to %q, want %q", lang, previous, got, mixed+c.rest)
			}
		}
		for _, c := range []struct{ reason, previous, want string }{
			{WakeupIncoming, before, after},
			{WakeupIncoming, before + suffix, after + suffix},
			{WakeupIncoming, after + suffix, after + suffix},
			{WakeupUrgent, urgent + suffix, total + suffix},
			{WakeupUrgent, total + suffix, total + suffix},
			{WakeupCheckpoint, checkpoint, total + " ; " + checkpoint},
			{WakeupCheckpoint, total + " ; " + checkpoint, total + " ; " + checkpoint},
		} {
			if got := RefreshWakeupDetail(c.previous, c.reason, WakeupIncoming, 3, 2, tr); got != c.want {
				t.Errorf("%s: refreshed %q to %q, want %q", lang, c.previous, got, c.want)
			}
		}
	}
}
