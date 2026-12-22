package smsgateway

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

// withHealthy answers the gateway health as passing and hands every other request to next.
func withHealthy(next stubRoundTripper) stubRoundTripper {
	return func(req *http.Request) (*http.Response, error) {
		if req.URL.Path == "/health" {
			return jsonResponse(200, map[string]any{"status": "pass"}), nil
		}
		return next(req)
	}
}

func TestFailedHealth(t *testing.T) {
	cases := []struct {
		name, body, detail string
		failing            bool
	}{
		{"pass", `{"status":"pass","checks":{"battery:level":{"status":"fail"}}}`, "", false},
		{"warn", `{"status":"warn"}`, "", false},
		{"not an object", `[]`, "", false},
		{"fail without checks", `{"status":"fail"}`, "fail", true},
		{"fail names the failing checks, sorted, without values",
			`{"status":"FAIL","checks":{"messages:failed":{"status":"fail","observedValue":3},` +
				`"battery:level":{"status":"fail","observedValue":4},"connection:status":{"status":"pass"}}}`,
			"fail (battery:level, messages:failed)", true},
	}
	for _, tc := range cases {
		detail, failing := failedHealth([]byte(tc.body))
		if detail != tc.detail || failing != tc.failing {
			t.Errorf("%s: got (%q, %t), want (%q, %t)", tc.name, detail, failing, tc.detail, tc.failing)
		}
	}
}

func TestCollectReadsTheHealthFirst(t *testing.T) {
	inbox := []map[string]any{{"id": "sms-1", "sender": testNadiaTel, "contentPreview": "Hi", "createdAt": "2026-12-10T09:30:00Z"}}
	open := func(health func() *http.Response, paths *[]string) *Connector {
		conn, err := openWithTransport(t, baseSettings(), stubRoundTripper(func(req *http.Request) (*http.Response, error) {
			*paths = append(*paths, req.URL.Path)
			if req.URL.Path == "/health" {
				return health(), nil
			}
			return jsonResponse(200, inbox), nil
		}), nil)
		if err != nil {
			t.Fatal(err)
		}
		return conn
	}
	ctx := context.Background()

	// A failing phone is a warning; the inbox is still read.
	var paths []string
	col, err := open(func() *http.Response {
		return jsonResponse(200, map[string]any{"status": "fail", "checks": map[string]any{"battery:level": map[string]any{"status": "fail"}}})
	}, &paths).Collect(ctx, core.CollectRequest{})
	if err != nil || len(col.Messages) != 1 || len(col.Warnings) != 1 || !strings.Contains(col.Warnings[0], "battery:level") {
		t.Fatalf("expected the inbox read and one health warning, got %+v, %v", col, err)
	}
	if len(paths) < 2 || paths[0] != "/health" || paths[1] != "/inbox" {
		t.Fatalf("expected the health read before the inbox, got %v", paths)
	}

	// A refused health read fails the pass with its code, and the inbox is not read.
	paths = nil
	_, err = open(func() *http.Response { return jsonResponse(http.StatusUnauthorized, map[string]any{}) }, &paths).
		Collect(ctx, core.CollectRequest{})
	var ce *core.ConnectorError
	if !errors.As(err, &ce) || ce.Code != core.CodeAuthRequired || len(paths) != 1 {
		t.Fatalf("expected auth_required after the health read only, got %v (paths %v)", err, paths)
	}

	// A gateway without a health route is read as before, without a warning.
	paths = nil
	col, err = open(func() *http.Response { return jsonResponse(http.StatusNotFound, map[string]any{}) }, &paths).
		Collect(ctx, core.CollectRequest{})
	if err != nil || len(col.Messages) != 1 || len(col.Warnings) != 0 {
		t.Fatalf("expected a plain pass without a health route, got %+v, %v", col, err)
	}
}
