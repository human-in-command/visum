package connectors

import (
	"net/netip"
	"net/url"
	"strconv"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

const tailnetSuffix = ".ts.net"

// Carrier-grade NAT range (RFC 6598), which Tailscale gives its machines.
var sharedAddressSpace = netip.PrefixFrom(netip.AddrFrom4([4]byte{100, 64, 0, 0}), 10)

// Clear HTTP is allowed to these hosts only, and no proxy is used to reach them.
func privateHost(host string) bool {
	name := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
	if name == "localhost" {
		return true
	}
	if strings.HasSuffix(name, tailnetSuffix) && !strings.HasPrefix(name, ".") {
		return true
	}
	address, err := netip.ParseAddr(name)
	if err != nil {
		return false
	}
	if address.Is6() && !address.Is4In6() {
		return address.IsLoopback()
	}
	address = address.Unmap()
	return address.IsLoopback() || address.IsPrivate() || sharedAddressSpace.Contains(address)
}

// The refusal never quotes the address, which may hold a credential.
func CheckURL(raw string, tr *core.Translator) (*url.URL, error) {
	refuse := func(reason string) (*url.URL, error) {
		return nil, &core.ConnectorError{Code: core.CodeConfigInvalid, Reason: reason}
	}
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Hostname() == "" || !validPort(parsed) ||
		(parsed.Scheme != "https" && parsed.Scheme != "http") {
		return refuse(tr.T("msg.rest.invalid_url"))
	}
	if parsed.User != nil {
		return refuse(tr.M("msg.rest.credentials_in_url"))
	}
	if parsed.Scheme == "http" && !privateHost(parsed.Hostname()) {
		return refuse(tr.T("msg.rest.https_required", core.StringParam("hote", parsed.Hostname())))
	}
	return parsed, nil
}

func validPort(address *url.URL) bool {
	if address.Port() == "" {
		return true
	}
	_, err := strconv.ParseUint(address.Port(), 10, 16)
	return err == nil
}

// safeURL is an address as an error may show it: no credential, no query and no fragment, where tokens travel.
func safeURL(address *url.URL) string {
	return (&url.URL{Scheme: address.Scheme, Host: address.Host, Path: address.Path, RawPath: address.RawPath}).String()
}
