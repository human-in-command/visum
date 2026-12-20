// The HTTP client the adapters share (ported from `assistant/connecteurs/rest.py` and the reading half of
// `assistant/connecteurs/m365/graph.py`). One request in, one answer or one classified failure out: no redirection is
// followed, no cookie is kept, the answer is bounded, and a write is sent once.

package connectors

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"sync/atomic"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

// The default bounds of a request.
const (
	DefaultTimeout  = 30 * time.Second
	DefaultMaxBytes = 10 << 20

	// maxErrorBytes bounds the body kept of an error answer: enough for the code of the provider.
	maxErrorBytes = 64 << 10
	userAgent     = "visum"
)

// ClientOptions builds a Client. Transport is required: there is no default, so that nothing reaches the network by
// omission. The other zero values are the defaults, and the zero Retry never sends a read twice.
type ClientOptions struct {
	Transport  http.RoundTripper
	Clock      core.Clock
	Translator *core.Translator
	Timeout    time.Duration // the longest silence of an exchange
	MaxBytes   int64         // the largest answer
	Retry      RetryPolicy
	// Sleep waits between two attempts of a read; nil waits for real.
	Sleep func(ctx context.Context, pause time.Duration) error
}

// Client sends the requests of one adapter.
type Client struct{ options ClientOptions }

// NewClient checks the options and fills the defaults.
func NewClient(options ClientOptions) (*Client, error) {
	if options.Transport == nil || options.Clock == nil {
		return nil, errors.New("a connector client needs a transport and a clock")
	}
	if options.Timeout <= 0 {
		options.Timeout = DefaultTimeout
	}
	if options.MaxBytes <= 0 {
		options.MaxBytes = DefaultMaxBytes
	}
	if options.Sleep == nil {
		options.Sleep = sleepFor
	}
	return &Client{options: options}, nil
}

// Request is one call. Any method but GET and HEAD is a write, sent once and classified as one, unless ReadOnly says
// that the call changes nothing a person can see: a search, a token renewal.
type Request struct {
	Method      string
	URL         string
	Header      http.Header // never the credential
	Credential  Credential
	Body        []byte
	ContentType string
	ReadOnly    bool
	HidePath    bool          // the path names the organization of the owner: an error tells the host only
	Timeout     time.Duration // zero: the one of the client
	MaxBytes    int64         // zero: the one of the client
}

func (r Request) isWrite() bool {
	return !r.ReadOnly && r.Method != http.MethodGet && r.Method != http.MethodHead
}

// target is the address of the request as an error may show it.
func (r Request) target(address *url.URL) string {
	if r.HidePath {
		address = &url.URL{Scheme: address.Scheme, Host: address.Host}
	}
	return safeURL(address)
}

// Response is one answer, read whole.
type Response struct {
	Status int
	Header http.Header
	Body   []byte
}

// Do sends a request. A failure is a *core.ConnectorError. When the provider answered with an error status, the
// response comes with it: an adapter reads its own error code there. The body of a provider is never put in a reason.
func (c *Client) Do(ctx context.Context, request Request) (*Response, error) {
	address, err := CheckURL(request.URL, c.options.Translator)
	if err != nil {
		return nil, err
	}
	for name := range request.Header {
		if http.CanonicalHeaderKey(name) == authorizationHeader {
			return nil, &core.ConnectorError{Code: core.CodeExternal,
				Reason: "a connector request sets its authorization header by hand: nothing was sent"}
		}
	}
	call := exchange{target: request.target(address), write: request.isWrite(), tr: c.options.Translator}
	for attempt := 1; ; attempt++ {
		response, failure := c.send(ctx, request, address.String(), call)
		if failure == nil {
			return response, nil
		}
		pause, again := c.options.Retry.pause(call.write, failure, attempt)
		if !again || c.options.Sleep(ctx, pause) != nil {
			return response, failure
		}
	}
}

