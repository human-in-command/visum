package contracttest

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"testing"
	"testing/fstest"
)

func TestDecodeExchangesAndLoadExchanges(t *testing.T) {
	valid := `[{"method":"GET","url":"https://api.example.test/items?a=1","status":200,"json":{"ok":true}}]`
	exchanges, err := decodeExchanges([]byte(valid))
	if err != nil || len(exchanges) != 1 || exchanges[0].Method != "GET" {
		t.Fatalf("valid decodeExchanges: (%+v, %v)", exchanges, err)
	}
	if _, err := decodeExchanges([]byte(`[{"method":"GET","unknown":1}]`)); err == nil {
		t.Fatal("expected unknown field error")
	}
	for _, header := range []string{"Authorization", "proxy-authorization", "Cookie", "set-cookie"} {
		raw := `[{"method":"GET","url":"https://api.example.test","status":200,"header":{"` + header + `":"secret"}}]`
		if _, err := decodeExchanges([]byte(raw)); err == nil {
			t.Fatalf("expected credential header %q to be rejected", header)
		}
	}

	fsys := fstest.MapFS{"tape.json": &fstest.MapFile{Data: []byte(valid)}}
	loaded := LoadExchanges(t, fsys, "tape.json")
	if len(loaded) != 1 || loaded[0].Status != 200 {
		t.Fatalf("LoadExchanges: %+v", loaded)
	}
}

func TestTapeRoundTripProblemsAndAfter(t *testing.T) {
	tape := NewTape(
		Exchange{
			Method:      "POST",
			URL:         "https://api.example.test/items?b=2&a=1",
			RequestJSON: json.RawMessage(`{"x":1,"y":2}`),
			Status:      201,
			Header:      map[string]string{"Content-Type": "application/json"},
			JSON:        json.RawMessage(`{"id":"item-1"}`),
		},
		Exchange{
			Method: "GET",
			URL:    "https://api.example.test/text",
			Status: 200,
			Text:   "hello",
		},
	)

	req1, _ := http.NewRequest("POST", "https://api.example.test/items?a=1&b=2", bytes.NewBufferString(`{"y":2,"x":1}`))
	req1.Header.Set("Authorization", "Bearer tok")
	resp1, err := tape.RoundTrip(req1)
	if err != nil {
		t.Fatalf("first RoundTrip: %v", err)
	}
	body1, _ := io.ReadAll(resp1.Body)
	_ = resp1.Body.Close()
	if resp1.StatusCode != 201 || string(body1) != `{"id":"item-1"}` || resp1.Header.Get("Content-Type") != "application/json" {
		t.Fatalf("unexpected first response: status=%d body=%q", resp1.StatusCode, body1)
	}
	if len(tape.credentials()) != 1 || tape.credentials()[0] != "Bearer tok" {
		t.Fatalf("credentials not recorded: %v", tape.credentials())
	}
	if problems := tape.Problems(); len(problems) != 1 {
		t.Fatalf("expected 1 unplayed exchange problem, got %v", problems)
	}

	req2, _ := http.NewRequest("GET", "https://api.example.test/text", nil)
	resp2, err := tape.RoundTrip(req2)
	if err != nil {
		t.Fatalf("second RoundTrip: %v", err)
	}
	body2, _ := io.ReadAll(resp2.Body)
	_ = resp2.Body.Close()
	if string(body2) != "hello" {
		t.Fatalf("unexpected text body: %q", body2)
	}
	if len(tape.Problems()) != 0 {
		t.Fatalf("expected no problems after playing tape, got %v", tape.Problems())
	}
	if tape.received(Exchange{Method: "GET", URL: "https://api.example.test/text"}) != 1 {
		t.Fatal("expected received count 1")
	}
	if len(tape.Requests()) != 2 {
		t.Fatalf("expected 2 recorded requests, got %v", tape.Requests())
	}

	req3, _ := http.NewRequest("GET", "https://api.example.test/extra", nil)
	resp3, err := tape.RoundTrip(req3)
	if resp3 != nil {
		_ = resp3.Body.Close()
	}
	if !errors.Is(err, errOffTape) {
		t.Fatalf("expected errOffTape, got %v", err)
	}
	if len(tape.Problems()) != 1 {
		t.Fatalf("expected off-tape problem, got %v", tape.Problems())
	}

	tape.after = &Exchange{Status: 204}
	req4, _ := http.NewRequest("GET", "https://api.example.test/after", nil)
	resp4, err := tape.RoundTrip(req4)
	if resp4 != nil {
		_ = resp4.Body.Close()
	}
	if err != nil || resp4.StatusCode != 204 {
		t.Fatalf("tape.after response: (%v, %v)", resp4, err)
	}
}

func TestExchangeDifferenceAndSameURLAndFailure(t *testing.T) {
	u, _ := url.Parse("https://api.example.test/a/b?k=1")
	if !sameURL(u, "https://api.example.test/a/b?k=1") {
		t.Fatal("expected identical URL match")
	}
	if sameURL(u, "://bad") || sameURL(u, "https://api.example.test/a/b?k=2") {
		t.Fatal("expected mismatched or invalid URL to return false")
	}

	mismatch := Exchange{Method: "POST", URL: "https://api.example.test/a", RequestJSON: json.RawMessage(`{"a":1}`)}
	badReq, _ := http.NewRequest("POST", "https://api.example.test/a", nil)
	if diff := mismatch.difference(badReq, []byte(`{"a":2}`)); diff == "" {
		t.Fatal("expected body mismatch difference")
	}
	badTape := NewTape(Exchange{Method: "GET", URL: "https://api.example.test/a", failure: errSilence})
	req, _ := http.NewRequest("GET", "https://api.example.test/a", nil)
	badResp, err := badTape.RoundTrip(req)
	if badResp != nil {
		_ = badResp.Body.Close()
	}
	if !errors.Is(err, errSilence) {
		t.Fatalf("expected injected silence error, got %v", err)
	}
}
