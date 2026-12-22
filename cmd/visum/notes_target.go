// The stored notes chat a notes line goes to, and whether its connector runs natively. One reference may answer on several
// accounts: each stored channel is matched to its account, and the account's own chats_notes decides (core.PickNotesTarget).
// Before, the lookup followed the first configured account's connector, so a Microsoft 365 account configured after another
// one lost its notes chat. The connector of the chosen channel is the one that writes the line.

package main

import (
	"context"
	"slices"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// notesTarget is the stored notes chat a line goes to and the account it belongs to, nil when the channel has none.
type notesTarget struct {
	channel store.NotesChannel
	account *core.Compte
}

// target finds the notes chat a reference names, found false when the collection has not met it yet.
func (n notesWriter) target(ctx context.Context, ref string) (notesTarget, bool, error) {
	rows, err := n.native.db.NotesChannelsOf(ctx, ref)
	if err != nil || len(rows) == 0 {
		return notesTarget{}, false, err
	}
	spaces, err := core.ReadSpaces(n.native.conf)
	if err != nil {
		return notesTarget{}, false, &core.AppError{Code: "config_invalid", Reason: err.Error()}
	}
	byID, err := n.accountsByID(ctx, spaces.Accounts)
	if err != nil {
		return notesTarget{}, false, err
	}
	candidates := make([]core.NotesTargetCandidate, len(rows))
	for i, row := range rows {
		candidates[i] = core.NotesTargetCandidate{System: row.System}
		if row.AccountID == nil {
			continue
		}
		if account, ok := byID[*row.AccountID]; ok {
			candidates[i].Account = account.Slug
			candidates[i].Active = account.Active
			candidates[i].Declared = slices.Contains(core.ConfiguredNoteRefs(account.ChatsNotes), ref)
		}
	}
	index, err := core.PickNotesTarget(ref, candidates, n.native.rt.tr)
	if err != nil || index < 0 {
		return notesTarget{}, false, err
	}
	target := notesTarget{channel: rows[index]}
	if rows[index].AccountID != nil {
		if account, ok := byID[*rows[index].AccountID]; ok {
			target.account = &account
		}
	}
	return target, true, nil
}

// accountsByID maps the stored id of each configured account to the account, for the accounts the database knows.
func (n notesWriter) accountsByID(ctx context.Context, accounts []core.Compte) (map[int64]core.Compte, error) {
	out := map[int64]core.Compte{}
	for _, account := range accounts {
		id, err := n.native.db.AccountIDBySlug(ctx, account.Slug)
		if err != nil {
			return nil, err
		}
		if id != nil {
			out[*id] = account
		}
	}
	return out, nil
}

// notesSystemNative says whether the connector of a notes channel is one this binary runs natively: the rule of
// resolveReactionSource, applied to the channel's own connector rather than to the first account's.
func notesSystemNative(ctx context.Context, native nativeRead, system string) (bool, error) {
	trial, _, err := native.db.Setting(ctx, demoMarkerKey)
	if err != nil {
		return false, err
	}
	registry, err := newConnectorRegistry(native.rt.tr, trial == "1")
	if err != nil {
		return false, nil //nolint:nilerr // an unreadable connector configuration is not native, as resolveReactionSource says
	}
	return slices.Contains(registry.Names(), system), nil
}
