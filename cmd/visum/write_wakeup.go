package main

import (
	"context"
	"errors"
	"io"
	"strings"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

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
	if res.ClosedCheckpoint != nil {
		warnings = append(warnings, checkpointCloseWarnings(*res.ClosedCheckpoint, native.rt.tr)...)
	}
	if res.UnshownMessages > 0 {
		warnings = append(warnings, native.rt.tr.T("msg.services_etat.wakeup_unshown",
			core.IntParam("n", int64(res.UnshownMessages)),
			core.StringParam("command", wakeupReadCommand(native, res.WakeupID))))
	}
	return succeed(native, internal, wakeupCloseObject(res, native), warnings, wantJSON, stdout, stderr)
}

func wakeupReadCommand(native nativeRead, id int64) string {
	return native.rt.tr.M("msg.services_etat.wakeup_show_cmd", core.IntParam("id", id))
}

// the gate lets a reading key start the ownPath leaves; each verb then holds it to its own wake-ups
func readerKey(native nativeRead) bool {
	return native.clientKey != nil && !core.RoleAllows(native.clientKey.Role, core.ClassDraft)
}

// a reading key closes only its own wake-up (#911): a main-path one is the owner's, and `--messages`
// classifies; both are refused, and done says the answer was written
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

// a main-path wake-up may hold messages out of the reach:
// a reach key stays refused without a subscription (visum#433)
func refuseCloseOutOfReach(native nativeRead) error {
	if native.db.Reach() == nil || native.db.WakeupView().KeyID != core.MainWakeupKey {
		return nil
	}
	return subscriptionRefusal(native, "msg.client_key.close_own_only", "msg.client_key.close_subscribe_fix")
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
