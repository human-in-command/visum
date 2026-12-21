// The route of a reaction: the connector and the account of the conversation of the message, never those of the first
// configured account (#648). `react`, its dry run and the confirmation of a reaction pre-flight all choose here.
package main

import (
	"cmp"
	"context"

	"github.com/human-in-command/visum/internal/connectors/demo"
	"github.com/human-in-command/visum/internal/core"
)

// chooseReactionRoute chooses as `core.ChooseSource` does for any stored channel; a trial database keeps the demo
// connector. When no account can be chosen the provider is still named, so that a connector that cannot react is
// refused for that before anything is said of its accounts.
func chooseReactionRoute(accounts []core.Compte, trial bool, system, storedSlug, storedProvider, active string,
	tr *core.Translator) (core.SourceChoice, error) {
	if trial {
		return core.SourceChoice{Provider: demo.Name}, nil
	}
	choice, err := core.ChooseSource(accounts, system, storedSlug, storedProvider, active, tr)
	if err != nil {
		return core.SourceChoice{Provider: cmp.Or(system, storedProvider, active)}, err
	}
	return choice, nil
}

// reactionRoute is the chosen route of one reaction, and why no account could be chosen when none could.
type reactionRoute struct {
	core.SourceChoice
	ChooseErr error
}

// resolveReactionRoute reads what chooseReactionRoute weighs: the system and the stored account of the channel.
func resolveReactionRoute(ctx context.Context, native nativeRead, system string,
	accountID *int64) (reactionRoute, error) {
	trial, _, err := native.db.Setting(ctx, demoMarkerKey)
	if err != nil {
		return reactionRoute{}, err
	}
	var accounts []core.Compte
	var slug, provider string
	if trial != "1" {
		spaces, err := readSpacesOrConfigError(native.conf)
		if err != nil {
			return reactionRoute{}, err
		}
		accounts = spaces.Accounts
		if accountID != nil {
			var found bool
			if slug, provider, found, err = native.db.AccountOfID(ctx, *accountID); err != nil {
				return reactionRoute{}, err
			}
			if !found {
				slug, provider = "", ""
			}
		}
	}
	choice, chooseErr := chooseReactionRoute(accounts, trial == "1", system, slug, provider,
		activeSystemOf(native.conf), native.rt.tr)
	return reactionRoute{SourceChoice: choice, ChooseErr: chooseErr}, nil
}
