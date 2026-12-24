// The native `visum wakeup close` command (ported from `reveil_clore` in `assistant/services_etat.py`):
// closes a wake-up with `--follow-up acted|nothing`, optionally qualifies its open messages with
// `--messages` (reason `wakeup_closed`), supports `--dry-run`, closes the checkpoint when the wake-up
// reason is `point` (reusing `store.CloseCheckpoint`), and renders closing rules, missing-ticket
// notice, and `memory_prompts`.
package main

import (
	"context"
	"errors"
	"io"
	"strings"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// wakeupCloseDecl declares `wakeup close <number> --follow-up acted|nothing [--messages ...] [--dry-run]`.
func wakeupCloseDecl() verbDecl {
	return verbDecl{
		internal: "reveil clore", //nolint:misspell // internal command name, translated at the boundary
		decl: commandDecl{
			positionals: []posDecl{{name: "number", required: true, help: "arg.wakeup close.number"}},
			options: []optDecl{
				{flag: "--follow-up", dest: "suite", kind: optChoice, choices: core.WakeupFollowUps, required: true, help: "arg.wakeup close.follow-up"},
				{flag: "--messages", dest: "messages", kind: optChoice, choices: core.AllMessageStatuses, help: "arg.reveil clore.messages"},
				{flag: "--dry-run", dest: "a_sec", kind: optFlag, help: "arg.simuler"}, //nolint:misspell // internal dest name
			},
		},
		native: wakeupCloseVerb,
	}
}

// wakeupCloseVerb answers `wakeup close` (`reveil_clore`).
func wakeupCloseVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	rawID := strings.TrimSpace(v.pos(0))
	id, err := parseStrictInt(rawID)
	if err != nil {
		reason := native.rt.tr.T("msg.services_memoire.numeric_id_expected", //nolint:misspell // internal message key
			core.StringParam("nom", native.rt.tr.T("msg.services_etat.wakeup_label")), //nolint:misspell // internal param name
			core.StringParam("valeur", v.pos(0)))                                      //nolint:misspell // internal param name
		return failUsage(native, internal, reason, wantJSON, stdout, stderr)
	}
	if err := seeWakeups(context.Background(), native, v.globals); err != nil {
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	if err := refuseCloseOutOfReach(native); err != nil {
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	ownOnly, code, done := ownReadingOnly(native, v, internal, wantJSON, stdout, stderr)
	if done {
		return code
	}
	sharedCursor := false
	if ownOnly {
		holds, err := native.db.HoldsCheckpointCursor(context.Background())
		if err != nil {
			return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
		}
		sharedCursor = !holds
	}
	table, err := core.ReadScheduleTable(native.conf)
	if err != nil {
		return writeFailure(internal, &core.AppError{Code: "config_invalide", Reason: err.Error()}, //nolint:misspell // catalogue internal code
			native.now, native.rt.loc, native.rt.tr, wantJSON, stdout, stderr)
	}
	if table, err = scheduleInReach(native, table); err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	res, err := native.db.WakeupClose(context.Background(), store.WakeupCloseInput{
		WakeupID:      id,
		FollowUp:      v.choice("suite"),
		MessageStatus: v.choice("messages"),
		DryRun:        v.flag("a_sec"), //nolint:misspell // internal dest name
		By:            v.globals.actor,
		Now:           native.now,
		Location:      native.rt.loc,
		Schedule:      table,
		Translator:    native.rt.tr,
		NoCheckpoint:  sharedCursor,
	})
	if errors.Is(err, store.ErrWakeupMovesCheckpoint) {
		return writeAppFailure(native, internal, requireClass(native.rt, native.clientKey,
			"wakeup close (checkpoint)", core.ClassDraft), wantJSON, stdout, stderr)
	}
	if err != nil {
		if errors.Is(err, store.ErrWakeupNotFound) {
			reason := native.rt.tr.T("msg.services_memoire.not_found", //nolint:misspell // internal message key
				core.StringParam("nom", native.rt.tr.T("msg.services_etat.wakeup_label")), //nolint:misspell // internal param name
				core.IntParam("id", id))
			return failCode(native, internal, "introuvable", reason, wantJSON, stdout, stderr) //nolint:misspell // catalogue internal code
		}
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	warnings := res.Warnings
	if res.UnshownMessages > 0 {
		warnings = append(warnings, native.rt.tr.T("msg.services_etat.wakeup_unshown",
			core.IntParam("n", int64(res.UnshownMessages)),
			core.StringParam("command", wakeupReadCommand(native, res.WakeupID))))
	}
	return succeed(native, internal, wakeupCloseObject(res, native), warnings, wantJSON, stdout, stderr)
}

// wakeupReadCommand is the command that shows the messages of a wake-up.
func wakeupReadCommand(native nativeRead, id int64) string {
	return native.rt.tr.M("msg.services_etat.wakeup_show_cmd", core.IntParam("id", id))
}

// readerKey says the call is made under a key whose role only reads. The gate lets it start the leaves run on its own
// wake-ups (commandDescriptor.ownPath); each verb then holds it to them.
func readerKey(native nativeRead) bool {
	return native.clientKey != nil && !core.RoleAllows(native.clientKey.Role, core.ClassDraft)
}

// ownReadingOnly says the call closes under a key whose role only reads (#911): its own wake-up, and nothing more.
// It refuses, writing the answer and saying done, a wake-up of the main path, which is the owner's, and `--messages`,
// which classifies.
func ownReadingOnly(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) (ownOnly bool, code int, done bool) {
	if !readerKey(native) {
		return false, 0, false
	}
	refused := ""
	switch {
	case native.db.WakeupView().KeyID == core.MainWakeupKey:
		refused = "wakeup close (main path)"
	case v.has("messages"):
		refused = "wakeup close --messages"
	default:
		return true, 0, false
	}
	err := requireClass(native.rt, native.clientKey, refused, core.ClassDraft)
	return true, writeAppFailure(native, internal, err, wantJSON, stdout, stderr), true
}

// refuseCloseOutOfReach keeps a key with a reach to the wake-ups of its own path (visum#433): one of the main path may
// hold messages out of the reach, so without a subscription the command stays closed to it, as it was.
func refuseCloseOutOfReach(native nativeRead) error {
	if native.db.Reach() == nil || native.db.WakeupView().KeyID != core.MainWakeupKey {
		return nil
	}
	return core.OutsideReachError(native.rt.tr.T("msg.client_key.close_own_only"))
}

func wakeupCloseObject(res store.WakeupCloseResult, native nativeRead) core.Value {
	obj := core.NewOrderedObject(
		fld("reveil", core.IntValue(res.WakeupID)),                      //nolint:misspell // internal key, translated at the boundary
		fld("suite", core.StringValue(res.FollowUp)),                    //nolint:misspell // internal key, translated at the boundary
		fld("messages_ouverts", core.IntValue(int64(res.OpenMessages))), //nolint:misspell // internal key, translated at the boundary
	)
	if res.DryRun {
		obj.Set("a_sec", core.BoolValue(true)) //nolint:misspell // internal key, translated at the boundary
	}
	if res.MessageStatus != "" {
		obj.Set("message_statut", core.StringValue(res.MessageStatus))             //nolint:misspell // internal key, translated at the boundary
		obj.Set("raison", core.StringValue(res.Reason))                            //nolint:misspell // internal key, translated at the boundary
		obj.Set("messages_qualifies", core.IntValue(int64(res.QualifiedMessages))) //nolint:misspell // internal key, translated at the boundary
	}
	if res.UnshownMessages > 0 {
		obj.Set("unshown_messages", core.IntValue(int64(res.UnshownMessages)))
		obj.Set("read_command", core.StringValue(wakeupReadCommand(native, res.WakeupID)))
	}
	if len(res.Rules) > 0 {
		obj.Set("regles", briefRulesValue(res.Rules)) //nolint:misspell // internal key, translated at the boundary
	}
	if res.WhatIsLeft != "" {
		obj.Set("reste_a_faire", core.StringValue(res.WhatIsLeft)) //nolint:misspell // internal key, translated at the boundary
	}
	if res.ClosedCheckpoint != nil {
		obj.Set("point_clos", closeCheckpointObject(*res.ClosedCheckpoint, native.rt.loc, native.rt.tr)) //nolint:misspell // internal key, translated at the boundary
	}
	if res.OpenCheckpoint != "" {
		obj.Set("checkpoint_still_open", core.StringValue(res.OpenCheckpoint))
		obj.Set("close_command", core.StringValue(native.rt.prog+" checkpoint close --checkpoint "+res.OpenCheckpoint))
	}
	if res.MemoryPrompts != nil {
		obj.Set("memory_prompts", core.ObjectValue(*res.MemoryPrompts))
	}
	return core.ObjectValue(obj)
}
