// Pure tests of the IMAP_AUTHSERV_ID setting (visum#870): read from the settings secret, trimmed and lowercased,
// and empty when absent. No server and no store: the connector is built, never dialed.

package imap

import (
	"encoding/json"
	"testing"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/connectors/contracttest"
)

func TestTheAuthServIDSettingIsReadTrimmedAndLowercased(t *testing.T) {
	cases := []struct {
		name  string
		value *string
		want  string
	}{
		{name: "absent", value: nil, want: ""},
		{name: "named", value: strPtr("mx.example.test"), want: "mx.example.test"},
		{name: "padded and capitalised", value: strPtr("  MX.Example.Test "), want: "mx.example.test"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			settings := baseIMAPSettings("brouillon")
			if tc.value != nil {
				settings["IMAP_AUTHSERV_ID"] = *tc.value
			}
			encoded, err := json.Marshal(settings)
			if err != nil {
				t.Fatalf("marshal settings: %v", err)
			}
			conn, err := NewFactory()(connectors.Environment{
				Secrets: contracttest.Secrets{Name: string(encoded)},
				Clock:   contracttest.Clock{},
			})
			if err != nil {
				t.Fatalf("open connector: %v", err)
			}
			adapter, ok := conn.(*Adapter)
			if !ok {
				t.Fatalf("connector type %T", conn)
			}
			if adapter.cfg.authServID != tc.want {
				t.Errorf("authserv-id = %q, want %q", adapter.cfg.authServID, tc.want)
			}
		})
	}
}

func strPtr(s string) *string { return &s }
