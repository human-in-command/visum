// The gate of the writes of a key with a reach (#794), before any verb runs: every target the command line names must
// be shown by the cut reads, so a conversation, message, pre-flight, proposal or event out of reach answers exactly as
// a missing one (`outside_reach`). What a key with a reach cannot open yet is refused here too: a first message to
// named people, which creates a conversation no reach holds. The account a write leaves through is decided where it
// is resolved (requireSendingAccount) and where its connector opens (openConnector). Nothing runs without a reach.

//nolint:misspell // the internal command and dest names are French, byte for byte
package main

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// The kinds of target a write names.
const (
	targetChannel   = "canal"
	targetMessage   = "message"
	targetPreflight = "preflight"
	targetProposal  = "proposition"
	targetEvent     = "evenement"
	targetClientKey = "client_key"
)

// writeTargetRef is one target the command line names.
type writeTargetRef struct{ kind, ref string }

// writeTargetsOf lists the targets the command line of a write names, and says the call is one no key with a reach
// makes. A command that is not an opened write names none. Pure.
func writeTargetsOf(internal string, v *leafValues) (targets []writeTargetRef, refused bool) {
	add := func(kind string, refs ...string) {
		for _, ref := range refs {
			if ref != "" {
				targets = append(targets, writeTargetRef{kind, ref})
			}
		}
	}
	id := func(dest string) string {
		if n, ok := v.intValue(dest); ok && n != 0 {
			return strconv.FormatInt(n, 10)
		}
		return ""
	}
	switch internal {
	case "preflight ouvrir":
		add(targetChannel, v.text("canal"))
		add(targetMessage, id("message"))
		add(targetEvent, v.text("evenement"))
		// no conversation and no message: the call would create one for the people it names
		refused = v.text("canal") == "" && id("message") == "" && v.choice("action") == core.PreflightActionMessage
	case "preflight confirmer", "preflight annuler", "agenda confirmer":
		add(targetPreflight, v.pos(0))
	case "envoyer":
		add(targetProposal, id("proposition"))
		add(targetMessage, id("message"))
		add(targetPreflight, v.text("preflight"))
		refused = len(v.all("personne")) > 0
	case "proposer":
		if n := v.posInt(0); n != 0 {
			add(targetMessage, strconv.FormatInt(n, 10))
		}
		refused = len(v.all("personne")) > 0
	case "message qualifier":
		add(targetMessage, v.pos(0))
	case "message confirmer":
		if n := v.posInt(0); n != 0 {
			add(targetChannel, strconv.FormatInt(n, 10))
		}
	case "proposition decider":
		if n := v.posInt(0); n != 0 {
			add(targetProposal, strconv.FormatInt(n, 10))
		}
	case "proposition abandonner":
		add(targetProposal, v.positionals...)
	case "reagir":
		add(targetMessage, id("message"))
		add(targetPreflight, v.text("preflight"))
	case "mail creer", "mail repondre", "mail transferer":
		add(targetMessage, id("message"))
		add(targetProposal, id("proposition"))
		add(targetPreflight, v.text("preflight"))
	case "agenda repondre", "agenda modifier", "agenda supprimer", "agenda bloc retirer":
		add(targetEvent, v.pos(0))
		add(targetPreflight, v.text("preflight"))
	case "auto suspendre":
		add(targetClientKey, v.text("cle_client")) // none named: the switch of every key, which any agent may turn
	case "agenda creer", "agenda reunion":
		add(targetPreflight, v.text("preflight"))
	}
	return targets, refused
}

// requireWriteTargets refuses a write of a key with a reach whose targets the cut reads do not all show.
func requireWriteTargets(ctx context.Context, native nativeRead, internal string, v *leafValues) error {
	if native.db == nil || native.db.Reach() == nil {
		return nil
	}
	reach := native.db.Reach()
	targets, refused := writeTargetsOf(internal, v)
	if refused {
		return core.WriteTargetFound(reach, false)
	}
	for _, target := range targets {
		if err := requireWriteTarget(ctx, native, target); err != nil {
			return err
		}
	}
	if routesByOptions(internal) {
		return requireAccountOptions(ctx, native, v)
	}
	return nil
}

// routesByOptions says a write picks the account it leaves through from its space and account options. The reads
// are cut by their own queries. Pure.
func routesByOptions(internal string) bool {
	switch internal {
	case "preflight ouvrir", "mail creer", "mail repondre", "mail transferer",
		"agenda creer", "agenda reunion", "agenda modifier", "agenda supprimer", "agenda repondre":
		return true
	}
	return false
}

