// Package contracttest proves that an adapter keeps the contract of the connectors, offline. Nothing here opens a
// connection, a database or a server: the network is a Tape of recorded exchanges, the secrets and the clock are
// doubles, and no test waits.
//
// An adapter gives a Suite: how it is opened, one ReadCase for each of its reads and one WriteCase for each of its
// writes. The suite plays each case once as recorded, then derives from it every failure the contract settles: a write
// without its authorization, a provider that answers 4xx, 429 or 5xx, a silence, a cut connection. An adapter author
// writes no failure test of their own, and cannot forget one.
package contracttest

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"reflect"
	"sync"
	"testing"
)

// Exchange is one recorded request and its answer. The fixture is synthetic: no real name, address or token.
type Exchange struct {
	Method      string            `json:"method"`
	URL         string            `json:"url"`                    // whole, query included; the order of the query is free
	RequestJSON json.RawMessage   `json:"request_json,omitempty"` // compared by meaning; absent: the body is not checked
	Status      int               `json:"status"`
	Header      map[string]string `json:"header,omitempty"`
	JSON        json.RawMessage   `json:"json,omitempty"` // the body of the answer
	Text        string            `json:"text,omitempty"` // the body of the answer when it is not JSON
	// Commits marks the request after which the write has left: the send, not the draft before it.
	Commits bool `json:"commits,omitempty"`

	failure error // the exchange gets no answer
}

// The ways an exchange fails without an answer.
var (
	errSilence     error = silence{}
	errCut               = io.ErrUnexpectedEOF
	errUnreachable       = &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")}
)

// silence is a timeout as the network package tells one.
type silence struct{}

func (silence) Error() string   { return "i/o timeout" }
func (silence) Timeout() bool   { return true }
func (silence) Temporary() bool { return true }

// errOffTape is the answer to a request the tape does not expect.
var errOffTape = errors.New("contracttest: this request is not on the tape")

// Tape is an http.RoundTripper that answers recorded exchanges, in their order, and nothing else. It never dials.
type Tape struct {
	mu        sync.Mutex
	exchanges []Exchange
	after     *Exchange // the answer to every request past the end, nil to refuse them
	requests  []received
	sealed    []string // the credentials seen, to look for them in what the adapter says
	problems  []string
}

// received is a request the tape was sent.
type received struct {
	method  string
	address *url.URL
}

// NewTape is a tape of these exchanges.
func NewTape(exchanges ...Exchange) *Tape { return &Tape{exchanges: exchanges} }

// LoadExchanges reads exchanges recorded in a JSON file, a list of Exchange. An unknown key, and a header that carries
// a credential, fail the test.
func LoadExchanges(t testing.TB, files fs.FS, name string) []Exchange {
	t.Helper()
	data, err := fs.ReadFile(files, name)
	if err != nil {
		t.Fatalf("read the recorded exchanges: %v", err)
	}
	exchanges, err := decodeExchanges(data)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return exchanges
}

func decodeExchanges(data []byte) ([]Exchange, error) {
	var exchanges []Exchange
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&exchanges); err != nil {
		return nil, fmt.Errorf("recorded exchanges: %w", err)
	}
	for i, exchange := range exchanges {
		for header := range exchange.Header {
			switch http.CanonicalHeaderKey(header) {
			case "Authorization", "Proxy-Authorization", "Cookie", "Set-Cookie":
				return nil, fmt.Errorf("exchange %d records the header %s: a fixture holds no credential", i+1, header)
			}
		}
	}
	return exchanges, nil
}

