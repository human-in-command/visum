// the only place of cmd/visum that knows the adapters: a command asks here for a connector

package main

import (
	"errors"
	"sync"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/connectors/bluesky"
	"github.com/human-in-command/visum/internal/connectors/caldav"
	"github.com/human-in-command/visum/internal/connectors/demo"
	"github.com/human-in-command/visum/internal/connectors/gmail"
	"github.com/human-in-command/visum/internal/connectors/gmessages"
	"github.com/human-in-command/visum/internal/connectors/imap"
	"github.com/human-in-command/visum/internal/connectors/jmap"
	"github.com/human-in-command/visum/internal/connectors/lark"
	"github.com/human-in-command/visum/internal/connectors/m365"
	"github.com/human-in-command/visum/internal/connectors/mattermost"
	"github.com/human-in-command/visum/internal/connectors/slack"
	"github.com/human-in-command/visum/internal/connectors/smsgateway"
	"github.com/human-in-command/visum/internal/connectors/whatsapp"
	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// a connector missing here is unknown. A trial database locks the registry on the demo connector:
// it never reaches a real account, and no caller can forget it
func newConnectorRegistry(tr *core.Translator, trial bool) (*connectors.Registry, error) {
	registry := connectors.NewRegistry()
	for _, register := range []func(*connectors.Registry, *core.Translator) error{
		bluesky.Register, caldav.Register, demo.Register, gmail.Register, gmessages.Register, imap.Register, jmap.Register, lark.Register, m365.Register, mattermost.Register, slack.Register, smsgateway.Register, whatsapp.Register,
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

// lets freshness warnings skip non-chat ":teams" passes without naming providers; chats off counts as none
func connectorSupportsChats(tr *core.Translator, conf *core.INIFile) func(string) bool {
	registry, err := newConnectorRegistry(tr, false)
	if err != nil {
		return nil
	}
	return func(provider string) bool {
		return registry.SupportsChats(provider) && !core.PartOff(conf, provider, core.PartChat)
	}
}

var processTransport = sync.OnceValue(connectors.NewTransport)

// a connector client refuses to open without a transport
func withTransport(env connectors.Environment) connectors.Environment {
	if env.Transport == nil {
		env.Transport = processTransport()
	}
	return env
}

// secrets and tokens come from the vault under core.VaultAccountSlug (most connectors use the default account);
// env.Account, env.Secrets and env.Tokens are replaced. It makes no network call.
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
