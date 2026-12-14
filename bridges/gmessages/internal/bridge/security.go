// Security primitives for the Google Messages bridge: loopback binding enforcement, mandatory Bearer token
// validation, owner-only (0600) file storage, cookie parsing, and E.164 / idempotency-key validation.
package bridge

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

// MinTokenBytes is the minimum accepted length for the mandatory Bearer authentication token.
const MinTokenBytes = 16

// TokenEnvVar is the environment variable name checked when --token-file is not supplied.
const TokenEnvVar = "GMESSAGES_BRIDGE_TOKEN"

// RequiredGoogleCookies lists the Google cookies required for Gaia emoji pairing.
var RequiredGoogleCookies = []string{"SID", "HSID", "OSID", "SSID", "APISID", "SAPISID"}

// ValidateLoopbackAddr checks that addr has an explicit host and port where the host is strictly loopback
// (127.0.0.0/8, ::1, or localhost). It refuses wildcards (0.0.0.0, ::, empty host), LAN IPs, and external hostnames.
func ValidateLoopbackAddr(addr string) (string, error) {
	trimmed := strings.TrimSpace(addr)
	if trimmed == "" {
		return "", errors.New("listen address is required")
	}
	host, portStr, err := net.SplitHostPort(trimmed)
	if err != nil {
		return "", fmt.Errorf("invalid listen address: %w", err)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port < 0 || port > 65535 {
		return "", errors.New("invalid listen port")
	}
	cleanHost := strings.TrimSpace(host)
	if cleanHost == "" {
		return "", errors.New("wildcard listen address is forbidden; use 127.0.0.1 or ::1")
	}
	if strings.EqualFold(cleanHost, "localhost") {
		return net.JoinHostPort("127.0.0.1", portStr), nil
	}
	ip, err := netip.ParseAddr(cleanHost)
	if err != nil {
		return "", errors.New("listen host must be a loopback address (127.0.0.1, ::1, or localhost)")
	}
	ip = ip.Unmap()
	if !ip.IsLoopback() {
		return "", errors.New("listen host must be loopback only (127.0.0.1 or ::1)")
	}
	return net.JoinHostPort(ip.String(), portStr), nil
}

// IsLoopbackHostHeader reports whether an HTTP Host header targets strictly a loopback host
// (127.0.0.0/8, ::1, or localhost), rejecting DNS-rebinding hostnames, wildcards, and non-loopback IPs.
func IsLoopbackHostHeader(hostHeader string) bool {
	trimmed := strings.TrimSpace(hostHeader)
	if trimmed == "" || strings.ContainsAny(trimmed, " \t\r\n/\\@") {
		return false
	}
	var host string
	if strings.HasPrefix(trimmed, "[") {
		if strings.HasSuffix(trimmed, "]") {
			host = trimmed[1 : len(trimmed)-1]
		} else {
			h, _, err := net.SplitHostPort(trimmed)
			if err != nil {
				return false
			}
			host = h
		}
	} else if strings.Contains(trimmed, ":") {
		h, _, err := net.SplitHostPort(trimmed)
		if err != nil {
			return false
		}
		host = h
	} else {
		host = trimmed
	}
	if host == "" {
		return false
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return false
	}
	return ip.Unmap().IsLoopback()
}

// CheckPrivateFileMode refuses files readable or writable by group or others on Unix systems.
func CheckPrivateFileMode(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("secret file must be a regular file")
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("file permissions %04o are too open; owner-only (0600) required", info.Mode().Perm())
	}
	return nil
}

// LoadAuthToken loads the mandatory Bearer token from tokenFile (enforcing 0600 on Unix) or fallbackEnv.
// Refuses empty or short tokens (< MinTokenBytes) so the bridge never starts without authentication.
func LoadAuthToken(tokenFile, fallbackEnv string) (string, error) {
	var raw string
	if strings.TrimSpace(tokenFile) != "" {
		if err := CheckPrivateFileMode(tokenFile); err != nil {
			return "", fmt.Errorf("token file check failed: %w", err)
		}
		data, err := os.ReadFile(tokenFile)
		if err != nil {
			return "", fmt.Errorf("read token file: %w", err)
		}
		raw = string(data)
	} else {
		raw = fallbackEnv
	}
	token := strings.TrimSpace(raw)
	if token == "" {
		return "", fmt.Errorf("bridge auth token is required (--token-file or %s)", TokenEnvVar)
	}
	if len(token) < MinTokenBytes {
		return "", fmt.Errorf("bridge auth token must be at least %d bytes", MinTokenBytes)
	}
	if strings.ContainsAny(token, "\r\n\t ") {
		return "", errors.New("bridge auth token must not contain whitespace")
	}
	return token, nil
}