// RoundTrip answers the next exchange.
func (tape *Tape) RoundTrip(request *http.Request) (*http.Response, error) {
	var body []byte
	if request.Body != nil {
		var err error
		body, err = io.ReadAll(request.Body)
		_ = request.Body.Close()
		if err != nil {
			return nil, err
		}
	}
	tape.mu.Lock()
	defer tape.mu.Unlock()
	position := len(tape.requests)
	tape.requests = append(tape.requests, received{method: request.Method, address: request.URL})
	if credential := request.Header.Get("Authorization"); credential != "" {
		tape.sealed = append(tape.sealed, credential)
	}
	if position >= len(tape.exchanges) {
		if tape.after != nil {
			return tape.after.answer(request)
		}
		tape.problems = append(tape.problems, fmt.Sprintf("request %d is not on the tape: %s %s",
			position+1, request.Method, request.URL))
		return nil, errOffTape
	}
	expected := tape.exchanges[position]
	if difference := expected.difference(request, body); difference != "" {
		tape.problems = append(tape.problems, fmt.Sprintf("request %d: %s", position+1, difference))
		return nil, errOffTape
	}
	return expected.answer(request)
}

// difference is how a request differs from the recorded one, "" when it does not.
func (e Exchange) difference(request *http.Request, body []byte) string {
	if request.Method != e.Method || !sameURL(request.URL, e.URL) {
		return fmt.Sprintf("got %s %s, recorded %s %s", request.Method, request.URL, e.Method, e.URL)
	}
	if len(e.RequestJSON) == 0 {
		return ""
	}
	var got, want any
	if json.Unmarshal(e.RequestJSON, &want) != nil {
		return "the recorded request_json is not JSON"
	}
	if json.Unmarshal(body, &got) != nil || !reflect.DeepEqual(got, want) {
		return fmt.Sprintf("got the body %s, recorded %s", body, e.RequestJSON)
	}
	return ""
}

func sameURL(got *url.URL, recorded string) bool {
	want, err := url.Parse(recorded)
	if err != nil {
		return false
	}
	return got.Scheme == want.Scheme && got.Host == want.Host && got.EscapedPath() == want.EscapedPath() &&
		reflect.DeepEqual(got.Query(), want.Query())
}

// answer is the recorded answer.
func (e Exchange) answer(request *http.Request) (*http.Response, error) {
	if e.failure != nil {
		return nil, e.failure
	}
	content := []byte(e.Text)
	if len(e.JSON) > 0 {
		content = e.JSON
	}
	header := http.Header{}
	for name, value := range e.Header {
		header.Set(name, value)
	}
	return &http.Response{
		StatusCode: e.Status, Status: fmt.Sprintf("%d %s", e.Status, http.StatusText(e.Status)),
		Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1,
		Header: header, Body: io.NopCloser(bytes.NewReader(content)), ContentLength: int64(len(content)), Request: request,
	}, nil
}

// Requests is every request received, as "METHOD url", in order.
func (tape *Tape) Requests() []string {
	tape.mu.Lock()
	defer tape.mu.Unlock()
	requests := make([]string, len(tape.requests))
	for i, request := range tape.requests {
		requests[i] = request.method + " " + request.address.String()
	}
	return requests
}

// received counts the requests that are the one of an exchange.
func (tape *Tape) received(exchange Exchange) int {
	tape.mu.Lock()
	defer tape.mu.Unlock()
	count := 0
	for _, request := range tape.requests {
		if request.method == exchange.Method && sameURL(request.address, exchange.URL) {
			count++
		}
	}
	return count
}

// Problems is every request that was not the recorded one, and the number of exchanges nobody asked for.
func (tape *Tape) Problems() []string {
	tape.mu.Lock()
	defer tape.mu.Unlock()
	problems := append([]string(nil), tape.problems...)
	if unplayed := len(tape.exchanges) - len(tape.requests); unplayed > 0 {
		problems = append(problems, fmt.Sprintf("%d recorded exchanges were never asked for", unplayed))
	}
	return problems
}

func (tape *Tape) credentials() []string {
	tape.mu.Lock()
	defer tape.mu.Unlock()
	return append([]string(nil), tape.sealed...)
}

var _ http.RoundTripper = (*Tape)(nil)
