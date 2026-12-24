// A write above the level chosen for the account (visum#908) is refused before the source is opened or
// anything reserved; the adapter checks again.

package main

import (
	"context"
	"slices"
	"strings"

	"github.com/human-in-command/visum/internal/connectors/m365"
	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/platform"
)

func requireLevel(native nativeRead, account *core.Compte, provider string, part core.Part, need core.PartLevel) error {
	return core.RequireLevel(native.conf, provider, accountSlug(account), part, need, native.rt.tr,
		native.db.Reach() != nil)
}

// "" without an account.
func accountSlug(account *core.Compte) string {
	if account == nil {
		return ""
	}
	return account.Slug
}

// requireMailLevel is requireLevel for a mail: a draft needs less than a send.
func requireMailLevel(native nativeRead, account *core.Compte, provider string, draft bool) error {
	need := core.LevelSend
	if draft {
		need = core.LevelDraft
	}
	return requireLevel(native, account, provider, core.PartMail, need)
}

func requireSendLevel(native nativeRead, account *core.Compte, provider, channelType string) error {
	if core.SendTargetKind(channelType, false) == core.TargetMail {
		return requireMailLevel(native, account, provider, false)
	}
	return requireLevel(native, account, provider, core.PartChat, core.LevelSend)
}

// A part that is off gives no history: no backfill and no gap fill reads it.
func historyWithin(conf *core.INIFile, provider string, abilities core.HistoryAbilities) core.HistoryAbilities {
	if core.PartOff(conf, provider, core.PartChat) {
		abilities.Chats = nil
	}
	if core.PartOff(conf, provider, core.PartMail) {
		abilities.Mails, abilities.Window = nil, nil
	}
	return abilities
}

// Refuses before the event is read again at the source. With no level configured, nothing is routed early.
func (c *agendaWriteCall) requireCalendarBeforeReread(ctx context.Context, event *core.AgendaEvent) error {
	spaces, err := readSpacesOrConfigError(c.native.conf)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(spaces.Accounts, func(account core.Compte) bool { return account.Parts.Chosen() || account.PartsError != nil }) {
		return nil
	}
	c.event = event
	system, account, err := c.routeProvider(ctx)
	if err != nil {
		return err
	}
	// the reach first: what a level says must not tell whether an account outside it exists
	if err := requireRoutedAccount(ctx, c.native, account); err != nil {
		return err
	}
	return requireLevel(c.native, account, system, core.PartCalendar, core.LevelWrite)
}

// Told by `state`, `health` and `connection` only; they name accounts: a key with a reach is told none.
func levelWarnings(native nativeRead) []string {
	if native.conf == nil || native.db.Reach() != nil {
		return nil
	}
	tr, path := native.rt.tr, platform.ConfigPath()
	out := []string{}
	for _, err := range core.UnreadableLevels(native.conf) {
		out = append(out, tr.T("warn.config.level_unreadable", core.StringParam("chemin", path),
			core.StringParam("error", err.Error())))
	}
	out = append(out, core.DifferingPartsWarnings(native.conf, path, tr)...)
	parts, err := core.ProviderParts(native.conf, m365.Name)
	verify, _ := native.conf.Value("approval", "verify")
	if err == nil && parts.Chat == core.LevelOff && activeSystemOf(native.conf) == m365.Name &&
		strings.EqualFold(strings.TrimSpace(verify), core.ApprovalVerifyNotes) {
		out = append(out, tr.T("warn.config.chat_off_verify_notes", core.StringParam("chemin", path)))
	}
	return out
}
