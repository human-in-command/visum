// Coverage reads a conversation without sorting it: on random conversations it answers what the sort and the
// first reply in order answer.

package core

import (
	"fmt"
	"math/rand/v2"
	"testing"
)

// coverageBySorting is Coverage as it was first written: the conversation sorted, its replies taken in order.
func coverageBySorting(message TriageMessage, discussion []TriageMessage, channelType string) (CoverageResult, bool) {
	ordered := append([]TriageMessage(nil), discussion...)
	sortTriageMessages(ordered)
	var first *CoverageResult
	for _, r := range ordered {
		if replySender(r) == "" {
			continue
		}
		cause, ok := CoverageByReply(message, r, channelType, ordered)
		if !ok {
			continue
		}
		if cause == CoverageOwnerReply {
			return CoverageResult{Cause: cause, CoveringID: r.ID}, true
		}
		if first == nil {
			first = &CoverageResult{Cause: cause, CoveringID: r.ID}
		}
	}
	if first == nil {
		return CoverageResult{}, false
	}
	return *first, true
}

func TestCoverageAnswersAsTheSortedReading(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	pick := func(values ...string) string { return values[rng.IntN(len(values))] }
	author := int64(1)
	other := int64(2)
	at := func() string {
		if rng.IntN(20) == 0 {
			return pick("", "not a date", "2026-02-30T10:00:00Z", "2026-03-02 10:00", "2026-03-02T10:00:00+02:00")
		}
		return fmt.Sprintf("2026-03-%02dT%02d:%02d:00Z", 1+rng.IntN(12), 9+rng.IntN(3), rng.IntN(60))
	}
	code, owner := "code", "titulaire" //nolint:misspell // stored values, shared with Python
	seen := map[string]bool{}
	for round := range 20000 {
		discussion := make([]TriageMessage, 1+rng.IntN(9))
		for i := range discussion {
			m := TriageMessage{ID: int64(i + 1), ReceivedAt: at(), FromOwner: rng.IntN(4) == 0,
				Status: pick("nouveau", "a_lire", "a_repondre", "clos")} //nolint:misspell // stored status values
			if rng.IntN(5) > 0 {
				m.HasSender = true
				m.Sender = pick("titulaire", "assistant", "assistant_presume", "autrui", "autrui", "autrui") //nolint:misspell // stored sender values
			}
			m.AuthorPersonID = []*int64{nil, &author, &other}[rng.IntN(3)]
			if rng.IntN(4) == 0 {
				m.StatusBy, m.StatusAt = []*string{&code, &owner}[rng.IntN(2)], at()
			}
			discussion[i] = m
		}
		rng.Shuffle(len(discussion), func(i, j int) { discussion[i], discussion[j] = discussion[j], discussion[i] })
		channel := pick("chat_1a1", "conversation_mail", "chat_groupe", "canal_equipe", "notes") //nolint:misspell // stored channel types
		for _, message := range discussion {
			got, ok := Coverage(message, discussion, channel)
			want, wantOK := coverageBySorting(message, discussion, channel)
			if got != want || ok != wantOK {
				t.Fatalf("round %d, %s, message %+v: got %+v %v, want %+v %v", round, channel, message, got, ok, want, wantOK)
			}
			seen[want.Cause] = true
		}
	}
	if len(seen) != 5 {
		t.Errorf("the draws reach %d causes of 5: %v", len(seen), seen)
	}
}

func TestCanonicalUTCAnswersAsTheParser(t *testing.T) {
	for _, text := range []string{"2026-03-02T10:00:00Z", "2024-02-29T23:59:59Z", "0001-01-01T00:00:00Z",
		"2026-02-30T10:00:00Z", "2026-13-01T10:00:00Z", "2026-03-02T24:00:00Z", "2026-03-02T10:00:60Z",
		"2026-03-02t10:00:00z", "2026-03-02T10:00:00+00:00"} {
		fast, ok := canonicalUTC(text)
		parsed, err := ParseUTC(text)
		if ok && (err != nil || !fast.Equal(parsed)) {
			t.Errorf("%s: fast %v, parser %v (%v)", text, fast, parsed, err)
		}
	}
}