// requireAccountOptions refuses the space and account options that designate no account of the reach, in the words of
// any target out of reach (core.ReachFilterMatches). The configuration of a trial database names no account: there
// trialReachAccount decides.
func requireAccountOptions(ctx context.Context, native nativeRead, v *leafValues) error {
	filter := core.AccountFilter{
		Space: v.text("espace"), Category: v.text("categorie"), Account: v.text("compte"), //nolint:misspell // dest names
		Tool: v.text("outil"), Connector: v.text("connecteur"), //nolint:misspell // internal dest names
	}
	if filter == (core.AccountFilter{}) || native.conf == nil {
		return nil
	}
	trial, _, err := native.db.Setting(ctx, demoMarkerKey)
	if err != nil || trial == "1" {
		return err
	}
	spaces, err := readSpacesOrConfigError(native.conf)
	if err != nil {
		return err
	}
	bySlug := map[string]core.Espace{}
	for _, space := range spaces.Spaces {
		bySlug[space.Slug] = space
	}
	reach := native.db.Reach()
	return core.WriteTargetFound(reach,
		core.ReachFilterMatches(spaces.Accounts, bySlug, filter, reach.AccountSlugs))
}

// requireWriteTarget refuses one named target the cut reads do not show.
func requireWriteTarget(ctx context.Context, native nativeRead, target writeTargetRef) error {
	reach := native.db.Reach()
	shown := func(table string, id int64) error {
		found, err := native.db.ReachShows(ctx, table, id)
		if err != nil {
			return err
		}
		return core.WriteTargetFound(reach, found)
	}
	switch target.kind {
	case targetClientKey:
		id, err := strconv.ParseInt(strings.TrimSpace(target.ref), 10, 64)
		if err != nil {
			id = 0
		}
		return core.KeySuspensionInReach(reach, native.db.CallerKeyID(), id)
	case targetChannel:
		channel, err := native.db.FindPreflightChannel(ctx, target.ref, native.rt.tr)
		var refusal *core.AppError
		switch {
		case errors.As(err, &refusal) && refusal.Code == "canal_introuvable":
			return core.WriteTargetFound(reach, false)
		case err != nil:
			return err // an ambiguous reference names conversations of the reach only
		}
		return core.WriteReach(reach, core.WriteTarget{Conversation: &core.ReachChannel{ID: channel.ID,
			AccountID: channel.AccountID, SpaceID: channel.SpaceID}})
	case targetPreflight:
		reference, readable := core.CalendarPreflightReference(target.ref)
		if !readable {
			return core.WriteTargetFound(reach, false)
		}
		id, err := core.ParsePreflightReference(reference)
		if err != nil {
			return core.WriteTargetFound(reach, false)
		}
		return shown("preflight", id)
	case targetEvent:
		_, err := native.db.AgendaEventByRef(ctx, target.ref)
		if errors.Is(err, store.ErrEventNotFound) {
			return core.WriteTargetFound(reach, false)
		}
		return err
	default:
		id, err := strconv.ParseInt(strings.TrimSpace(target.ref), 10, 64)
		if err != nil {
			return core.WriteTargetFound(reach, false)
		}
		table := "message"
		if target.kind == targetProposal {
			table = "proposition"
		}
		return shown(table, id)
	}
}

// requireSendingAccount refuses, for a key with a reach, a write that would leave through an account out of its
// reach, the default one included, or through a connector no account names.
func requireSendingAccount(native nativeRead, account *core.Compte) error {
	return core.WriteReach(native.db.Reach(), core.WriteTarget{Sends: true, Account: account})
}

// requireRoutedAccount is requireSendingAccount for an account routed from the configuration, before any connector
// opens. A trial database sends nothing and its configuration names no account of its own: there the conversation
// decides.
func requireRoutedAccount(ctx context.Context, native nativeRead, account *core.Compte) error {
	if native.db.Reach() == nil {
		return nil
	}
	trial, _, err := native.db.Setting(ctx, demoMarkerKey)
	if err != nil || trial == "1" {
		return err
	}
	return requireSendingAccount(native, account)
}

// trialReachAccount is the database account a new conversation is opened under by a key with a reach in a trial
// database, whose configuration names none of them. nil for every other call; asked, the account the call names, is
// refused like any target when the reach does not hold it.
func trialReachAccount(ctx context.Context, native nativeRead, asked string) (*core.ReachAccount, error) {
	reach := native.db.Reach()
	if reach == nil {
		return nil, nil
	}
	trial, _, err := native.db.Setting(ctx, demoMarkerKey)
	if err != nil || trial != "1" {
		return nil, err
	}
	accounts, err := native.db.ReachAccounts(ctx)
	if err != nil {
		return nil, err
	}
	account, found := core.TrialReachAccount(reach, accounts, asked)
	if !found {
		return nil, core.WriteTargetFound(reach, false)
	}
	return &account, nil
}

// readHeldSpaces is core.ReadSpaces for choosing the account of a write: a key with a reach chooses among its own.
func readHeldSpaces(native nativeRead, conf *core.INIFile) (core.SpaceAccounts, error) {
	spaces, err := core.ReadSpaces(conf)
	spaces.Accounts = native.db.Reach().AccountsInReach(spaces.Accounts)
	return spaces, err
}
