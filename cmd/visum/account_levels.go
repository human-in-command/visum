// What the levels chosen for an account (visum#908) let a command do. A write is checked as soon as the command knows
// which connector writes, before it opens the source, reads it or reserves anything; the adapter checks again. A part
// that is off gives no history.

package main

import (
	"context"
	"slices"

	"github.com/human-in-command/visum/internal/core"
)

// requireLevel refuses a write above the level chosen for the accounts of a connector.
func requireLevel(native nativeRead, provider string, part core.Part, need core.PartLevel) error {
	return core.RequireLevel(native.conf, provider, part, need, native.rt.tr)
}

// requireMailLevel is requireLevel for a mail: a draft needs less than a send.
func requireMailLevel(native nativeRead, provider string, draft bool) error {
	need := core.LevelSend
	if draft {
		need = core.LevelDraft
	}
	return requireLevel(native, provider, core.PartMail, need)
}

// requireSendLevel is requireLevel for `send`, which writes a mail to the owner or a message in a chat.
func requireSendLevel(native nativeRead, provider, channelType string) error {
	if core.SendTargetKind(channelType, false) == core.TargetMail {
		return requireMailLevel(native, provider, false)
	}
	return requireLevel(native, provider, core.PartChat, core.LevelSend)
}

// historyWithin leaves out the history of a part that is off: its backfill and its gap fills read nothing.
func historyWithin(conf *core.INIFile, provider string, abilities core.HistoryAbilities) core.HistoryAbilities {
	if core.PartOff(conf, provider, core.PartChat) {
		abilities.Chats = nil
	}
	if core.PartOff(conf, provider, core.PartMail) {
		abilities.Mails, abilities.Window = nil, nil
	}
	return abilities
}

// requireCalendarBeforeReread refuses a calendar write above the level before its event is read again at the source.
// Without any level in the configuration it routes nothing early: the call goes as it always did.
func (c *agendaWriteCall) requireCalendarBeforeReread(ctx context.Context, event *core.AgendaEvent) error {
	spaces, err := readSpacesOrConfigError(c.native.conf)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(spaces.Accounts, func(account core.Compte) bool { return account.Parts.Chosen() }) {
		return nil
	}
	c.event = event
	system, _, err := c.routeProvider(ctx)
	if err != nil {
		return err
	}
	return requireLevel(c.native, system, core.PartCalendar, core.LevelWrite)
}
