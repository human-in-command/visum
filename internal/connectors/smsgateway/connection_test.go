// Pure tests of the live SMS Gateway connection check, over an in-memory transport.

package smsgateway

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

func TestConnectionCheck(t *testing.T) {
	cases := []struct {
		name    string
		answers map[string]int
		body    string
		paths   []string
		code    string
		want    string
	}{
		{name: "healthy", answers: map[string]int{"/health": 200}, body: `{"status":"pass","version":"1"}`,
			paths: []string{"/health"}, want: `"sante":{"status":"pass","version":"1"}`},
		{name: "no health route", answers: map[string]int{"/health": 404, "/inbox": 200}, body: `[]`,
			paths: []string{"/health", "/inbox"}, want: `"sante":{}`},
		{name: "failing", answers: map[string]int{"/health": 200}, body: `{"status":"FAIL"}`,
			paths: []string{"/health"}, code: core.CodeExternal},
		{name: "refused credentials", answers: map[string]int{"/health": 401}, body: `{}`,
			paths: []string{"/health"}, code: core.CodeAuthRequired},
		{name: "unreadable", answers: map[string]int{"/health": 200}, body: `<html>`,
			paths: []string{"/health"}, code: core.CodeExternal},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var paths []string
			transport := stubRoundTripper(func(req *http.Request) (*http.Response, error) {
				paths = append(paths, req.URL.Path)
				return &http.Response{StatusCode: tc.answers[req.URL.Path], Header: http.Header{},
					Body: io.NopCloser(strings.NewReader(tc.body))}, nil
			})
			conn, err := openWithTransport(t, baseSettings(), transport, nil)
			if err != nil {
				t.Fatalf("open: %v", err)
			}
			rights := core.NewOrderedObject(core.Field{Key: "envoi", Value: core.StringValue("direct")})
			got, err := conn.ConnectionCheck(context.Background(), false, rights)
			paths = slices.Compact(paths) // the client may replay a read
			if !slices.Equal(paths, tc.paths) {
				t.Errorf("paths = %v, want %v", paths, tc.paths)
			}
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
			if err != nil || !strings.Contains(string(raw), tc.want) || !strings.Contains(string(raw), `"envoi":"direct","sante"`) {
				t.Errorf("answer = %s (%v), want it to hold %s", raw, err, tc.want)
			}
		})
	}
}
