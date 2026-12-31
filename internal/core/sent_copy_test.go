package core

import (
	"slices"
	"testing"
)

func TestSentCopies(t *testing.T) {
	const text = "The delivery forecast reaches you **Friday**, see [the plan](https://example.test/p)."
	const body = "The delivery forecast reaches you Friday, see the plan.\n--\nSignature"
	pair := func(send, message int64, mark, body string) SentCandidate {
		return SentCandidate{SendID: send, MessageID: message, SentText: text, Mark: mark, Body: body, Movable: true}
	}
	still := pair(2, 2, MarkNinja, body)
	still.Movable = false
	short := SentCandidate{SendID: 1, MessageID: 2, SentText: "Thanks a lot", Body: "Thanks a lot", Movable: true}
	for name, c := range map[string]struct {
		pairs []SentCandidate
		want  []int64
	}{
		"one send, one copy":     {[]SentCandidate{pair(1, 2, MarkNinja, body)}, []int64{2}},
		"marked copy":            {[]SentCandidate{pair(1, 2, MarkMarquee, DefaultMarkText+"\n"+body)}, []int64{2}},
		"reply by hand after it": {[]SentCandidate{pair(1, 2, MarkNinja, body), pair(1, 3, MarkNinja, "One more thing: "+body)}, []int64{2}},
		"two sends, same text": {[]SentCandidate{pair(1, 3, MarkNinja, body), pair(2, 3, MarkNinja, body),
			pair(1, 4, MarkNinja, body), pair(2, 4, MarkNinja, body)}, []int64{}},
		"two copies of one send": {[]SentCandidate{pair(1, 2, MarkNinja, body), pair(1, 3, MarkNinja, body)}, []int64{}},
		"text too short":         {[]SentCandidate{short}, []int64{}},
		"an old send counts":     {[]SentCandidate{pair(1, 2, MarkNinja, body), still}, []int64{}},
	} {
		if got := SentCopies(c.pairs); !slices.Equal(got, c.want) {
			t.Errorf("%s: got %v, want %v", name, got, c.want)
		}
	}
}
