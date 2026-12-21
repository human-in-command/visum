// Pure tests of the WhatsApp state read and pairing request, over an in-memory transport.

package whatsapp

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

// connectionBridge answers each "METHOD path" with its body, 404 otherwise, and records the calls and their bodies.
type connectionBridge struct {
	answers map[string]string
	calls   []string
	bodies  []string
}

func (b *connectionBridge) RoundTrip(req *http.Request) (*http.Response, error) {
	call := req.Method + " " + req.URL.Path
	b.calls = append(b.calls, call)
	if req.Body != nil {
		raw, _ := io.ReadAll(req.Body)
		b.bodies = append(b.bodies, string(raw))
	}
	status := http.StatusOK
	body, ok := b.answers[call]
	if !ok {
		status = http.StatusNotFound
	}
	return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
}

func TestConnectionCheck(t *testing.T) {
	const (
		statusCall = "GET /devices/" + testDeviceID + "/status"
		codeCall   = "POST /devices/" + testDeviceID + "/login/code"
		notLogged  = `{"results":{"is_connected":true,"is_logged_in":false}}`
	)
	noDevice := baseSettings()
	delete(noDevice, "WHATSAPP_DEVICE")
	noPhone := baseSettings()
	delete(noPhone, "WHATSAPP_PHONE")
	cases := []struct {
		name      string
		settings  map[string]string
		answers   map[string]string
		stateOnly bool
		calls     []string
		fails     bool
		want      string
	}{
		{name: "state of a paired device", stateOnly: true,
			answers: map[string]string{statusCall: `{"results":{"is_logged_in":true,"jid":"33639980102:4@s.whatsapp.net"}}`},
			calls:   []string{statusCall},
			want:    `"connecte":true,"appareil":"` + testDeviceID + `","jid":"33639980102@s.whatsapp.net","droits":{}}`}, //nolint:misspell // key shared with Python
		{name: "state of every slot", settings: noDevice, stateOnly: true,
			answers: map[string]string{"GET /devices": `{"results":[{"id":"slot-a","state":"disconnected"}]}`},
			calls:   []string{"GET /devices"},
			want:    `"appareils":[{"id":"slot-a","connecte":false,"etat":"disconnected","jid":null}]`},
		{name: "already paired", answers: map[string]string{statusCall: `{"results":{"is_logged_in":true}}`},
			calls: []string{statusCall}, want: `"connecte":true,"appairage":false`},
		{name: "pairing code", answers: map[string]string{statusCall: notLogged,
			codeCall: `{"results":{"pair_code":"ABCD-1234"}}`},
			calls: []string{statusCall, codeCall}, want: `"appairage":true,"code_appairage":"ABCD-1234","consigne":`},
		{name: "pairing on a new slot", settings: noDevice, answers: map[string]string{
			"GET /devices": `{"results":[]}`, "POST /devices": `{"results":{"id":"slot-new"}}`,
			"POST /devices/slot-new/login/code": `{"results":{"pairing_code":"WXYZ-0000"}}`},
			calls: []string{"GET /devices", "POST /devices", "POST /devices/slot-new/login/code"},
			want:  `"code_appairage":"WXYZ-0000"`},
		{name: "no code", answers: map[string]string{statusCall: notLogged, codeCall: `{"results":{}}`},
			calls: []string{statusCall, codeCall}, fails: true},
		{name: "pairing refused", answers: map[string]string{statusCall: notLogged},
			calls: []string{statusCall, codeCall}, fails: true},
		{name: "no phone", settings: noPhone, answers: map[string]string{statusCall: notLogged},
			calls: []string{statusCall}, fails: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			settings := tc.settings
			if settings == nil {
				settings = baseSettings()
			}
			bridge := &connectionBridge{answers: tc.answers}
			conn, err := openWithTransport(t, settings, bridge, nil)
			if err != nil {
				t.Fatalf("open: %v", err)
			}
			got, err := conn.ConnectionCheck(context.Background(), tc.stateOnly, core.NewOrderedObject())
			if !slices.Equal(bridge.calls, tc.calls) {
				t.Errorf("calls = %v, want %v", bridge.calls, tc.calls)
			}
			if tc.fails {
				var failure *core.ConnectorError
				if !errors.As(err, &failure) || failure.Code != core.CodeAuthRequired {
					t.Fatalf("error = %v, want an authentication failure", err)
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
