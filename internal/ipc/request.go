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

// Only the language and the client key (#673, so no key on the command line) may cross.
// Names of files or directories are refused: a client would redirect the server with them.
// VISUM_SERVED_BY_SOCKET and VISUM_SERVED_PEER_UID are never allowed: they must not be spoofable. A VISUM_ prefix alone grants nothing.
var allowedEnv = []string{"VISUM_LANG", "ASSISTANT_LANG", "VISUM_CLIENT_KEY"}

var (
	ErrStdinTooLarge = errors.New("ipc: standard input too large")
	ErrEnvNotAllowed = errors.New("ipc: environment variable not allowed")
	ErrNotUTF8       = errors.New("ipc: argument or environment value is not valid UTF-8")
)

type Request struct {
	Args  []string
	Stdin []byte
	Env   map[string]string
	// Set by the server's kernel, never sent nor read over the wire.
	Peer Peer
}

// Known is false where the system does not tell: the other fields then mean nothing.
type Peer struct {
	Known bool
	UID   uint32
	GID   uint32
	PID   int32
}

type wireRequest struct {
	Args  []string          `json:"args"`
	Stdin []byte            `json:"stdin,omitempty"`
	Env   map[string]string `json:"env,omitempty"`
}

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
