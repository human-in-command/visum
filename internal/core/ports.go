// The ports are the only way the pure core reaches the outside (ADR 0002): a clock, a configuration, a store, a
// secret holder, a bridge to the owner, a connector and the CLI router are implemented by the other layers and
// injected here. Nothing in this file reads a file, opens a connection, runs SQL or reads the clock: an
// implementation executes, the core decides, and a decision is replayable offline.

package core

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"
)

// Clock is the one source of the current time a rule may see. The core never reads the system clock itself: a
// timestamp is injected, so a decision can be replayed exactly.
type Clock interface {
	Now() time.Time
}

// Config is the read port of the configuration file. A lookup answers the value and whether it was declared; the
// typed lookups answer false when the key is absent or cannot be read as the requested type. Section returns a
// copy: changing it changes nothing.
type Config interface {
	Value(section, key string) (string, bool)
	Bool(section, key string) (bool, bool)
	Int(section, key string) (int, bool)
	Section(section string) map[string]string
}

// MutableConfig is a Config that also writes. Set is the only way a service changes a setting, and an
// implementation persists it the way the configuration file is persisted.
type MutableConfig interface {
	Config
	Set(section, key, value string) error
	Delete(section, key string) bool
}

// Store is the persistence port. Tx runs fn against the store: when fn returns an error the work is rolled back,
// otherwise it is committed. The StoreOps passed to fn is valid for the duration of the call only and must not
// be kept after Tx returns.
type Store interface {
	Tx(ctx context.Context, fn func(StoreOps) error) error
}

// StoreOps is the smallest statement port of the store: execute a statement and read one scalar back. The args
// are the values of the statement, bound by the store implementation, never concatenated into its text.
type StoreOps interface {
	Exec(ctx context.Context, query string, args ...any) (int64, error)
	QueryInt64(ctx context.Context, query string, args ...any) (int64, error)
	QueryString(ctx context.Context, query string, args ...any) (string, error)
}

// SecretStore is the port that hands connector secrets to the core by name. A value it returns is a secret: the
// caller must never log it, print it or put it in a reason. Names returns the declared names only, sorted.
type SecretStore interface {
	Get(name string) (string, bool, error)
	Names() ([]string, error)
}

// redactedValue replaces every secret value in every rendering of a SecretMap: in text, in Go syntax and in JSON.
const redactedValue = "[redacted]"

// SecretMap holds connector secrets by name. The values are unexported and no rendering ever shows one: String,
// GoString and MarshalJSON name the keys and redact every value, so a SecretMap can be logged or included in a
// refusal reason without leaking a secret. Only Get, used by the core at the point of use, returns a value.
type SecretMap struct {
	values map[string]string
}

// NewSecretMap copies entries into a SecretMap. The copy is deep enough that changing the source map afterwards
// changes nothing here.
func NewSecretMap(entries map[string]string) SecretMap {
	m := SecretMap{values: make(map[string]string, len(entries))}
	for name, value := range entries {
		m.values[name] = value
	}
	return m
}

// Get returns the secret named name, and whether it is declared.
func (m SecretMap) Get(name string) (string, bool) {
	value, ok := m.values[name]
	return value, ok
}

// Set declares (or replaces) the secret named name. The struct is copied by value, but the underlying holder is
// shared between copies: Clone first when an independent holder is needed.
func (m SecretMap) Set(name, value string) {
	if m.values == nil {
		return // a zero SecretMap holds nothing and cannot be filled; use NewSecretMap
	}
	m.values[name] = value
}

