// The account loop shared by the on-demand source reads (#646): the accounts a read visits, and the warning of one
// account that could not be read while the others were.
package main

import (
	"context"
	"strings"

	"github.com/human-in-command/visum/internal/connectors/demo"
	"github.com/human-in-command/visum/internal/core"
)

// sourceReadTargets lists the accounts a source read visits (core.SelectSourceTargets). A trial database read
// without any filter goes to the demo connector only, through its demo account when the configuration has one.
func sourceReadTargets(ctx context.Context, native nativeRead, filter core.AccountFilter,
) ([]core.ConnectionTarget, error) {
	if trimmed := strings.TrimSpace(filter.Space); trimmed != "" && core.IsAllDigits(trimmed) {
		if slug, ok, err := native.db.SpaceSlugByID(ctx, trimmed); err == nil && ok {
			filter.Space = slug
		}
	}
	trial, _, err := native.db.Setting(ctx, demoMarkerKey)
	if err != nil {
		return nil, err
	}
	targets, err := core.SelectSourceTargets(native.conf, filter, native.rt.tr)
	if err != nil && filter == (core.AccountFilter{}) {
		return nil, err
	}
	// a trial database names no account: a reach that holds the one asked for reads as the owner does (#913)
	asOwner := trial == "1" && native.db.Reach().HoldsTrialSource(filter.Account, demo.Name) &&
		native.db.Reach().HoldsTrialSource(filter.Connector, demo.Name)
	if native.db.Reach() != nil && !asOwner {
		// a key with a reach reads at the source only through the accounts it holds (#721), and is told the same of a
		// filter that names an account outside them and of one that names nothing
		if targets = native.db.Reach().SourceTargetsInReach(targets); len(targets) == 0 || err != nil {
			return nil, core.OutsideReachError("no account this read would go through is in the client key's reach")
		}
		return targets, nil
	}
	if err != nil || trial != "1" || filter != (core.AccountFilter{}) {
		return targets, err
	}
	only := core.ConnectionTarget{Provider: demo.Name}
	for _, target := range targets {
		if target.Provider == demo.Name {
			only.Account = target.Account
			break
		}
	}
	return []core.ConnectionTarget{only}, nil
}

// targetSlug is the account of a target, its provider when the configuration names none.
func targetSlug(target core.ConnectionTarget) string {
	if target.Account != nil {
		return target.Account.Slug
	}
	return target.Provider
}

// accountReadWarnings names each account that could not be read.
func accountReadWarnings(native nativeRead, reads core.AccountReads) []string {
	warnings := make([]string, 0, len(reads.Failures))
	for _, failure := range reads.Failures {
		warnings = append(warnings, native.rt.tr.T("msg.connecteurs.account_read_failed",
			core.StringParam("account", failure.Account),
			core.StringParam("error", core.TruncateRunesPrefix(failure.Err.Error(), 250))))
	}
	return warnings
}
