package gmessages

import (
	"errors"
	"testing"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/core"
)

func TestBridgePhoneCodesKeepTheirOwnName(t *testing.T) {
	cases := map[string]string{
		`{"ok":false,"error":{"code":"phone_unreachable","message":"x","certain":true}}`: "phone_unreachable",
		`{"ok":false,"error":{"code":"phone_timeout","message":"x","certain":true}}`:     "phone_timeout",
		`{"ok":false,"error":{"code":"bridge_disconnected","message":"x"}}`:              "",
		`{"ok":false,"error":{"code":"rate_limited","retry_after":30}}`:                  "",
		`{"ok":false}`: "",
		`not json`:     "",
		``:             "",
	}
	for body, want := range cases {
		if got := bridgePhoneCode([]byte(body)); got != want {
			t.Errorf("bridgePhoneCode(%s) = %q, want %q", body, got, want)
		}
	}
}

func TestAPhoneFailureTakesItsBridgeCodeAndKeepsTheRest(t *testing.T) {
	timeout := &connectors.Response{Status: 504, Body: []byte(`{"ok":false,"error":{"code":"phone_timeout"}}`)}
	failure := &core.ConnectorError{Code: core.CodeExternal, Status: 504, Reason: "HTTP 504"}
	got := phoneFailure(failure, timeout)
	var ce *core.ConnectorError
	if !errors.As(got, &ce) || ce.Code != "phone_timeout" || ce.Status != 504 || ce.Reason != "HTTP 504" {
		t.Fatalf("the bridge code replaces the generic one, the status and the reason stay: %+v", got)
	}

	other := &connectors.Response{Status: 502, Body: []byte(`{"ok":false,"error":{"code":"upstream_error"}}`)}
	untouched := &core.ConnectorError{Code: core.CodeExternal, Status: 502}
	if got := phoneFailure(untouched, other); !errors.Is(got, untouched) {
		t.Fatalf("a failure that is not about the phone is kept as it is: %+v", got)
	}
	if got := phoneFailure(nil, timeout); got != nil {
		t.Fatalf("no failure stays no failure: %v", got)
	}
}

// A phone that does not answer is a plain failure of a best-effort read, as an external one is: the chat metadata and
// the attachment lookups leave the message without it instead of failing the whole read. Any other code stays fatal.
func TestAPhoneOutageIsAPlainFailureOfABestEffortRead(t *testing.T) {
	for _, code := range []string{core.CodeExternal, core.CodePhoneTimeout, core.CodePhoneUnreachable} {
		if !isPlainFailure(&core.ConnectorError{Code: code}) {
			t.Errorf("%s is a plain failure of a best-effort read", code)
		}
	}
	for _, code := range []string{core.CodeAuthRequired, core.CodeRateLimited, core.CodeWriteUncertain} {
		if isPlainFailure(&core.ConnectorError{Code: code}) {
			t.Errorf("%s stays fatal", code)
		}
	}
}
