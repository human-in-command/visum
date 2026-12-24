package core

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"
)

// The core never reads the system clock itself: a timestamp is injected, so decisions replay exactly.
type Clock interface {
	Now() time.Time
}

// Typed lookups answer false when the key is absent or unreadable as that type.
// Section returns a copy: changing it changes nothing.
type Config interface {
	Value(section, key string) (string, bool)
	Bool(section, key string) (bool, bool)
	Int(section, key string) (int, bool)
	Section(section string) map[string]string
}

type MutableConfig interface {
	Config
	Set(section, key, value string) error
	Delete(section, key string) bool
}

// The StoreOps passed to fn must not be kept after Tx returns.
type Store interface {
	Tx(ctx context.Context, fn func(StoreOps) error) error
}

// Args are bound by the store, never concatenated into the statement text.
type StoreOps interface {
	Exec(ctx context.Context, query string, args ...any) (int64, error)
	QueryInt64(ctx context.Context, query string, args ...any) (int64, error)
	QueryString(ctx context.Context, query string, args ...any) (string, error)
}

// A returned value is a secret: never logged, printed or put in a reason.
type SecretStore interface {
	Get(name string) (string, bool, error)
	Names() ([]string, error)
}

const redactedValue = "[redacted]"

// Values are unexported and never rendered: String, GoString and MarshalJSON redact them, so a SecretMap
// can be logged or put in a refusal reason. Only Get returns a value.
type SecretMap struct {
	values map[string]string
}

func NewSecretMap(entries map[string]string) SecretMap {
	m := SecretMap{values: make(map[string]string, len(entries))}
	for name, value := range entries {
		m.values[name] = value
	}
	return m
}

func (m SecretMap) Get(name string) (string, bool) {
	value, ok := m.values[name]
	return value, ok
}

// The holder is shared between copies: Clone first when an independent one is needed.
func (m SecretMap) Set(name, value string) {
	if m.values == nil {
		return // a zero SecretMap holds nothing and cannot be filled; use NewSecretMap
	}
	m.values[name] = value
}

// Names are not secrets and are safe to show.
func (m SecretMap) Names() []string {
	names := make([]string, 0, len(m.values))
	for name := range m.values {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func (m SecretMap) Len() int { return len(m.values) }

func (m SecretMap) Clone() SecretMap {
	out := SecretMap{values: make(map[string]string, len(m.values))}
	for name, value := range m.values {
		out.values[name] = value
	}
	return out
}

func (m SecretMap) redactedEntries() string {
	parts := make([]string, 0, len(m.values))
	for _, name := range m.Names() {
		parts = append(parts, name+"="+redactedValue)
	}
	return strings.Join(parts, ", ")
}

func (m SecretMap) String() string { return "SecretMap(" + m.redactedEntries() + ")" }

// Redacted for %#v too: the default rendering would print the holder itself.
func (m SecretMap) GoString() string { return "SecretMap(" + m.redactedEntries() + ")" }

// A SecretMap in a JSON answer never carries a secret in clear.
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

// A bridge answer is a fact the core judges, never an authorization by itself.
type Bridge interface {
	Notify(ctx context.Context, text string) error
}

type Invocation struct {
	Object string
	Verb   string
	Args   []string
	JSON   bool
}

// A command the router cannot handle is handed over, never answered by a guess.
type CliRouter interface {
	CanHandle(object, verb string) bool
	Dispatch(ctx context.Context, inv Invocation) error
}

// Unexported, so another package cannot set the seal and forge a valid authorization; the zero value is never valid.
type writeAuthorizationSeal string

const writeAuthorizationSealValue writeAuthorizationSeal = "visum.write-authorization.sealed.v1"

// Only the core issues it, after its checks pass. Copying copies the authorization:
// a capability for the one write it names, nothing more.
type WriteAuthorization struct {
	seal        writeAuthorizationSeal
	subject     string
	preflightID string
	action      string
	targetRef   string
}

// Called only once every guardrail check has passed; an empty fact refuses to seal.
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

// A zero value, or one another package assembled, is invalid. A write port asks Permit, which also checks what was authorized.
func (a WriteAuthorization) Valid() bool {
	return a.seal == writeAuthorizationSealValue && a.subject != "" && a.preflightID != "" &&
		a.action != "" && a.targetRef != ""
}

func (a WriteAuthorization) Subject() string { return a.subject }

func (a WriteAuthorization) PreflightID() string { return a.preflightID }

func (a WriteAuthorization) Action() string { return a.action }

func (a WriteAuthorization) TargetRef() string { return a.targetRef }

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
