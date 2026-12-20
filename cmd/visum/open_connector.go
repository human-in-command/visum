// Opening the connector of one account from a command. It is the only place of cmd/visum that knows which adapters are
// ported to Go; a command that needs a connector asks for it here and decides itself what it does of a refusal.

package main

import (
	"errors"
	"sync"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/connectors/demo"
	"github.com/human-in-command/visum/internal/connectors/gmessages"
	"github.com/human-in-command/visum/internal/connectors/imap"
	"github.com/human-in-command/visum/internal/connectors/smsgateway"
	"github.com/human-in-command/visum/internal/connectors/whatsapp"
	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// newConnectorRegistry registers every adapter ported to Go. A connector missing from it is handed to Python by its
// caller, never opened here: `Registry.Names` tells which ones are ported. m365 is absent on purpose, its reads are not
// all ported yet. A trial database (`trial`) locks the registry on the demo connector: it never reaches a real account,
// and no caller can forget it.
func newConnectorRegistry(tr *core.Translator, trial bool) (*connectors.Registry, error) {
	registry := connectors.NewRegistry()
	for _, register := range []func(*connectors.Registry, *core.Translator) error{
		demo.Register, gmessages.Register, imap.Register, smsgateway.Register, whatsapp.Register,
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

// processTransport is the one HTTP transport of the process: its connections are shared by every connector opened.
var processTransport = sync.OnceValue(connectors.NewTransport)

// historyDelegatedProviders read the historical backfill in Python but not yet in Go: their adapters are in
// the registry, yet a `collection history` line they would answer goes to Python whole, before anything is
// written — never refused by ability. m365 and gmail are absent from the registry, so the hand-over of the
// registry covers them already.
var historyDelegatedProviders = map[string]bool{
	"whatsapp":  true,
	"gmessages": true, //nolint:misspell // connector name
}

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
	env = withTransport(env)
	env.Account = core.VaultAccountSlug(account)
	vault := store.NewVault(db, env.Account)
	env.Secrets, env.Tokens = vault, vault
	return registry.Open(name, env)
}
