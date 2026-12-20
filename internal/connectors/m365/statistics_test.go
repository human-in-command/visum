package m365

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"
)

func statisticsOf(t *testing.T, opened *account) string {
	t.Helper()
	encoded, err := json.Marshal(opened.Statistics())
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}

func TestTheAnswersOfGraphAreCounted(t *testing.T) {
	const none = `{"appels":0,"par_statut":{},"http_429":0,"retry_after_max_s":0.0,"attente_s":0.0}` //nolint:misspell // keys shared with Python
	valid := stored(time.Hour)
	ok := answer(http.StatusOK, `{"id":"a"}`)
	provider := &microsoft{answers: []reply{ok,
		answer(http.StatusUnauthorized, `{}`), answer(http.StatusOK, renewedAnswer), ok, // the refusal and the renewal are no call
		answer(http.StatusServiceUnavailable, ``), ok, answer(http.StatusTooManyRequests, ``, "Retry-After", "5"), ok,
		answer(http.StatusTooManyRequests, ``, "Retry-After", "120"),
	}}
	opened := openAccount(t, provider, &valid, application())
	if got := statisticsOf(t, opened); got != none {
		t.Errorf("before any call: %s", got)
	}
	var got thing
	for i := range 5 {
		if err := opened.graph.get(context.Background(), "/me/things/a", nil, &got); (err != nil) != (i == 4) {
			t.Fatalf("read %d: %v", i, err)
		}
	}
	if len(provider.asked) != len(provider.answers) {
		t.Fatalf("%d requests", len(provider.asked))
	}
	want := `{"appels":7,"par_statut":{"200":4,"503":1,"429":2},"http_429":2,"retry_after_max_s":120.0,"attente_s":6.5}` //nolint:misspell // keys shared with Python
	if got := statisticsOf(t, opened); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	opened.ResetStatistics()
	if got := statisticsOf(t, opened); got != none {
		t.Errorf("after a reset: %s", got)
	}

	// A token refused twice is a call that failed, as in Python.
	provider = &microsoft{answers: []reply{answer(http.StatusUnauthorized, `{}`), answer(http.StatusOK, renewedAnswer),
		answer(http.StatusUnauthorized, `{}`)}}
	opened = openAccount(t, provider, &valid, application())
	if err := opened.graph.get(context.Background(), "/me/things/a", nil, &got); err == nil {
		t.Error("a refused token reads")
	}
	if got := opened.Statistics(); func() int64 { calls, _ := got.Get("appels"); return calls.Int }() != 1 { //nolint:misspell // key shared with Python
		t.Errorf("got %s", statisticsOf(t, opened))
	}
}
