// The live half of `visum connection` for the connectors configured by settings (IMAP, SMS gateway, WhatsApp, Google
// Messages): the adapter checks its system through `core.ConnectorConnectionProbe` (`connexion` of each reference).

package main

import (
	"context"
	"io"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// connectionProbe opens the connector of target, whose stored settings res found valid, and renders its answer.
// `--state` adds the names of the stored settings, never a value.
func connectionProbe(ctx context.Context, native nativeRead, internal string, target core.ConnectionTarget,
	res *store.ConnectionStateResult, stateOnly bool, warnings []string, wantJSON bool, stdout, stderr io.Writer) int {
	conn, err := openNamedConnector(native, target.Provider, target.Account)
	if err != nil {
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	probe, ok := conn.(core.ConnectorConnectionProbe)
	if !ok {
		return connectionProbeMissingFailure(native, internal, target.Provider, wantJSON, stdout, stderr)
	}
	data, err := probe.ConnectionCheck(ctx, stateOnly, settingsConnectionRights(res))
	if err != nil {
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	if stateOnly {
		data.Set("reglages", stringListValue(res.Settings)) //nolint:misspell // internal key, translated at the boundary
	}
	return succeed(native, internal, core.ObjectValue(data), warnings, wantJSON, stdout, stderr)
}

func connectionProbeMissingFailure(native nativeRead, internal, provider string, wantJSON bool,
	stdout, stderr io.Writer) int {
	reason := core.CapabilityMissingReason(provider, "connexion", native.rt.tr) //nolint:misspell // catalogue key
	return failCode(native, internal, core.CodeUnsupportedCapability, reason, wantJSON, stdout, stderr)
}
