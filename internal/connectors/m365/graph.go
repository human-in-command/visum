// The reads of Microsoft Graph (ported from the reading half of `assistant/connecteurs/m365/graph.py`): one request
// with the token of the owner, renewed once when Graph refuses it, and the pages of a list. The waits of a read that is
// throttled or meets a server error are those of connectors.RetryPolicy.

package m365

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/core"
)

const (
	graphHost = "graph.microsoft.com"
	graphRoot = "https://" + graphHost + "/v1.0"
	// maxAnswerBytes is larger than the default of a client: a page holds up to fifty mails with their HTML body.
	maxAnswerBytes = 64 << 20
)

// insufficientPrivileges is the cause Graph gives some refusals of Teams in its sentence and not in its code. The owner
// needs it to know what to ask their administrator for.
const insufficientPrivileges = "InsufficientPrivileges"

// graphClient sends the reads of one account.
type graphClient struct {
	http     *connectors.Client
	tokens   *connectors.TokenKeeper
	tr       *core.Translator
	throttle *throttle
	stats    *callStats
	// permit refuses a request above the levels chosen for the account; nil permits all.
	permit func(method, address string) error
}

// allowed is what permit says of a request.
func (g *graphClient) allowed(request connectors.Request) error {
	if g.permit == nil {
		return nil
	}
	return g.permit(request.Method, request.URL)
}

// throttle is what Graph said of its limits during a pass, even to a read that was then sent again: the optional reads of
// the pass stop there.
type throttle struct {
	mu      sync.Mutex
	seen    bool
	longest float64 // the longest wait asked in seconds, 0 when none was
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

// limited says whether Graph answered a 429.
func (t *throttle) limited() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.seen
}

// wait is the longest wait Graph asked for, nil when it gave none.
func (t *throttle) wait() *float64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.longest == 0 {
		return nil
	}
	longest := t.longest
	return &longest
}

// throttleWatch notes every answer on its way to the client, which hides the ones it sends a read again after. The
// sign-in is no read of the account: it is left out.
type throttleWatch struct {
	next     http.RoundTripper
	throttle *throttle
	stats    *callStats
}

// RoundTrip implements http.RoundTripper.
func (w throttleWatch) RoundTrip(request *http.Request) (*http.Response, error) {
	response, err := w.next.RoundTrip(request)
	if err == nil && !strings.HasPrefix(request.URL.String(), loginRoot) {
		w.stats.answered(response.StatusCode)
	}
	if err == nil && response.StatusCode == http.StatusTooManyRequests && strings.EqualFold(request.URL.Host, graphHost) {
		w.throttle.note(response.Header)
	}
	return response, err
}

// page is one page of a Graph list.
type page[T any] struct {
	Value    *[]T   `json:"value"` // nil when the answer is not a list
	NextLink string `json:"@odata.nextLink"`
}

// get reads address in out: a path under graphRoot, or the whole address of a next page. The query is sent as it is
// written: Graph refuses some requests whose `$` and commas are encoded. An answer without a body is a failure.
func (g *graphClient) get(ctx context.Context, address string, header http.Header, out any) error {
	return g.getUpTo(ctx, address, header, 0, out)
}

// getUpTo is get with its own bound on the answer (zero: the one of the client).
func (g *graphClient) getUpTo(ctx context.Context, address string, header http.Header, maxBytes int64, out any) error {
	request, err := g.read(address, header)
	if err != nil {
		return err
	}
	request.MaxBytes = maxBytes
	// A whole address is a next page Graph gave: it belongs to the part of the read that gave it, whatever its form
	// (`/me/mailFolders('inbox')/messages`), and that read was permitted.
	if strings.HasPrefix(address, "/") {
		if err := g.allowed(request); err != nil {
			return err
		}
	}
	response, err := g.send(ctx, request, func(authorized connectors.Request) (*connectors.Response, error) {
		return g.http.DoJSON(ctx, authorized, out)
	})
	if err != nil {
		return err
	}
	if len(strings.TrimSpace(string(response.Body))) == 0 {
		return g.http.UnreadableReply(request, response.Status)
	}
	return nil
}

