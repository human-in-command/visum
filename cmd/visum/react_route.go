// The route of a reaction: the connector and the account of the conversation of the message, never those of the first
// configured account (#648). `react`, its dry run and the confirmation of a reaction pre-flight all choose here. The
// verb enters here too, with the refusals that come before anything is read.
package main

import (
	"cmp"
	"context"
	"errors"
	"io"
	"strings"

	"github.com/human-in-command/visum/internal/connectors/demo"
	"github.com/human-in-command/visum/internal/connectors/m365"
	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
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

// reactVerb answers `react` natively, on the connector and the account of the conversation of the message: a source no
// shipped connector answers for is refused as the registry refuses it, a shipped connector that validates no reaction
// name as the capability check refuses it, and a connector Go cannot open fails as its own failure. Nothing is handed
// over any more.
func reactVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	ctx := context.Background()
	messageID, _ := v.intValue("message")
	// an unknown message keeps the active connector: load answers that it is not found
	var system string
	var accountID *int64
	_, channel, err := native.db.ProposeMessage(ctx, messageID)
	switch {
	case err == nil:
		system, accountID = rowStringOf(channel, "systeme"), intField(channel, "compte_id")
	case !errors.Is(err, store.ErrMessageNotFound):
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	route, err := resolveReactionRoute(ctx, native, system, accountID)
	if err != nil {
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	if !core.IsBuiltInConnector(route.Provider) {
		return unknownReactSource(native, internal, route.Provider, wantJSON, stdout, stderr)
	}
	if !reactionNamesSystem(route.Provider) {
		return reactCapabilityFailure(native, internal, route.Provider, wantJSON, stdout, stderr)
	}
	if route.ChooseErr != nil {
		return writeAppFailure(native, internal, route.ChooseErr, wantJSON, stdout, stderr)
	}
	conn, err := openNamedConnector(native, route.Provider, route.Account)
	if err != nil {
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	run := &reactRun{native: native, v: v, internal: internal, wantJSON: wantJSON, stdout: stdout, stderr: stderr,
		activeSystem: route.Provider}
	return run.execute(ctx, conn, route.Provider)
}

// unknownReactSource refuses a source no shipped connector answers for (`registre.charger`): a configuration
// failure naming the source and the known connectors.
func unknownReactSource(native nativeRead, internal, system string, wantJSON bool, stdout, stderr io.Writer) int {
	reason := native.rt.tr.T("msg.registre.unknown_connector", //nolint:misspell // message key shared with Python
		core.StringParam("connector", system),
		core.StringParam("known", strings.Join(core.BuiltInConnectors, ", ")))
	return writeAppFailure(native, internal, &core.AppError{Code: "config_invalide", Reason: reason}, //nolint:misspell // internal error code
		wantJSON, stdout, stderr)
}

// reactCapabilityFailure is the refusal of a shipped connector that validates no reaction name
// (`registre.capacite("valider_reaction")`): an external failure naming the connector and the ability in words. It
// comes before any read, as in Python, whose other connectors all refuse a reaction there first.
func reactCapabilityFailure(native nativeRead, internal, system string, wantJSON bool, stdout, stderr io.Writer) int {
	reason := native.rt.tr.T("msg.registre.capability_missing", //nolint:misspell // message key shared with Python
		core.StringParam("connector", system),
		core.StringParam("capability", native.rt.tr.T("label.capacite.valider_reaction"))) //nolint:misspell // catalogue key
	return failCode(native, internal, "externe", reason, wantJSON, stdout, stderr) //nolint:misspell // internal error code
}

// reactionNamesSystem says whether a shipped connector validates a reaction name: the trial connector and
// Microsoft 365 today. Every other shipped connector refuses the name check first, as Python's capability does,
// whether or not Go could open it.
func reactionNamesSystem(system string) bool {
	return system == demo.Name || system == m365.Name
}
