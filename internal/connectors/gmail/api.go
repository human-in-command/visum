// Google REST transport and error mapping (ported from `assistant/connecteurs/gmail/api.py`): bearer injection,
// single 401 refresh on reads, single-attempt writes, Google 403 rateLimitExceeded normalization to 429, and safe
// error classification.

package gmail

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/core"
)

const (
	gmailHost = "gmail.googleapis.com"
	gmailRoot = "https://" + gmailHost + "/gmail/v1/users/me"

	calendarHost = "www.googleapis.com"
	calendarRoot = "https://" + calendarHost + "/calendar/v3"

	// maxAnswerBytes covers large MIME payloads and base64-encoded attachments.
	maxAnswerBytes = 64 << 20
	maxPeekBytes   = 64 << 10
)

type apiClient struct {
	http     *connectors.Client
	tokens   *connectors.TokenKeeper
	tr       *core.Translator
	throttle *throttle
	stats    *callStats
}

type throttle struct {
	mu      sync.Mutex
	seen    bool
	longest float64
}

func (t *throttle) note(header http.Header) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.seen = true
	if wait, err := strconv.ParseFloat(strings.TrimSpace(header.Get("Retry-After")), 64); err == nil && wait > t.longest {
		t.longest = wait
	}
}

func (t *throttle) forget() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.seen, t.longest = false, 0
}

func (t *throttle) wait() *float64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.longest == 0 {
		return nil
	}
	longest := t.longest
	return &longest
}

// throttleWatch records response statuses for statistics and maps Google's 403 rateLimitExceeded to HTTP 429 so read
// retries and backoff apply uniformly. OAuth token calls are excluded from API call statistics.
type throttleWatch struct {
	next     http.RoundTripper
	throttle *throttle
	stats    *callStats
}

// RoundTrip implements http.RoundTripper.
func (w throttleWatch) RoundTrip(request *http.Request) (*http.Response, error) {
	response, err := w.next.RoundTrip(request)
	if err != nil {
		return nil, err
	}
	if response.StatusCode == http.StatusForbidden {
		normalizeRateLimit403(response)
	}
	if request.URL.String() != tokenURL {
		w.stats.answered(response.StatusCode)
	}
	if response.StatusCode == http.StatusTooManyRequests &&
		(strings.EqualFold(request.URL.Host, gmailHost) || strings.EqualFold(request.URL.Host, calendarHost)) {
		w.throttle.note(response.Header)
	}
	return response, nil
}

func normalizeRateLimit403(response *http.Response) {
	if response.Body == nil {
		return
	}
	peek, err := io.ReadAll(io.LimitReader(response.Body, maxPeekBytes+1))
	_ = response.Body.Close()
	if err != nil {
		response.Body = io.NopCloser(bytes.NewReader(peek))
		return
	}
	if int64(len(peek)) <= maxPeekBytes && isGoogleRateLimit(peek) {
		response.StatusCode = http.StatusTooManyRequests
		response.Status = strconv.Itoa(http.StatusTooManyRequests) + " " + http.StatusText(http.StatusTooManyRequests)
	}
	response.Body = io.NopCloser(bytes.NewReader(peek))
}

func isGoogleRateLimit(body []byte) bool {
	var payload googleErrorBody
	if json.Unmarshal(body, &payload) != nil {
		return false
	}
	for _, entry := range payload.Error.Errors {
		if entry.Reason == "rateLimitExceeded" || entry.Reason == "userRateLimitExceeded" {
			return true
		}
	}
	return false
}

type googleErrorBody struct {
	Error struct {
		Status  string `json:"status"`
		Message string `json:"message"`
		Errors  []struct {
			Reason string `json:"reason"`
		} `json:"errors"`
	} `json:"error"`
}

func (a *apiClient) get(ctx context.Context, path string, out any) error {
	return a.getUpTo(ctx, path, 0, out)
}

func (a *apiClient) getUpTo(ctx context.Context, path string, maxBytes int64, out any) error {
	return a.getFrom(ctx, gmailRoot, gmailHost, path, maxBytes, out)
}

func (a *apiClient) getCalendar(ctx context.Context, path string, out any) error {
	return a.getFrom(ctx, calendarRoot, calendarHost, path, 0, out)
}

func (a *apiClient) getFrom(ctx context.Context, root, host, path string, maxBytes int64, out any) error {
	request, err := a.buildRequest(http.MethodGet, root, host, path, nil, maxBytes)
	if err != nil {
		return err
	}
	response, err := a.send(ctx, request, func(authorized connectors.Request) (*connectors.Response, error) {
		return a.http.DoJSON(ctx, authorized, out)
	})
	if err != nil {
		return err
	}
	if len(bytes.TrimSpace(response.Body)) == 0 {
		return a.http.UnreadableReply(request, response.Status)
	}
	return nil
}