// getBytes reads a content that is not JSON (`…/$value`), maxBytes at most.
func (g *graphClient) getBytes(ctx context.Context, address string, maxBytes int64) (*connectors.Response, error) {
	request, err := g.read(address, nil)
	if err != nil {
		return nil, err
	}
	request.MaxBytes = maxBytes
	if err := g.allowed(request); err != nil {
		return nil, err
	}
	return g.send(ctx, request, func(authorized connectors.Request) (*connectors.Response, error) {
		return g.http.Do(ctx, authorized)
	})
}

// send runs a read with the token of the owner, renewed once when Graph refuses it.
func (g *graphClient) send(ctx context.Context, request connectors.Request,
	call func(connectors.Request) (*connectors.Response, error)) (*connectors.Response, error) {
	var err error
	if request.Credential, err = g.tokens.Credential(ctx); err != nil {
		return nil, err
	}
	response, err := call(request)
	if response != nil && response.Status == http.StatusUnauthorized {
		g.stats.retracted()
		if request.Credential, err = g.tokens.Replace(ctx, request.Credential); err != nil {
			return nil, err
		}
		response, err = call(request)
	}
	if err != nil {
		return nil, graphFailure(err, response)
	}
	return response, nil
}

// read is the request of an address. The token of the owner goes to Graph alone: a next page elsewhere is refused.
func (g *graphClient) read(address string, header http.Header) (connectors.Request, error) {
	if strings.HasPrefix(address, "/") {
		address = graphRoot + address
	}
	parsed, err := connectors.CheckURL(address, g.tr)
	if err != nil {
		return connectors.Request{}, err
	}
	if parsed.Scheme != "https" || !strings.EqualFold(parsed.Host, graphHost) {
		return connectors.Request{}, &core.ConnectorError{Code: core.CodeExternal,
			Reason: "Graph gave the address of a next page outside " + graphHost + ": it was not read"}
	}
	return connectors.Request{Method: http.MethodGet, URL: address, Header: header}, nil
}

// getPage reads one page of a list. An answer that is not a list is a failure, never an empty page.
func getPage[T any](ctx context.Context, g *graphClient, address string, header http.Header) ([]T, string, error) {
	var answer page[T]
	if err := g.get(ctx, address, header, &answer); err != nil {
		return nil, "", err
	}
	if answer.Value == nil {
		request, err := g.read(address, header)
		if err != nil {
			return nil, "", err
		}
		return nil, "", g.http.UnreadableReply(request, http.StatusOK)
	}
	return *answer.Value, answer.NextLink, nil
}

// getPages follows a list from address, maxPages at most. truncated says that more was left to read.
func getPages[T any](ctx context.Context, g *graphClient, address string, maxPages int, header http.Header) (items []T, truncated bool, err error) {
	items = []T{}
	for read := 0; address != "" && read < maxPages; read++ {
		values, next, err := getPage[T](ctx, g, address, header)
		if err != nil {
			return nil, false, err
		}
		items, address = append(items, values...), next
	}
	return items, address != "", nil
}

// graphFailure adds to a failure the code Graph gave. Its sentence is never quoted: it can repeat what was asked.
func graphFailure(err error, response *connectors.Response) error {
	var failure *core.ConnectorError
	if response == nil || !errors.As(err, &failure) {
		return err
	}
	var answer struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
			Inner   struct {
				Code string `json:"code"`
			} `json:"innerError"`
		} `json:"error"`
	}
	if json.Unmarshal(response.Body, &answer) != nil {
		return err
	}
	told := *failure
	told.RemoteCode = providerCode(answer.Error.Code)
	codes := []string{told.RemoteCode, providerCode(answer.Error.Inner.Code)}
	if strings.Contains(answer.Error.Message, insufficientPrivileges) {
		codes = append(codes, insufficientPrivileges)
	}
	codes = slices.DeleteFunc(codes, func(code string) bool { return code == "" })
	if codes = slices.Compact(codes); len(codes) > 0 {
		told.Reason += " (" + strings.Join(codes, ", ") + ")"
	}
	return &told
}

var codePattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.]{0,79}$`)

// providerCode is a code as a reason may quote it, "" when the text is a sentence or anything else.
func providerCode(text string) string {
	if codePattern.MatchString(text) {
		return text
	}
	return ""
}

// escapeID writes an identifier in a path (`19:…@unq.gbl.spaces`, the base64 id of a mail): everything but `:` and `@`
// is encoded (`graph.quoter`).
func escapeID(id string) string {
	return strings.NewReplacer("+", "%20", "%3A", ":", "%40", "@").Replace(url.QueryEscape(id))
}
