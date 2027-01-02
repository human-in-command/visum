package connectors

import (
	"net/http"
	"testing"
	"time"
)

func TestParseRetryAfterTable(t *testing.T) {
	now := func() time.Time { return testNow }
	cases := []struct {
		name   string
		header http.Header
		now    func() time.Time
		want   *float64
	}{
		{name: "nil header", header: nil, now: now, want: nil},
		{name: "missing header", header: http.Header{}, now: now, want: nil},
		{name: "numeric seconds", header: http.Header{"Retry-After": {"12.5"}}, now: now, want: floatPtr(12.5)},
		{name: "future http date", header: http.Header{"Retry-After": {testNow.Add(45 * time.Second).UTC().Format(http.TimeFormat)}}, now: now, want: floatPtr(45)},
		{name: "past http date clamped to zero", header: http.Header{"Retry-After": {testNow.Add(-10 * time.Second).UTC().Format(http.TimeFormat)}}, now: now, want: floatPtr(0)},
		{name: "negative seconds", header: http.Header{"Retry-After": {"-5"}}, now: now, want: nil},
		{name: "nan", header: http.Header{"Retry-After": {"NaN"}}, now: now, want: nil},
		{name: "positive inf", header: http.Header{"Retry-After": {"+Inf"}}, now: now, want: nil},
		{name: "negative inf", header: http.Header{"Retry-After": {"-Inf"}}, now: now, want: nil},
		{name: "nil now defaults cleanly", header: http.Header{"Retry-After": {"5"}}, now: nil, want: floatPtr(5)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ParseRetryAfter(tc.header, tc.now)
			if (got == nil) != (tc.want == nil) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
			if got != nil && *got != *tc.want {
				t.Fatalf("got %v, want %v", *got, *tc.want)
			}
		})
	}
}

func floatPtr(v float64) *float64 { return &v }
