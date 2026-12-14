package main

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/human-in-command/visum/bridges/gmessages/internal/bridge"
)

func TestCLIVersionHelpAndGuards(t *testing.T) {
	var out, errBuf bytes.Buffer
	if code := runCLI([]string{"--version"}, nil, &out, &errBuf); code != 0 {
		t.Fatalf("--version exit = %d, want 0", code)
	}
	if !strings.Contains(out.String(), bridge.ServiceName) {
		t.Errorf("--version output = %q", out.String())
	}

	out.Reset()
	errBuf.Reset()
	if code := runCLI([]string{"--help"}, nil, &out, &errBuf); code != 0 {
		t.Fatalf("--help exit = %d, want 0", code)
	}
	if !strings.Contains(out.String(), "pair") || !strings.Contains(out.String(), "reauth") || !strings.Contains(out.String(), "serve") {
		t.Errorf("--help output missing subcommands: %q", out.String())
	}

	// Refuse non-loopback listen address before touching anything else.
	out.Reset()
	errBuf.Reset()
	if code := runCLI([]string{"serve", "--listen", "0.0.0.0:8765"}, nil, &out, &errBuf); code != 2 {
		t.Fatalf("non-loopback serve exit = %d, want 2 (stderr=%q)", code, errBuf.String())
	}

	// Refuse starting without a Bearer auth token.
	t.Setenv(bridge.TokenEnvVar, "")
	out.Reset()
	errBuf.Reset()
	if code := runCLI([]string{"serve", "--listen", "127.0.0.1:8765"}, nil, &out, &errBuf); code != 2 {
		t.Fatalf("missing auth token serve exit = %d, want 2 (stderr=%q)", code, errBuf.String())
	}

	// Refuse pair and reauth without --cookies-file.
	out.Reset()
	errBuf.Reset()
	if code := runCLI([]string{"pair"}, nil, &out, &errBuf); code != 2 {
		t.Fatalf("pair without cookies exit = %d, want 2", code)
	}
	out.Reset()
	errBuf.Reset()
	if code := runCLI([]string{"reauth"}, nil, &out, &errBuf); code != 2 {
		t.Fatalf("reauth without cookies exit = %d, want 2", code)
	}

	// token-gen --out writes a 64-hex-char 0600 file.
	tokPath := filepath.Join(t.TempDir(), "bridge.token")
	out.Reset()
	errBuf.Reset()
	if code := runCLI([]string{"token-gen", "--out", tokPath}, nil, &out, &errBuf); code != 0 {
		t.Fatalf("token-gen --out exit = %d (stderr=%q)", code, errBuf.String())
	}
	raw, err := os.ReadFile(tokPath)
	if err != nil {
		t.Fatalf("read generated token: %v", err)
	}
	if len(strings.TrimSpace(string(raw))) != 64 {
		t.Errorf("generated token len = %d, want 64", len(strings.TrimSpace(string(raw))))
	}
	if runtime.GOOS != "windows" {
		fi, err := os.Stat(tokPath)
		if err != nil {
			t.Fatalf("stat token: %v", err)
		}
		if fi.Mode().Perm() != 0o600 {
			t.Errorf("token file mode = %04o, want 0600", fi.Mode().Perm())
		}
	}
}
