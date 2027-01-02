package connectors

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

const syntheticToken = "synthetic-token-never-printed"

var testNow = time.Date(2026, time.January, 15, 9, 30, 0, 0, time.UTC)

type stoppedClock struct{}

func (stoppedClock) Now() time.Time { return testNow }

type reply struct {
	status     int
	body       string
	retryAfter string
	err        error
}

type roundTrips struct {
	count int
	reply reply
	see   func(*http.Request)
}

func (r *roundTrips) RoundTrip(request *http.Request) (*http.Response, error) {
	r.count++
	if r.see != nil {
		r.see(request)
	}
	if r.reply.err != nil {
		return nil, r.reply.err
	}
	header := http.Header{}
	if r.reply.retryAfter != "" {
		header.Set("Retry-After", r.reply.retryAfter)
	}
	return &http.Response{StatusCode: r.reply.status, Header: header, Body: io.NopCloser(strings.NewReader(r.reply.body))}, nil
}

func testClient(t *testing.T, transport http.RoundTripper, retry RetryPolicy) (*Client, *[]time.Duration) {
	t.Helper()
	pauses := &[]time.Duration{}
	client, err := NewClient(ClientOptions{Transport: transport, Clock: stoppedClock{}, Retry: retry, MaxBytes: 64,
		Sleep: func(_ context.Context, pause time.Duration) error {
			*pauses = append(*pauses, pause)
			return nil
		}})
	if err != nil {
		t.Fatal(err)
	}
	return client, pauses
}

func call(method string) Request {
	return Request{Method: method, URL: "https://api.example.com/items?key=" + syntheticToken,
		Credential: BearerCredential(syntheticToken), Body: []byte(`{}`)}
}

func TestClientRefusesToBeBuiltWithoutATransport(t *testing.T) {
	if _, err := NewClient(ClientOptions{Clock: stoppedClock{}}); err == nil {
		t.Error("a client without a transport is built: it could reach the network by omission")
	}
}

func TestClientClassifiesFailures(t *testing.T) {
	leaky := fmt.Errorf("round trip to https://api.example.com/?key=%s failed", syntheticToken)
	dial := &net.OpError{Op: "dial", Net: "tcp", Err: leaky}
	cases := []struct {
		name        string
		answer      reply
		read, write string
	}{
		{"400", reply{status: 400}, core.CodeExternal, core.CodeExternal},
		{"401", reply{status: 401}, core.CodeAuthRequired, core.CodeAuthRequired},
		{"429", reply{status: 429}, core.CodeRateLimited, core.CodeRateLimited},
		{"302", reply{status: 302}, core.CodeExternal, core.CodeExternal},
		{"500", reply{status: 500}, core.CodeExternal, core.CodeWriteUncertain},
		{"refused", reply{err: dial}, core.CodeExternal, core.CodeExternal},
		{"through a proxy", reply{err: &net.OpError{Op: "proxyconnect", Err: dial}}, core.CodeExternal, core.CodeExternal},
		{"no such host", reply{err: &net.DNSError{Err: "no such host", Name: "api.example.com"}}, core.CodeExternal, core.CodeExternal},
		{"certificate", reply{err: &tls.CertificateVerificationError{Err: leaky}}, core.CodeExternal, core.CodeExternal},
		{"timeout", reply{err: &net.OpError{Op: "read", Err: timeoutError{}}}, core.CodeExternal, core.CodeWriteUncertain},
		{"cut", reply{err: leaky}, core.CodeExternal, core.CodeWriteUncertain},
		{"too large", reply{status: 200, body: strings.Repeat("x", 65)}, core.CodeExternal, core.CodeWriteUncertain},
	}
	for _, c := range cases {
		for method, want := range map[string]string{http.MethodGet: c.read, http.MethodPost: c.write} {
			transport := &roundTrips{reply: c.answer}
			client, _ := testClient(t, transport, RetryPolicy{})
			_, err := client.Do(context.Background(), call(method))
			var failure *core.ConnectorError
			if !errors.As(err, &failure) || failure.Code != want {
				t.Errorf("%s %s: got %v, want %s", method, c.name, err, want)
				continue
			}
			if transport.count != 1 {
				t.Errorf("%s %s: sent %d times", method, c.name, transport.count)
			}
			if text := fmt.Sprintf("%v %+v %#v", err, err, err); strings.Contains(text, syntheticToken) {
				t.Errorf("%s %s: the error shows the token: %s", method, c.name, text)
			}
		}
	}
}

