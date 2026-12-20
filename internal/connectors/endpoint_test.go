package connectors

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

func TestCheckURL(t *testing.T) {
	accepted := []string{
		"https://api.example.com/v1", "https://api.example.com:8443/v1?x=1", " https://api.example.com ",
		"http://localhost:8080", "http://127.0.0.1:1", "http://[::1]:8080", "http://[::ffff:127.0.0.1]",
		"http://gateway.tail.ts.net", "http://LOCALHOST.",
	}
	for _, private := range [][4]byte{{10, 0, 0, 1}, {172, 16, 0, 1}, {192, 168, 1, 1}, {100, 64, 0, 1}} {
		accepted = append(accepted, "http://"+dotted(private))
	}
	for _, raw := range accepted {
		if _, err := CheckURL(raw, nil); err != nil {
			t.Errorf("%s is refused: %v", raw, err)
		}
	}
	refused := []string{
		"", "api.example.com", "ftp://api.example.com", "https://", "https://api.example.com:port",
		"https://api.example.com:70000", "http://api.example.com", "http://ts.net", "http://.ts.net",
		"http://example.com.ts.net.example.com", "http://[2001:db8::1]",
		"https://user:secret-value@api.example.com",
	}
	for _, public := range [][4]byte{{172, 32, 0, 1}, {100, 128, 0, 1}, {203, 0, 113, 1}} {
		refused = append(refused, "http://"+dotted(public))
	}
	for _, raw := range refused {
		_, err := CheckURL(raw, nil)
		var failure *core.ConnectorError
		if !errors.As(err, &failure) || failure.Code != core.CodeConfigInvalid {
			t.Errorf("%q: got %v, want config_invalid", raw, err)
			continue
		}
		if strings.Contains(err.Error(), "secret-value") {
			t.Errorf("the refusal quotes a credential: %v", err)
		}
	}
}

func dotted(address [4]byte) string {
	parts := make([]string, len(address))
	for i, part := range address {
		parts[i] = strconv.Itoa(int(part))
	}
	return strings.Join(parts, ".")
}

func TestSafeURLDropsWhatCarriesSecrets(t *testing.T) {
	address, err := url.Parse("https://user:secret@api.example.com:8443/me/a%2Fb?token=secret#secret")
	if err != nil {
		t.Fatal(err)
	}
	if got, want := safeURL(address), "https://api.example.com:8443/me/a%2Fb"; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

func TestProxyIsNeverUsedForAPrivateHost(t *testing.T) {
	proxy := &url.URL{Scheme: "http", Host: "proxy.example.com:3128"}
	choose := proxyFor(func(*http.Request) (*url.URL, error) { return proxy, nil })
	for raw, want := range map[string]*url.URL{
		"https://api.example.com/": proxy,
		"http://localhost:8080/":   nil,
		"https://gw.tail.ts.net/":  nil,
	} {
		address, err := url.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := choose(&http.Request{URL: address}); err != nil || got != want {
			t.Errorf("%s: got %v (%v), want %v", raw, got, err, want)
		}
	}
}