// writeGmail sends a single non-retried write request to Gmail.
func (a *apiClient) writeGmail(ctx context.Context, method, path string, body any) (*connectors.Response, error) {
	return a.writeTo(ctx, gmailRoot, gmailHost, method, path, body)
}

// writeCalendar sends a single non-retried write request to Google Calendar.
func (a *apiClient) writeCalendar(ctx context.Context, method, path string, body any) (*connectors.Response, error) {
	return a.writeTo(ctx, calendarRoot, calendarHost, method, path, body)
}

func (a *apiClient) writeTo(ctx context.Context, root, host, method, path string, body any) (*connectors.Response, error) {
	var encoded []byte
	if body != nil {
		var err error
		if encoded, err = json.Marshal(body); err != nil {
			return nil, &core.ConnectorError{Code: core.CodeExternal, Reason: "the write could not be encoded: nothing was sent"}
		}
	}
	request, err := a.buildRequest(method, root, host, path, encoded, 0)
	if err != nil {
		return nil, err
	}
	if encoded != nil {
		request.ContentType = "application/json"
	}
	request.Header = http.Header{"Accept": {"application/json"}}
	if request.Credential, err = a.tokens.Credential(ctx); err != nil {
		return nil, certain(err)
	}
	response, err := a.http.Do(ctx, request)
	if err != nil {
		return nil, googleFailure(err, response)
	}
	return response, nil
}

func (a *apiClient) buildRequest(method, root, host, address string, body []byte, maxBytes int64) (connectors.Request, error) {
	if strings.HasPrefix(address, "/") {
		address = root + address
	}
	parsed, err := connectors.CheckURL(address, a.tr)
	if err != nil {
		return connectors.Request{}, err
	}
	if parsed.Scheme != "https" || !strings.EqualFold(parsed.Host, host) {
		return connectors.Request{}, &core.ConnectorError{
			Code:   core.CodeExternal,
			Reason: "Google request points outside " + host + ": it was not sent",
		}
	}
	return connectors.Request{Method: method, URL: address, Body: body, MaxBytes: maxBytes}, nil
}

func (a *apiClient) send(
	ctx context.Context,
	request connectors.Request,
	call func(connectors.Request) (*connectors.Response, error),
) (*connectors.Response, error) {
	var err error
	if request.Credential, err = a.tokens.Credential(ctx); err != nil {
		return nil, err
	}
	response, err := call(request)
	if response != nil && response.Status == http.StatusUnauthorized {
		a.stats.retracted()
		if request.Credential, err = a.tokens.Replace(ctx, request.Credential); err != nil {
			return nil, err
		}
		response, err = call(request)
	}
	if err != nil {
		return nil, googleFailure(err, response)
	}
	return response, nil
}

func certain(err error) *core.ConnectorError {
	told := &core.ConnectorError{Code: core.CodeExternal, Reason: err.Error()}
	var failure *core.ConnectorError
	if errors.As(err, &failure) {
		copyErr := *failure
		told = &copyErr
	}
	if told.Code == core.CodeWriteUncertain {
		told.Code = core.CodeExternal
	}
	if told.Status >= http.StatusInternalServerError {
		told.Status = 0
	}
	return told
}

func replyOf[T any](response *connectors.Response) T {
	var answer, none T
	if response == nil || json.Unmarshal(response.Body, &answer) != nil {
		return none
	}
	return answer
}

func googleFailure(err error, response *connectors.Response) error {
	var failure *core.ConnectorError
	if response == nil || !errors.As(err, &failure) {
		return err
	}
	var payload googleErrorBody
	if json.Unmarshal(response.Body, &payload) != nil {
		return err
	}
	told := *failure
	codes := []string{}
	for _, entry := range payload.Error.Errors {
		if code := providerCode(entry.Reason); code != "" {
			codes = append(codes, code)
		}
	}
	if status := providerCode(payload.Error.Status); status != "" {
		codes = append(codes, status)
	}
	codes = slices.Compact(codes)
	if len(codes) > 0 {
		told.RemoteCode = codes[0]
		told.Reason += " (" + strings.Join(codes, ", ") + ")"
	}
	return &told
}

var codePattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.]{0,79}$`)

func providerCode(text string) string {
	if codePattern.MatchString(text) {
		return text
	}
	return ""
}

func hasStatus(err error, statuses ...int) bool {
	var failure *core.ConnectorError
	return errors.As(err, &failure) && slices.Contains(statuses, failure.Status)
}