type timeoutError struct{}

func (timeoutError) Error() string   { return "i/o timeout" }
func (timeoutError) Timeout() bool   { return true }
func (timeoutError) Temporary() bool { return true }

func TestATimeoutBeforeAnyConnectionIsNotAnUncertainWrite(t *testing.T) {
	cases := []struct {
		op, code  string
		mayBeGone bool
	}{
		{"dial", core.CodeExternal, false},
		{"proxyconnect", core.CodeExternal, false},
		{"read", core.CodeWriteUncertain, true},
	}
	for _, c := range cases {
		answer := reply{err: &net.OpError{Op: c.op, Net: "tcp", Err: os.ErrDeadlineExceeded}}
		client, _ := testClient(t, &roundTrips{reply: answer}, RetryPolicy{})
		_, err := client.Do(context.Background(), call(http.MethodPost))
		var failure *core.ConnectorError
		if !errors.As(err, &failure) || failure.Code != c.code || core.WriteMayHaveLeft(err) != c.mayBeGone {
			t.Errorf("%s: got %v, want %s", c.op, err, c.code)
			continue
		}
		if !strings.Contains(failure.Reason, kindTimeout) {
			t.Errorf("%s: the reason does not name a timeout: %s", c.op, failure.Reason)
		}
	}
}

func TestAHiddenPathIsInNoError(t *testing.T) {
	for name, answer := range map[string]reply{
		"a refusal": {status: 403}, "a redirection": {status: 302}, "a limit": {status: 429}, "a failure": {status: 500},
		"no answer": {err: timeoutError{}}, "an unreadable answer": {status: 200, body: "<html>"},
	} {
		for _, method := range []string{http.MethodGet, http.MethodPost} {
			client, _ := testClient(t, &roundTrips{reply: answer}, RetryPolicy{})
			request := call(method)
			request.URL, request.HidePath = "https://api.example.com/organization-1/token", true
			_, err := client.DoJSON(context.Background(), request, &struct{}{})
			if err == nil || strings.Contains(err.Error(), "organization-1") || !strings.Contains(err.Error(), "https://api.example.com") {
				t.Errorf("%s %s: got %v", method, name, err)
			}
		}
	}
}

func TestReadOnlyCallIsNotAnUncertainWrite(t *testing.T) {
	client, _ := testClient(t, &roundTrips{reply: reply{status: 500}}, RetryPolicy{})
	request := call(http.MethodPost)
	request.ReadOnly = true
	_, err := client.Do(context.Background(), request)
	if core.PublicCode(codeOf(t, err)) != core.CodeExternal {
		t.Errorf("got %v", err)
	}
}

func codeOf(t *testing.T, err error) string {
	t.Helper()
	var failure *core.ConnectorError
	if !errors.As(err, &failure) {
		t.Fatalf("got %v, want a connector failure", err)
	}
	return failure.Code
}

func TestErrorAnswerComesWithItsBodyAndOutOfTheReason(t *testing.T) {
	client, _ := testClient(t, &roundTrips{reply: reply{status: 403, body: `{"error":"private detail"}`}}, RetryPolicy{})
	response, err := client.Do(context.Background(), call(http.MethodGet))
	if err == nil || strings.Contains(err.Error(), "private detail") {
		t.Errorf("the reason quotes the provider: %v", err)
	}
	if response == nil || response.Status != 403 || !strings.Contains(string(response.Body), "private detail") {
		t.Errorf("the adapter cannot read the answer: %+v", response)
	}
}

