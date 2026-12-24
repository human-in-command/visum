package main

import (
	"context"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/connectors/demo"
	"github.com/human-in-command/visum/internal/core"
)

func readSpacesOrConfigError(conf *core.INIFile) (core.SpaceAccounts, error) {
	spaces, err := core.ReadSpaces(conf)
	if err != nil {
		return core.SpaceAccounts{}, &core.AppError{Code: core.CodeConfigInvalid, Reason: err.Error()}
	}
	return spaces, nil
}

// A trial database (demo = 1) locks the registry to demo: an unknown or locked connector is refused.
func openTrialConnector(ctx context.Context, native nativeRead, provider string,
	account *core.Compte) (core.ConnectorRead, error) {
	trial, _, err := native.db.Setting(ctx, demoMarkerKey)
	if err != nil {
		return nil, err
	}
	registry, err := newConnectorRegistry(native.rt.tr, trial == "1")
	if err != nil {
		return nil, err
	}
	// `--account work` of a trial database names a connector: for an account the key holds, the trial lock refuses it
	// as it does for the owner, not the reach (#913)
	if reach := native.db.Reach(); trial == "1" && account == nil && reach != nil && reach.AccountSlugs[provider] {
		account = &core.Compte{Slug: provider}
	}
	return openConnector(native.db, registry, provider, account, connectors.Environment{
		Config: native.conf, Clock: nativeClock{native.now}, Translator: native.rt.tr,
	})
}

func resolveChannelSource(ctx context.Context, native nativeRead, system string,
	accountID *int64) (core.SourceChoice, error) {
	spaces, err := readSpacesOrConfigError(native.conf)
	if err != nil {
		return core.SourceChoice{}, err
	}
	var slug, provider string
	if accountID != nil {
		var found bool
		if slug, provider, found, err = native.db.AccountOfID(ctx, *accountID); err != nil {
			return core.SourceChoice{}, err
		}
		if !found {
			slug, provider = "", ""
		}
	}
	trial, _, err := native.db.Setting(ctx, demoMarkerKey)
	if err != nil {
		return core.SourceChoice{}, err
	}
	defaultSystem := activeSystemOf(native.conf)
	if trial == "1" {
		defaultSystem = demo.Name
	}
	choice, err := core.ChooseSource(spaces.Accounts, system, slug, provider, defaultSystem, native.rt.tr)
	// a trial database names no account: the one the conversation is stored under decides (#913)
	asTrial := trial == "1" && slug != "" && native.db.Reach().HoldsTrialSource(slug, demo.Name)
	if err == nil && !asTrial && !native.db.Reach().HoldsSource(choice.Account) {
		// a key with a reach reads at the source only through an account it holds (#721)
		return core.SourceChoice{}, core.OutsideReachError(
			"the account this conversation is read through is not in the client key's reach")
	}
	return choice, err
}

func capabilityMissingError(tr *core.Translator, provider, key string) error {
	return core.CapabilityMissingError(provider, key, tr)
}
