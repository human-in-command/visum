package gmessages

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

func TestConnectionCheckPhoneRespondingFalseWhenDisconnected(t *testing.T) {
	cases := []struct {
		name   string
		status string
	}{
		{name: "disconnected", status: `"state":"disconnected","paired":true,"logged_in":true,"connected":false`},
		{name: "connecting", status: `"state":"connecting","paired":true,"logged_in":true,"connected":false`},
		{name: "revoked", status: `"state":"revoked","paired":true,"logged_in":true,"connected":true,"session_revoked":true`},
		{name: "unpaired", status: `"state":"unpaired","paired":false,"logged_in":false,"connected":false`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			transport := stubRoundTripper(func(req *http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: http.StatusOK, Header: http.Header{},
					Body: io.NopCloser(strings.NewReader(`{"results":{` + tc.status + `,"phone_responding":true}}`))}, nil
			})
			conn, err := openWithTransport(t, baseSettings(), transport, nil)
			if err != nil {
				t.Fatalf("open: %v", err)
			}
			got, err := conn.ConnectionCheck(context.Background(), true, core.NewOrderedObject())
			if err != nil {
				t.Fatalf("check: %v", err)
			}
			raw, err := json.Marshal(got)
			if err != nil || !strings.Contains(string(raw), `"connecte":false`) ||
				!strings.Contains(string(raw), `"phone_responding":false`) ||
				!strings.Contains(string(raw), `"phone_state":"unknown"`) {
				t.Errorf("answer = %s (%v), want connecte false, phone_responding false, phone_state unknown", raw, err)
			}
		})
	}
}

func TestConnectionCheck(t *testing.T) {
	const ready = `"state":"connected","paired":true,"logged_in":true,"connected":true,"phone_responding":true`
	cases := []struct {
		name      string
		status    string
		stateOnly bool
		code      string
		want      string
	}{
		{name: "connected", status: `{` + ready + `,"sims":[{"phone_number":"` + testOwnerTel + `"}],"is_default_sms_app":false}`,
			want: `"connecte":true,"bridge_state":"connected","paired":true,"phone_responding":true,"phone_state":"responding",` +
				`"bridge_read_only":false,"sims":["` + testOwnerTel + `"],"droits":{},"default_sms_app":false}`},
		{name: "connected with explicit phone_state", status: `{` + ready + `,"phone_state":"responding"}`,
			want: `"connecte":true,"bridge_state":"connected","paired":true,"phone_responding":true,"phone_state":"responding"`},
		{name: "unpaired", status: `{"state":"unpaired"}`, code: core.CodeAuthRequired},
		{name: "revoked", status: `{` + ready + `,"session_revoked":true}`, code: core.CodeAuthRequired},
		{name: "phone unreachable", status: `{"state":"connected","paired":true,"logged_in":true,"connected":true}`,
			code: core.CodeExternal},
		{name: "phone unreachable state", status: `{"state":"connected","paired":true,"logged_in":true,"connected":true,"phone_state":"unreachable"}`,
			stateOnly: true, want: `"connecte":false,"bridge_state":"connected","paired":true,"phone_responding":false,"phone_state":"unreachable"`},
		{name: "contradictory phone_state from bridge", status: `{"state":"connected","paired":true,"logged_in":true,"connected":true,"phone_responding":false,"phone_state":"responding"}`,
			stateOnly: true, want: `"connecte":false,"bridge_state":"connected","paired":true,"phone_responding":false,"phone_state":"unreachable"`},
		{name: "state of an unpaired bridge", status: `{"state":"unpaired"}`, stateOnly: true,
			want: `"connecte":false,"bridge_state":"unpaired","paired":false,"phone_responding":false,"phone_state":"unknown"`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			transport := stubRoundTripper(func(req *http.Request) (*http.Response, error) {
				if req.Method != http.MethodGet || req.URL.Path != "/status" {
					t.Errorf("request = %s %s", req.Method, req.URL.Path)
				}
				return &http.Response{StatusCode: http.StatusOK, Header: http.Header{},
					Body: io.NopCloser(strings.NewReader(`{"results":` + tc.status + `}`))}, nil
			})
			conn, err := openWithTransport(t, baseSettings(), transport, nil)
			if err != nil {
				t.Fatalf("open: %v", err)
			}
			got, err := conn.ConnectionCheck(context.Background(), tc.stateOnly, core.NewOrderedObject())
			if tc.code != "" {
				var failure *core.ConnectorError
				if !errors.As(err, &failure) || failure.Code != tc.code {
					t.Fatalf("error = %v, want code %s", err, tc.code)
				}
				return
			}
			if err != nil {
				t.Fatalf("check: %v", err)
			}
			raw, err := json.Marshal(got)
			if err != nil || !strings.Contains(string(raw), tc.want) {
				t.Errorf("answer = %s (%v), want it to hold %s", raw, err, tc.want)
			}
		})
	}
}