// VerifyBearerHeader validates an HTTP Authorization header against expectedToken in constant time.
func VerifyBearerHeader(authHeader, expectedToken string) bool {
	if expectedToken == "" {
		return false
	}
	prefix, provided, ok := strings.Cut(authHeader, " ")
	if !ok || !strings.EqualFold(prefix, "Bearer") {
		return false
	}
	provided = strings.TrimSpace(provided)
	if len(provided) != len(expectedToken) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(provided), []byte(expectedToken)) == 1
}

// GenerateToken produces a 32-byte cryptographically random hex token (64 hex chars).
func GenerateToken() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

// WritePrivateFile writes data atomically to path with 0600 permissions.
// When the parent directory does not yet exist, it is created with 0700 permissions; pre-existing
// directories are left untouched so shared locations are never unexpectedly chmodded.
func WritePrivateFile(path string, data []byte) error {
	dir := filepath.Dir(path)
	_, statErr := os.Stat(dir)
	dirExisted := statErr == nil
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if !dirExisted && runtime.GOOS != "windows" {
		if err := os.Chmod(dir, 0o700); err != nil {
			return err
		}
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if runtime.GOOS != "windows" {
		if err := tmp.Chmod(0o600); err != nil {
			_ = tmp.Close()
			return err
		}
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return err
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(path, 0o600); err != nil {
			return err
		}
	}
	cleanup = false
	return nil
}

// ParseGoogleCookies parses Google cookies from either a JSON object or a Cookie header string,
// and validates that all RequiredGoogleCookies are present. Error messages never include cookie values.
func ParseGoogleCookies(raw []byte) (map[string]string, error) {
	s := strings.TrimSpace(string(raw))
	if s == "" {
		return nil, errors.New("cookies input is empty")
	}
	m := make(map[string]string)
	if strings.HasPrefix(s, "{") {
		if err := json.Unmarshal([]byte(s), &m); err != nil {
			return nil, errors.New("cookies JSON is malformed")
		}
	} else {
		if strings.HasPrefix(strings.ToLower(s), "cookie:") {
			s = s[len("cookie:"):]
		}
		for _, part := range strings.Split(s, ";") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			k, v, ok := strings.Cut(part, "=")
			if ok {
				key := strings.TrimSpace(k)
				val := strings.TrimSpace(v)
				if key != "" && val != "" {
					m[key] = val
				}
			}
		}
	}
	var missing []string
	for _, req := range RequiredGoogleCookies {
		if strings.TrimSpace(m[req]) == "" {
			missing = append(missing, req)
		}
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("missing required Google cookies: %s", strings.Join(missing, ", "))
	}
	return m, nil
}

// ValidateIdempotencyKey checks that key is non-empty printable ASCII ([A-Za-z0-9._:-]) of length 1..255.
func ValidateIdempotencyKey(key string) bool {
	if len(key) == 0 || len(key) > 255 {
		return false
	}
	for i := 0; i < len(key); i++ {
		c := key[i]
		isAlpha := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
		isDigit := c >= '0' && c <= '9'
		isPunct := c == '.' || c == '_' || c == '-' || c == ':'
		if !isAlpha && !isDigit && !isPunct {
			return false
		}
	}
	return true
}

// ValidateE164 checks a strict E.164 phone number (+[1-9][0-9]{6,14}).
func ValidateE164(phone string) bool {
	if len(phone) < 8 || len(phone) > 16 || phone[0] != '+' {
		return false
	}
	if phone[1] < '1' || phone[1] > '9' {
		return false
	}
	for i := 2; i < len(phone); i++ {
		if phone[i] < '0' || phone[i] > '9' {
			return false
		}
	}
	return true
}
