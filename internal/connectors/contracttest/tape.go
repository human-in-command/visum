// An adapter writes no failure test of its own: the suite derives every failure.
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
	URL         string            `json:"url"`
	RequestJSON json.RawMessage   `json:"request_json,omitempty"` // compared by meaning; absent: the body is not checked
	Status      int               `json:"status"`
	Header      map[string]string `json:"header,omitempty"`
	JSON        json.RawMessage   `json:"json,omitempty"`
	Text        string            `json:"text,omitempty"`
	// Commits marks the request after which the write has left: the send, not the draft before it.
	Commits bool `json:"commits,omitempty"`

	failure error
}

var (
	errSilence     error = silence{}
	errCut               = io.ErrUnexpectedEOF
	errUnreachable       = &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")}
)

type silence struct{}

func (silence) Error() string   { return "i/o timeout" }
func (silence) Timeout() bool   { return true }
func (silence) Temporary() bool { return true }

var errOffTape = errors.New("contracttest: this request is not on the tape")

// It never dials.
type Tape struct {
	mu        sync.Mutex
	exchanges []Exchange
	after     *Exchange // the answer to every request past the end, nil to refuse them
	requests  []received
	sealed    []string
	problems  []string
}

type received struct {
	method  string
	address *url.URL
}

func NewTape(exchanges ...Exchange) *Tape { return &Tape{exchanges: exchanges} }

// An unknown key, or a header that carries a credential, fails the test.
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

func (tape *Tape) Requests() []string {
	tape.mu.Lock()
	defer tape.mu.Unlock()
	requests := make([]string, len(tape.requests))
	for i, request := range tape.requests {
		requests[i] = request.method + " " + request.address.String()
	}
	return requests
}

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
