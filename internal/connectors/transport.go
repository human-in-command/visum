// Standard library only, with the operating system's certificates. Built once by the entry point: nothing else opens a connection.
// So a test that injects a double is offline by construction.

package connectors

import (
	"crypto/tls"
	"net"
	"net/http"
	"net/url"
	"time"
)

// The time an answer may take belongs to each request: see ClientOptions.Timeout.
const (
	connectTimeout      = 10 * time.Second
	handshakeTimeout    = 10 * time.Second
	keepAliveInterval   = 30 * time.Second
	idleTimeout         = 30 * time.Second
	maxResponseHeader   = 1 << 20
	maxIdlePerHost      = 4
	continueWaitTimeout = time.Second
)

func NewTransport() http.RoundTripper {
	dialer := &net.Dialer{Timeout: connectTimeout, KeepAlive: keepAliveInterval}
	return &http.Transport{
		Proxy:                  proxyFor(http.ProxyFromEnvironment),
		DialContext:            dialer.DialContext,
		TLSClientConfig:        &tls.Config{MinVersion: tls.VersionTLS12}, // no RootCAs: the store of the system
		TLSHandshakeTimeout:    handshakeTimeout,
		ExpectContinueTimeout:  continueWaitTimeout,
		IdleConnTimeout:        idleTimeout,
		MaxIdleConnsPerHost:    maxIdlePerHost,
		MaxResponseHeaderBytes: maxResponseHeader,
		ForceAttemptHTTP2:      true,
	}
}

// A private host is reached directly: a self-hosted gateway may speak clear HTTP, and a proxy would read its password.
func proxyFor(environment func(*http.Request) (*url.URL, error)) func(*http.Request) (*url.URL, error) {
	return func(request *http.Request) (*url.URL, error) {
		if privateHost(request.URL.Hostname()) {
			return nil, nil
		}
		return environment(request)
	}
}
