// What a client asks the server to run: arguments, standard input and the few environment variables that may
// cross the boundary, with the pure encoding and the refusals applied on both ends.

package ipc

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"
)

// MaxStdin is the largest standard input a request may carry (4 MiB).
const MaxStdin = 4 << 20

// allowedEnv is the closed list of variables a client may hand to the server: the two that choose the language
// of the answers (VISUM_LANG, and its older name ASSISTANT_LANG), and the client key of protected mode
// (VISUM_CLIENT_KEY, #673) so a socket client can authenticate without putting the key on its command line.
// Everything else stays the server's own. The other variables the CLI reads name files or directories
// (ASSISTANT_CONF, ASSISTANT_DB, ASSISTANT_PIECES, ASSISTANT_ECRITURES_LOG, ASSISTANT_GMAIL_DIR, VISUM_IMAP_ENV,
// VISUM_SOCKET, HOME, XDG_*) and would let a client redirect the server; TZ may name a file too. The
// server-internal VISUM_SERVED_BY_SOCKET and VISUM_SERVED_PEER_UID are never allowed: they tell the child who
// is calling, as the server's kernel said it, and must not be spoofable over the wire. A VISUM_ prefix alone
// therefore grants nothing.
var allowedEnv = []string{"VISUM_LANG", "ASSISTANT_LANG", "VISUM_CLIENT_KEY"}

// Refusals of a request.
var (
	ErrStdinTooLarge = errors.New("ipc: standard input too large")
	ErrEnvNotAllowed = errors.New("ipc: environment variable not allowed")
	ErrNotUTF8       = errors.New("ipc: argument or environment value is not valid UTF-8")
)

// Request is one CLI call.
type Request struct {
	Args  []string
	Stdin []byte
	// Env holds allow-listed variables only, see FilterEnv.
	Env map[string]string
	// Peer is who is calling, as the server's kernel says. It is never sent nor read over the wire.
	Peer Peer
}

// Peer is the identity of the process at the other end of the socket. Known is false where the system does
// not tell (anything but Linux, or a connection that is not a Unix socket); the other fields then mean nothing.
type Peer struct {
	Known bool
	UID   uint32
	GID   uint32
	PID   int32
}

// wireRequest is the JSON payload of a request frame.
type wireRequest struct {
	Args  []string          `json:"args"`
	Stdin []byte            `json:"stdin,omitempty"`
	Env   map[string]string `json:"env,omitempty"`
}

// FilterEnv keeps the allow-listed entries of an environment given as os.Environ gives it.
func FilterEnv(environ []string) map[string]string {
	out := map[string]string{}
	for _, entry := range environ {
		key, value, found := strings.Cut(entry, "=")
		if found && slices.Contains(allowedEnv, key) {
			out[key] = value
		}
	}
	return out
}

// checkRequest applies the limits of a request.
func checkRequest(req wireRequest) error {
	if len(req.Stdin) > MaxStdin {
		return fmt.Errorf("%w: %d bytes, limit %d", ErrStdinTooLarge, len(req.Stdin), MaxStdin)
	}
	for _, arg := range req.Args {
		if !utf8.ValidString(arg) {
			return ErrNotUTF8
		}
	}
	for key, value := range req.Env {
		if !slices.Contains(allowedEnv, key) {
			return fmt.Errorf("%w: %q", ErrEnvNotAllowed, key)
		}
		if !utf8.ValidString(value) {
			return ErrNotUTF8
		}
	}
	return nil
}

// EncodeRequest renders the payload of a request frame. Peer is left out.
func EncodeRequest(req Request) ([]byte, error) {
	wire := wireRequest{Args: req.Args, Stdin: req.Stdin, Env: req.Env}
	if err := checkRequest(wire); err != nil {
		return nil, err
	}
	payload, err := json.Marshal(wire)
	if err != nil {
		return nil, fmt.Errorf("ipc: encode the request: %w", err)
	}
	if len(payload) > MaxRequestFrame {
		return nil, fmt.Errorf("%w: request of %d bytes, limit %d", ErrFrameTooLarge, len(payload), MaxRequestFrame)
	}
	return payload, nil
}

// DecodeRequest reads the payload of a request frame and applies the same refusals as EncodeRequest.
func DecodeRequest(payload []byte) (Request, error) {
	var wire wireRequest
	if err := json.Unmarshal(payload, &wire); err != nil {
		return Request{}, fmt.Errorf("%w: request: %w", ErrBadFrame, err)
	}
	if err := checkRequest(wire); err != nil {
		return Request{}, err
	}
	return Request{Args: wire.Args, Stdin: wire.Stdin, Env: wire.Env}, nil
}
