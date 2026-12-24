// Opening the connector of one account from a command. It is the only place of cmd/visum that knows which adapters are
// ported to Go; a command that needs a connector asks for it here and decides itself what it does of a refusal.

package main

import (
	"errors"
	"sync"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/connectors/demo"
	"github.com/human-in-command/visum/internal/connectors/gmail"
	"github.com/human-in-command/visum/internal/connectors/gmessages"
	"github.com/human-in-command/visum/internal/connectors/imap"
	"github.com/human-in-command/visum/internal/connectors/m365"
	"github.com/human-in-command/visum/internal/connectors/smsgateway"
	"github.com/human-in-command/visum/internal/connectors/whatsapp"
	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// newConnectorRegistry registers every adapter shipped with Visum. A connector missing from it is unknown: opening it
// is refused with the list of the known ones (`Registry.Names`). A trial database (`trial`) locks the
// registry on the demo connector: it never reaches a real account, and no caller can forget it.
func newConnectorRegistry(tr *core.Translator, trial bool) (*connectors.Registry, error) {
	registry := connectors.NewRegistry()
	for _, register := range []func(*connectors.Registry, *core.Translator) error{
		demo.Register, gmail.Register, gmessages.Register, imap.Register, m365.Register, smsgateway.Register, whatsapp.Register,
	} {
		if err := register(registry, tr); err != nil {
			return nil, err
		}
	}
	if trial {
		if err := registry.Lock(demo.Name, tr); err != nil {
			return nil, err
		}
	}
	return registry, nil
}

// connectorSupportsChats returns a predicate backed by the registered Go adapters so non-chat ":teams" passes
// can be excluded from collection freshness warnings without hardcoding provider names. A provider whose chats are off
// has none either.
func connectorSupportsChats(tr *core.Translator, conf *core.INIFile) func(string) bool {
	registry, err := newConnectorRegistry(tr, false)
	if err != nil {
		return nil
	}
	return func(provider string) bool {
		return registry.SupportsChats(provider) && !core.PartOff(conf, provider, core.PartChat)
	}
}

// processTransport is the one HTTP transport of the process: its connections are shared by every connector opened.
var processTransport = sync.OnceValue(connectors.NewTransport)

// withTransport gives the environment the transport of the process when the caller brought none: a connector client
// refuses to open without one.
func withTransport(env connectors.Environment) connectors.Environment {
	if env.Transport == nil {
		env.Transport = processTransport()
	}
	return env
}

// openConnector opens the connector `name` for an account, nil for the default one. Its secrets and its tokens come from
// the vault, under the account that core.VaultAccountSlug names: most connectors keep theirs under the default account,
// whatever the account that is read. What the caller put in env.Account, env.Secrets or env.Tokens is replaced; the
// caller gives the rest of the environment (configuration, clock, translator; the transport is the process's own unless the caller brings one). It makes no network call.
func openConnector(db *store.DB, registry *connectors.Registry, name string, account *core.Compte,
	env connectors.Environment) (core.ConnectorRead, error) {
	if db == nil || registry == nil {
		return nil, errors.New("openConnector needs a database and a registry")
	}
	if name != demo.Name { // the demo writes are simulated: nothing leaves
		// a key with a reach opens a connector only for an account it holds (#721, #794)
		if err := core.WriteReach(db.Reach(), core.WriteTarget{Sends: true, Account: account}); err != nil {
			return nil, err
		}
	}
	env = withTransport(env)
	env.Reached = db.Reach() != nil
	env.Account = core.VaultAccountSlug(account)
	env.Through = accountSlug(account)
	vault := store.NewVault(db, env.Account)
	env.Secrets, env.Tokens = vault, vault
	return registry.Open(name, env)
}
