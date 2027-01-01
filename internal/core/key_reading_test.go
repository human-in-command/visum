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

func TestApprovalKind(t *testing.T) {
	for label, want := range map[string]string{
		"declared: call, 31/12": "declared", "déclarée : appel": "declared", "declared: ": "declared",
		"notes 42": "notes", "thread 12 msg 7": "bridge", "fil 12 msg 7": "bridge",
	} {
		if got := ApprovalKind(label); got != want {
			t.Errorf("ApprovalKind(%q) = %q, want %q", label, got, want)
		}
	}
}

func TestApprovalKinds(t *testing.T) {
	cases := []struct {
		text   string
		labels []string
		want   string
	}{
		{"mandat 3 (declared: call) ; PF-4", []string{"declared: call"}, "mandat 3 (declared) ; PF-4"},
		{"notes 12 + notes 1 ; PF-4", []string{"notes 12", "notes 1"}, "notes + notes ; PF-4"},
		{"- ; PF-4", []string{""}, "- ; PF-4"},
	}
	for _, c := range cases {
		if got := ApprovalKinds(c.text, c.labels...); got != c.want {
			t.Errorf("ApprovalKinds(%q) = %q, want %q", c.text, got, c.want)
		}
	}
}

func TestContextApprovalKind(t *testing.T) {
	declared := strings.Replace(storedContext, `"said"`, `"declared: said"`, 1)
	got := string(ContextApprovalKind(json.RawMessage(declared)))
	if strings.Contains(got, "said") || !strings.Contains(got, `"parole": "declared"`) || !strings.Contains(got, "Alpha") {
		t.Errorf("got %s", got)
	}
	for _, same := range []string{``, `{"alertes":[]}`, `{"mode":{"mandat":null}}`} {
		if got := string(ContextApprovalKind(json.RawMessage(same))); got != same {
			t.Errorf("got %s, want %s", got, same)
		}
	}
	if got := ContextApprovalKind(json.RawMessage(`[`)); got != nil {
		t.Errorf("an unreadable context answers %s", got)
	}
}