// DoJSON sends a request and decodes the answer in out (nil to ignore it). An empty answer leaves out as it is. An
// answer that is not the expected JSON is a failure, uncertain for a write.
func (c *Client) DoJSON(ctx context.Context, request Request, out any) (*Response, error) {
	request.Header = request.Header.Clone()
	if request.Header == nil {
		request.Header = http.Header{}
	}
	if request.Header.Get("Accept") == "" {
		request.Header.Set("Accept", "application/json")
	}
	if request.ContentType == "" && request.Body != nil {
		request.ContentType = "application/json"
	}
	response, err := c.Do(ctx, request)
	if err != nil || out == nil || len(bytes.TrimSpace(response.Body)) == 0 {
		return response, err
	}
	if json.Unmarshal(response.Body, out) != nil {
		return response, c.UnreadableReply(request, response.Status)
	}
	return response, nil
}

// UnreadableReply is the failure of an answer that does not hold what the adapter needs, such as the id of the message
// it created: for a write, its state is then uncertain.
func (c *Client) UnreadableReply(request Request, status int) error {
	call := exchange{target: "?", write: request.isWrite(), tr: c.options.Translator}
	if address, err := CheckURL(request.URL, c.options.Translator); err == nil {
		call.target = request.target(address)
	}
	return call.unreadable(status)
}

// send runs one attempt. The failure is nil, never a nil error in an interface.
func (c *Client) send(ctx context.Context, request Request, address string, call exchange) (*Response, *core.ConnectorError) {
	timeout := request.Timeout
	if timeout <= 0 {
		timeout = c.options.Timeout
	}
	ctx, guard, release := guardStall(ctx, timeout)
	defer release()
	// A connection that was made is the last point where it is sure that nothing left.
	var connected atomic.Bool
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{GotConn: func(httptrace.GotConnInfo) { connected.Store(true) }})

	outgoing, err := buildRequest(ctx, request, address, guard)
	if err != nil {
		return nil, &core.ConnectorError{Code: core.CodeConfigInvalid, Reason: c.options.Translator.T("msg.rest.invalid_url")}
	}
	// The transport is called directly: http.Client would follow redirections, with the credential.
	answer, err := c.options.Transport.RoundTrip(outgoing)
	if err != nil {
		return nil, call.networkFailure(ctx, err, connected.Load())
	}
	defer func() { _ = answer.Body.Close() }()

	response := &Response{Status: answer.StatusCode, Header: answer.Header}
	body := guard.watch(answer.Body)
	if failure := call.statusFailure(answer.StatusCode, answer.Header, c.options.Clock.Now); failure != nil {
		// The status already tells the failure: a body that cannot be read adds nothing.
		response.Body, _ = io.ReadAll(io.LimitReader(body, maxErrorBytes))
		return response, failure
	}
	limit := request.MaxBytes
	if limit <= 0 {
		limit = c.options.MaxBytes
	}
	response.Body, err = io.ReadAll(io.LimitReader(body, limit+1))
	if err != nil {
		return nil, call.networkFailure(ctx, err, true)
	}
	if int64(len(response.Body)) > limit {
		return nil, call.tooLarge(answer.StatusCode, limit)
	}
	return response, nil
}

// buildRequest is the request as it leaves. Its body is watched, so that a long upload counts as progress.
func buildRequest(ctx context.Context, request Request, address string, guard *stallGuard) (*http.Request, error) {
	var body io.Reader
	if request.Body != nil {
		body = guard.watch(bytes.NewReader(request.Body))
	}
	outgoing, err := http.NewRequestWithContext(ctx, request.Method, address, body)
	if err != nil {
		return nil, err
	}
	if request.Body != nil {
		outgoing.ContentLength = int64(len(request.Body))
		if len(request.Body) == 0 {
			outgoing.Body = http.NoBody
		}
	}
	for name, values := range request.Header {
		outgoing.Header[http.CanonicalHeaderKey(name)] = append([]string(nil), values...)
	}
	if request.ContentType != "" {
		outgoing.Header.Set("Content-Type", request.ContentType)
	}
	outgoing.Header.Set("User-Agent", userAgent)
	request.Credential.apply(outgoing.Header)
	return outgoing, nil
}