func TestDoJSON(t *testing.T) {
	var out struct{ ID string }
	client, _ := testClient(t, &roundTrips{reply: reply{status: 201, body: `{"id":"m-1"}`}, see: func(request *http.Request) {
		if got := request.Header.Get("Authorization"); got != "Bearer "+syntheticToken {
			t.Errorf("authorization: %q", got)
		}
		if request.Header.Get("Accept") != "application/json" || request.Header.Get("Content-Type") != "application/json" {
			t.Errorf("headers: %v", request.Header)
		}
	}}, RetryPolicy{})
	if _, err := client.DoJSON(context.Background(), call(http.MethodPost), &out); err != nil || out.ID != "m-1" {
		t.Errorf("got %+v, %v", out, err)
	}

	client, _ = testClient(t, &roundTrips{reply: reply{status: 202, body: " "}}, RetryPolicy{})
	if _, err := client.DoJSON(context.Background(), call(http.MethodPost), &out); err != nil {
		t.Errorf("an empty answer is refused: %v", err)
	}
	client, _ = testClient(t, &roundTrips{reply: reply{status: 200, body: "<html>"}}, RetryPolicy{})
	if _, err := client.DoJSON(context.Background(), call(http.MethodPost), &out); codeOf(t, err) != core.CodeWriteUncertain {
		t.Errorf("an unreadable answer to a write: %v", err)
	}
	if _, err := client.DoJSON(context.Background(), call(http.MethodGet), &out); codeOf(t, err) != core.CodeExternal {
		t.Errorf("an unreadable answer to a read: %v", err)
	}
}

func TestHandMadeAuthorizationHeaderIsRefused(t *testing.T) {
	transport := &roundTrips{reply: reply{status: 200}}
	client, _ := testClient(t, transport, RetryPolicy{})
	request := call(http.MethodGet)
	request.Header = http.Header{"authorization": {"Bearer " + syntheticToken}}
	if _, err := client.Do(context.Background(), request); err == nil || transport.count != 0 {
		t.Errorf("sent %d times, %v", transport.count, err)
	}
}

func TestCanceledCallKeepsItsCause(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	client, _ := testClient(t, &roundTrips{reply: reply{err: context.Canceled}, see: func(*http.Request) { cancel() }}, DefaultReadRetry())
	_, err := client.Do(ctx, call(http.MethodPost))
	if !errors.Is(err, context.Canceled) || codeOf(t, err) != core.CodeWriteUncertain {
		t.Errorf("got %v", err)
	}
}

func TestRetry(t *testing.T) {
	seconds := func(values ...float64) []time.Duration {
		out := []time.Duration{}
		for _, value := range values {
			out = append(out, time.Duration(value*float64(time.Second)))
		}
		return out
	}
	cases := []struct {
		name, method string
		answer       reply
		pauses       []time.Duration
	}{
		{"a read insists on a 503", http.MethodGet, reply{status: 503}, seconds(1.5, 3)},
		{"a read waits once on a 429", http.MethodGet, reply{status: 429, retryAfter: "4"}, seconds(4)},
		{"a read does not wait for long", http.MethodGet, reply{status: 429, retryAfter: "11"}, seconds()},
		{"a date is a delay", http.MethodGet, reply{status: 429, retryAfter: "Thu, 15 Jan 2026 09:30:05 GMT"}, seconds(5)},
		{"a read does not insist on a 404", http.MethodGet, reply{status: 404}, seconds()},
		{"a read does not insist without an answer", http.MethodGet, reply{err: io.ErrUnexpectedEOF}, seconds()},
		{"a write is sent once on a 503", http.MethodPost, reply{status: 503}, seconds()},
		{"a write is sent once on a 429", http.MethodPost, reply{status: 429, retryAfter: "1"}, seconds()},
		{"a deletion is a write", http.MethodDelete, reply{status: 503}, seconds()},
	}
	for _, c := range cases {
		transport := &roundTrips{reply: c.answer}
		client, pauses := testClient(t, transport, DefaultReadRetry())
		if _, err := client.Do(context.Background(), call(c.method)); err == nil {
			t.Errorf("%s: no failure", c.name)
		}
		if fmt.Sprint(*pauses) != fmt.Sprint(c.pauses) || transport.count != len(c.pauses)+1 {
			t.Errorf("%s: paused %v and sent %d times, want %v", c.name, *pauses, transport.count, c.pauses)
		}
	}
}

