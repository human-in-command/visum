// The registry of the connectors (ported from `assistant/connecteurs/registre.py`): the one place that turns a name
// into an adapter. The core and the commands name no provider; the entry point registers the adapters it ships, and
// everything else asks here. A registry is a value and not a global: two tests, or two databases, share nothing.

package connectors

import (
	"cmp"
	"context"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

// DefaultConnector is the connector of a configuration that names none: the legacy reading (core.LegacyConnector).
const DefaultConnector = core.LegacyConnector

// Environment is everything an adapter may touch, injected when it is opened. An adapter that needs the hour, a secret
// or the network takes it from here: it reads no environment variable, no file and no clock of its own.
type Environment struct {
	Account    string // the slug of the account, "" for the default one; Secrets is already scoped to it
	Through    string // the slug of the account the call goes through, "" without one: its own limits hold for writes
	Config     core.Config
	Secrets    core.SecretStore
	Tokens     core.TokenStore // scoped as Secrets; nil when the connector has no renewable token
	Clock      core.Clock
	Transport  http.RoundTripper
	Translator *core.Translator
	Sleep      func(ctx context.Context, pause time.Duration) error // nil waits for real
	Reached    bool                                                 // the caller has a reach: a refusal names no account
}

// NewClient is the HTTP client of an adapter in this environment. The adapter gives its own bounds and retry policy;
// the transport, the clock and the wait always come from the environment.
func (e Environment) NewClient(options ClientOptions) (*Client, error) {
	options.Transport, options.Clock, options.Translator, options.Sleep = e.Transport, e.Clock, e.Translator, e.Sleep
	return NewClient(options)
}

// Wait pauses as this environment does: for real when it was given no Sleep.
func (e Environment) Wait(ctx context.Context, pause time.Duration) error {
	if e.Sleep != nil {
		return e.Sleep(ctx, pause)
	}
	return sleepFor(ctx, pause)
}

// Factory opens an adapter in an environment. It reads its settings and makes no call.
type Factory func(Environment) (core.ConnectorRead, error)

// Registry holds the known connectors.
type Registry struct {
	mu           sync.RWMutex
	factories    map[string]Factory
	capabilities map[string]core.ConnectorCapabilities
	only         string // when set, the only connector that can be opened
}

// NewRegistry is an empty registry.
func NewRegistry() *Registry {
	return &Registry{
		factories:    map[string]Factory{},
		capabilities: map[string]core.ConnectorCapabilities{},
	}
}

// Register adds a connector under its stored name. A name is taken once: a second adapter never hides the first.
func (r *Registry) Register(name string, factory Factory, tr *core.Translator) error {
	return r.register(name, factory, nil, tr)
}

// RegisterWithCapabilities adds a connector together with its declared capabilities so callers can inspect them
// (for example, chat support) without opening an account vault.
func (r *Registry) RegisterWithCapabilities(name string, factory Factory, caps core.ConnectorCapabilities,
	tr *core.Translator) error {
	return r.register(name, factory, &caps, tr)
}

func (r *Registry) register(name string, factory Factory, caps *core.ConnectorCapabilities, tr *core.Translator) error {
	name = strings.TrimSpace(name)
	if name == "" || factory == nil {
		return registryFailure(tr.T("msg.registre.connector_without_name"))
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, taken := r.factories[name]; taken {
		return registryFailure("connector “" + name + "” is registered twice")
	}
	r.factories[name] = factory
	if caps != nil {
		r.capabilities[name] = *caps
	}
	return nil
}

// SupportsChats reports whether a registered provider declares chat support. Providers without recorded
// capabilities or not registered here default to true so unknown sources are never silently dropped.
func (r *Registry) SupportsChats(provider string) bool {
	if r == nil {
		return true
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	caps, ok := r.capabilities[strings.TrimSpace(provider)]
	if !ok {
		return true
	}
	return caps.Chats
}

// Names is the known connectors, sorted.
func (r *Registry) Names() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return slices.Sorted(maps.Keys(r.factories))
}

// Lock leaves one connector: a trial database opens the demo and never a real account, whatever an object or an
// account asks for. There is no way back, and a second lock on another name is refused.
func (r *Registry) Lock(name string, tr *core.Translator) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if name == "" {
		return registryFailure(tr.T("msg.registre.connector_without_name"))
	}
	if r.only != "" && r.only != name {
		return lockedFailure(name, r.only, tr)
	}
	r.only = name
	return nil
}

// Open opens a connector by its name; an empty name is the default one, or the one the registry is locked on. An
// adapter that does not answer to its name, or does not do what it declares, is refused.
func (r *Registry) Open(name string, environment Environment) (core.ConnectorRead, error) {
	tr := environment.Translator
	factory, name, err := r.factory(name, tr)
	if err != nil {
		return nil, err
	}
	connector, err := factory(environment)
	if err != nil {
		return nil, err
	}
	if gaps := DeclarationGaps(name, connector); len(gaps) > 0 {
		return nil, registryFailure(tr.T("msg.registre.incomplete_connector",
			core.StringParam("connector", name), core.StringParam("missing", strings.Join(gaps, ", "))))
	}
	return connector, nil
}

func (r *Registry) factory(name string, tr *core.Translator) (Factory, string, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if name == "" {
		name = cmp.Or(r.only, DefaultConnector)
	}
	if r.only != "" && name != r.only {
		return nil, name, lockedFailure(name, r.only, tr)
	}
	factory, known := r.factories[name]
	if !known {
		names := slices.Sorted(maps.Keys(r.factories))
		return nil, name, registryFailure(tr.T("msg.registre.unknown_connector",
			core.StringParam("connector", name), core.StringParam("known", strings.Join(names, ", "))))
	}
	return factory, name, nil
}

// DeclarationGaps is what a connector declares without doing it, or does without declaring it; empty when it is
// consistent. The read port itself is checked by the compiler.
func DeclarationGaps(name string, connector core.ConnectorRead) []string {
	if connector == nil {
		return []string{"ConnectorRead"}
	}
	gaps := []string{}
	declared := connector.Capabilities()
	if declared.Source != name {
		gaps = append(gaps, "capabilities.source="+name)
	}
	if !declared.CanRead {
		gaps = append(gaps, "capabilities.can_read")
	}
	if strings.TrimSpace(declared.Label) == "" {
		gaps = append(gaps, "capabilities.label")
	}
	if _, writes := connector.(core.ConnectorWrite); writes != declared.CanWrite {
		gaps = append(gaps, "ConnectorWrite=capabilities.can_write")
	}
	if declared.CanSend && !declared.CanWrite {
		gaps = append(gaps, "capabilities.can_send without can_write")
	}
	_, marks := connector.(core.ConnectorMarks)
	descriptor, listed := core.ConnectorDescriptorOf(name)
	if marks != (len(declared.Marks) > 0) {
		gaps = append(gaps, "ConnectorMarks=capabilities.marks")
	}
	if listed && !slices.Equal(declared.Marks, descriptor.Marks) {
		gaps = append(gaps, "capabilities.marks=descriptor.marks")
	}
	if declared.Drafts {
		if _, writes := connector.(core.ConnectorMailWrite); !writes {
			gaps = append(gaps, "ConnectorMailWrite")
		}
	}
	return gaps
}

// Ability is a connector seen through one more interface of the core (core.ConnectorWrite, core.ConnectorMailSearch…),
// or a clear refusal when it does not have it (`registre.capacite`). key is the last part of the message that names the
// ability (`label.capacite.<key>`); an unknown one reads "this operation".
func Ability[T any](connector core.ConnectorRead, key string, tr *core.Translator) (T, error) {
	if able, ok := connector.(T); ok {
		return able, nil
	}
	var none T
	name := ""
	if connector != nil {
		name = connector.Capabilities().Source
	}
	return none, core.CapabilityMissingError(name, key, tr)
}

func registryFailure(reason string) error {
	return &core.AppError{Code: core.CodeConfigInvalid, Reason: reason}
}

func lockedFailure(name, only string, tr *core.Translator) error {
	return registryFailure(tr.T("msg.registre.locked", core.StringParam("connector", name), core.StringParam("only", only)))
}
