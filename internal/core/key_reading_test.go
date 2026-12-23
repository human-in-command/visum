// What a key reads of the mandates of another (#797): the numbers a stored line cites and the stored context of a
// pre-flight. No test opens a database.

package core

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func seesOnly(ids ...int64) func(int64) bool {
	return func(id int64) bool { return slices.Contains(ids, id) }
}

func TestCitedMandates(t *testing.T) {
	got := CitedMandates("rule 1 -> auto/ninja [mandate #3 (Alpha)]", "mandat #12, then Mandate #3", "message #9")
	if want := []int64{3, 12}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestWithoutUnseenMandateNumbers(t *testing.T) {
	cases := []struct{ text, want string }{
		{"automatic send covered by mandate #3", "automatic send covered by mandate"},
		{"envoi automatique couvert par le mandat #3", "envoi automatique couvert par le mandat"},
		{"automatic send covered by mandate #4", "automatic send covered by mandate #4"},
		{"answers message #3", "answers message #3"},
	}
	for _, c := range cases {
		if got := WithoutUnseenMandateNumbers(c.text, seesOnly(4)); got != c.want {
			t.Errorf("%q: got %q, want %q", c.text, got, c.want)
		}
	}
}

const storedContext = `{"action":"message","mode":{"envoi":"auto","mandat":{"id":3,"titre":"Alpha","parole":"said",` +
	`"supervision":"daily"},"regle_mode":8,"explication":["rule 8 -> auto [mandate #3 (Alpha)]"]},"alertes":[]}`

func TestSeenPreflightContextHidesAnUnseenMandate(t *testing.T) {
	got := string(SeenPreflightContext(json.RawMessage(storedContext), `{"mandat_id":3}`, seesOnly()))
	for _, leak := range []string{"Alpha", "said", "daily", "mandate #3", `"regle_mode": 8`, `"id": 3`} {
		if strings.Contains(got, leak) {
			t.Errorf("%q is still read: %s", leak, got)
		}
	}
	if !strings.Contains(got, `"envoi": "auto"`) {
		t.Errorf("the mode itself is lost: %s", got)
	}
}

func TestSeenPreflightContextKeepsWhatIsSeen(t *testing.T) {
	got := SeenPreflightContext(json.RawMessage(storedContext), `{"mandat_id":3}`, seesOnly(3))
	if string(got) != storedContext {
		t.Errorf("rewritten: %s", got)
	}
}

// The commitment can come from another mandate than the mode: its line goes, the mandate of the mode stays.
func TestSeenPreflightContextHidesAnUnseenCommitmentMandate(t *testing.T) {
	got := string(SeenPreflightContext(json.RawMessage(storedContext), `{"mandat_id":3,"engagement_mandat_id":5}`,
		seesOnly(3)))
	if strings.Contains(got, "rule 8 ->") || !strings.Contains(got, "Alpha") {
		t.Errorf("got %s", got)
	}
}

func TestSeenPreflightContextOfAnUnreadableTextAnswersNothing(t *testing.T) {
	if got := SeenPreflightContext(json.RawMessage(`[`), `{"mandat_id":3}`, seesOnly()); got != nil {
		t.Errorf("got %s", got)
	}
}