func TestRetryAfter(t *testing.T) {
	for text, want := range map[string]string{
		"": "none", "12": "12", "1.5": "1.5", "-1": "none", "NaN": "none", "+Inf": "none", "soon": "none",
		"Thu, 15 Jan 2026 09:30:30 GMT": "30", "Thu, 15 Jan 2026 09:00:00 GMT": "0",
	} {
		got := "none"
		if seconds := ParseRetryAfter(http.Header{"Retry-After": {text}}, stoppedClock{}.Now); seconds != nil {
			got = fmt.Sprint(*seconds)
		}
		if got != want {
			t.Errorf("%q: got %s, want %s", text, got, want)
		}
	}
}

func TestStalledExchangeIsATimeout(t *testing.T) {
	ctx, cancel := context.WithCancelCause(context.Background())
	cancel(errStalled)
	if kind, certain := networkKind(ctx, context.Canceled); kind != kindTimeout || certain {
		t.Errorf("got %s, %t", kind, certain)
	}
}

func TestCredentialIsNeverPrinted(t *testing.T) {
	for _, credential := range []Credential{BearerCredential(syntheticToken), BasicCredential("owner", syntheticToken)} {
		request := Request{Credential: credential}
		encoded, err := json.Marshal(credential)
		if err != nil {
			t.Fatal(err)
		}
		text := string(encoded)
		for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q", "%d", "%x"} {
			text += fmt.Sprintf(verb, credential) + fmt.Sprintf(verb, &credential) + fmt.Sprintf(verb, request)
		}
		if strings.Contains(text, syntheticToken) || strings.Contains(text, strings.TrimPrefix(credential.header, "Basic ")) {
			t.Errorf("a credential is printed: %s", text)
		}
	}
}

func TestClientNamesTheFailureKindWithoutAnAddress(t *testing.T) {
	leaky := fmt.Errorf("round trip to https://api.example.com/?key=%s failed", syntheticToken)
	dial := &net.OpError{Op: "dial", Net: "tcp", Err: leaky}
	cases := []struct {
		name   string
		answer reply
		want   string
	}{
		{"refused", reply{err: dial}, "could not be reached"},
		{"no such host", reply{err: &net.DNSError{Err: "no such host", Name: "api.example.com"}}, "could not be reached"},
		{"timeout", reply{err: &net.OpError{Op: "read", Err: timeoutError{}}}, "could not be reached"},
		{"too large", reply{status: 200, body: strings.Repeat("x", 65)}, "answer too large"},
		{"http", reply{status: 400}, ""},
	}
	for _, c := range cases {
		client, _ := testClient(t, &roundTrips{reply: c.answer}, RetryPolicy{})
		_, err := client.Do(context.Background(), call(http.MethodGet))
		var failure *core.ConnectorError
		if !errors.As(err, &failure) || failure.Detail != c.want {
			t.Errorf("%s: detail = %q, want %q", c.name, failure.Detail, c.want)
			continue
		}
		if strings.Contains(failure.Detail, "api.example.com") || strings.Contains(failure.Detail, syntheticToken) {
			t.Errorf("%s: detail quotes the address: %q", c.name, failure.Detail)
		}
	}
}