// Names returns the declared secret names, sorted. Names are not secrets and are safe to show.
func (m SecretMap) Names() []string {
	names := make([]string, 0, len(m.values))
	for name := range m.values {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// Len is the number of declared secrets.
func (m SecretMap) Len() int { return len(m.values) }

// Clone returns an independent copy: setting a secret on one does not change the other.
func (m SecretMap) Clone() SecretMap {
	out := SecretMap{values: make(map[string]string, len(m.values))}
	for name, value := range m.values {
		out.values[name] = value
	}
	return out
}

// redactedEntries is the rendering shared by String and GoString: every name with its value redacted.
func (m SecretMap) redactedEntries() string {
	parts := make([]string, 0, len(m.values))
	for _, name := range m.Names() {
		parts = append(parts, name+"="+redactedValue)
	}
	return strings.Join(parts, ", ")
}

// String names the secrets with every value redacted. It backs %s and %v.
func (m SecretMap) String() string { return "SecretMap(" + m.redactedEntries() + ")" }

// GoString names the secrets with every value redacted. It backs %#v, where the default rendering would print
// the holder itself.
func (m SecretMap) GoString() string { return "SecretMap(" + m.redactedEntries() + ")" }

// MarshalJSON encodes every declared name with its value redacted: a SecretMap in a JSON answer never carries a
// secret in clear.
func (m SecretMap) MarshalJSON() ([]byte, error) {
	redacted := make(map[string]string, len(m.values))
	for name := range m.values {
		redacted[name] = redactedValue
	}
	data, err := json.Marshal(redacted)
	if err != nil {
		return nil, fmt.Errorf("redacted secret map: %w", err)
	}
	return data, nil
}

// Bridge is the one-way port to the owner seen through the bridge (notifications, approval prompts). Sending a
// message decides nothing: a bridge answer is a fact the core judges, never an authorization by itself.
type Bridge interface {
	Notify(ctx context.Context, text string) error
}

// Invocation is one CLI call handed to the router: the command words and the arguments that follow them.
type Invocation struct {
	Object string
	Verb   string
	Args   []string
	JSON   bool
}

// CliRouter is the port of the command dispatch: CanHandle says whether a command is served natively on this
// side, Dispatch runs it. A command the router cannot handle is handed over, never answered by a guess.
type CliRouter interface {
	CanHandle(object, verb string) bool
	Dispatch(ctx context.Context, inv Invocation) error
}

// writeAuthorizationSeal marks an authorization the core itself issued. The type and its value are unexported:
// another package cannot set the seal field of a WriteAuthorization, so it cannot forge a valid one, and the
// zero value is never valid.
type writeAuthorizationSeal string

const writeAuthorizationSealValue writeAuthorizationSeal = "visum.write-authorization.sealed.v1"

// WriteAuthorization is the sealed proof that the core guardrails authorized one outbound write: one action, on one
// target. Only the core issues it, through AuthorizeWrite, after its checks pass; an adapter receives it and presents
// it at the write port, and Permit is the check that port applies. Copying a value copies the authorization: it is a
// capability for the one write it names, nothing more.
type WriteAuthorization struct {
	seal        writeAuthorizationSeal
	subject     string // who the write acts for, as the guardrail recorded it
	preflightID string // the confirmed pre-flight the write presents
	action      string // the action of that pre-flight, one of PreflightActions
	targetRef   string // the one target it may reach: a channel reference, or a Write…Ref value
}

// issueWriteAuthorization seals an authorization. The core calls it only once every guardrail check has passed; any
// fact left empty refuses to seal, and the zero value that comes back is invalid.
func issueWriteAuthorization(preflightID string, write AuthorizedWrite) WriteAuthorization {
	issued := WriteAuthorization{
		seal:        writeAuthorizationSealValue,
		subject:     strings.TrimSpace(write.Subject),
		preflightID: strings.TrimSpace(preflightID),
		action:      strings.TrimSpace(write.Action),
		targetRef:   strings.TrimSpace(write.TargetRef),
	}
	if !issued.Valid() {
		return WriteAuthorization{}
	}
	return issued
}

// Valid reports whether the core issued this authorization. A zero value, and any value another package
// assembled from its exported surface, is invalid. A write port asks Permit, which also checks what was authorized.
func (a WriteAuthorization) Valid() bool {
	return a.seal == writeAuthorizationSealValue && a.subject != "" && a.preflightID != "" &&
		a.action != "" && a.targetRef != ""
}

// Subject is who the authorized write acts for, as the guardrail recorded it at issue time.
func (a WriteAuthorization) Subject() string { return a.subject }

// PreflightID is the confirmed pre-flight the authorized write presents.
func (a WriteAuthorization) PreflightID() string { return a.preflightID }

// Action is the action the write was authorized for.
func (a WriteAuthorization) Action() string { return a.action }

// TargetRef is the one target the write was authorized to reach.
func (a WriteAuthorization) TargetRef() string { return a.targetRef }

// String describes the authorization without its seal.
func (a WriteAuthorization) String() string {
	return fmt.Sprintf("WriteAuthorization(subject=%q, preflight=%q, action=%q, target=%q, valid=%t)",
		a.subject, a.preflightID, a.action, a.targetRef, a.Valid())
}

var (
	_ fmt.Stringer   = SecretMap{}
	_ fmt.GoStringer = SecretMap{}
	_ json.Marshaler = SecretMap{}
	_ fmt.Stringer   = WriteAuthorization{}
)
