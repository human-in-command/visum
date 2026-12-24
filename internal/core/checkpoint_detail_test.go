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
