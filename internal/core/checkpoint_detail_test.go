package core

import "testing"

// A checkpoint that joins an open wake-up is named in it with its numbers of now, once (visum#924).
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
