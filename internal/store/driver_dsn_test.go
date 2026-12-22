package store

import (
	"strings"
	"testing"
)

func TestFileDSNCarriesThePragmas(t *testing.T) {
	cases := map[string]string{
		"/data/visum.db":  "file:/data/visum.db?" + pragmaQuery,
		"/a b/c?d#e%f.db": "file:/a%20b/c%3Fd%23e%25f.db?" + pragmaQuery,
	}
	for path, want := range cases {
		if got := FileDSN(path); got != want {
			t.Errorf("FileDSN(%q) = %q, want %q", path, got, want)
		}
	}
	for _, pragma := range []string{"_pragma=busy_timeout(30000)", "_pragma=journal_mode(WAL)", "_pragma=foreign_keys(1)"} {
		if !strings.Contains(FileDSN("/x.db"), pragma) {
			t.Errorf("the DSN lacks %s", pragma)
		}
	}
}
