package m365

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/connectors/contracttest"
)

func TestThrottleNoteTable(t *testing.T) {
	now := func() time.Time { return contracttest.Now }
	cases := []struct {
		name    string
		headers []http.Header
		want    *float64
	}{
		{name: "missing header", headers: []http.Header{{}}, want: nil},
		{name: "numeric seconds", headers: []http.Header{{"Retry-After": {"12"}}}, want: floatPtr(12)},
		{name: "future http date", headers: []http.Header{{"Retry-After": {contracttest.Now.Add(30 * time.Second).UTC().Format(http.TimeFormat)}}}, want: floatPtr(30)},
		{name: "past http date clamped to zero", headers: []http.Header{{"Retry-After": {contracttest.Now.Add(-5 * time.Second).UTC().Format(http.TimeFormat)}}}, want: nil},
		{name: "negative seconds ignored", headers: []http.Header{{"Retry-After": {"-1"}}}, want: nil},
		{name: "nan ignored", headers: []http.Header{{"Retry-After": {"NaN"}}}, want: nil},
		{name: "inf ignored", headers: []http.Header{{"Retry-After": {"+Inf"}}}, want: nil},
		{name: "retains largest valid wait", headers: []http.Header{
			{"Retry-After": {"5"}},
			{"Retry-After": {contracttest.Now.Add(20 * time.Second).UTC().Format(http.TimeFormat)}},
			{"Retry-After": {"+Inf"}},
			{"Retry-After": {"10"}},
		}, want: floatPtr(20)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tr := &throttle{now: now}
			for _, h := range tc.headers {
				tr.note(h)
			}
			got := tr.wait()
			if (got == nil) != (tc.want == nil) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
			if got != nil && *got != *tc.want {
				t.Fatalf("got %v, want %v", *got, *tc.want)
			}
		})
	}
}

func TestOpenWiresClockToThrottleWatch(t *testing.T) {
	valid := stored(time.Hour)
	future := contracttest.Now.Add(25 * time.Second).UTC().Format(http.TimeFormat)
	provider := &microsoft{answers: []reply{answer(http.StatusTooManyRequests, `{}`, "Retry-After", future)}}
	acc := openAccount(t, provider, &valid, application())
	var out thing
	_ = acc.graph.get(context.Background(), "/me/things/a", nil, &out)
	got := acc.graph.throttle.wait()
	if got == nil || *got != 25 {
		t.Fatalf("got throttle %v, want 25", got)
	}
}

func floatPtr(v float64) *float64 { return &v }
