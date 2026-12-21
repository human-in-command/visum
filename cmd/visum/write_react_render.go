// The rendering half of the native `react` (ported from the summary `cmd_reagir` builds in
// `assistant/services_reaction.py`): the dry-run fields, the refusals as the summary keeps them, the messages a moved
// discussion gained, and the small row readers of the maps the store answers. Pure: values in, values out.

//nolint:misspell // the internal keys of the summary are French, translated at the boundary
package main

import (
	"regexp"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

// reactRefusalValue is one refusal as the dry-run summary keeps it, with the public code.
func reactRefusalValue(refusal core.Refusal) core.Value {
	rule := core.NullValue()
	if refusal.Rule != "" {
		rule = core.StringValue(refusal.Rule)
	}
	reason := fld("raison", core.StringValue(refusal.Reason)) //nolint:misspell // internal key, translated at the boundary
	ruleField := fld("regle", rule)                           //nolint:misspell // internal key, translated at the boundary
	if refusal.RuleFirst {
		reason, ruleField = ruleField, reason
	}
	fields := []core.Field{
		fld("code", core.StringValue(core.PublicCode(refusal.Code))),
		reason,
		ruleField,
	}
	if refusal.Messages != nil {
		fields = append(fields, fld("messages", stringListValue(refusal.Messages)))
	}
	return objectOf(fields...)
}

// reactMovedValue is the messages the discussion gained, as the dry-run summary shows them (`presenter_nouveaux`).
func reactMovedValue(shown []core.ShownMessage) core.Value {
	values := make([]core.Value, len(shown))
	for i, m := range shown {
		obj := core.NewOrderedObject(
			core.Field{Key: "ref_message", Value: core.StringValue(m.Ref)}, //nolint:misspell // internal key, translated at the boundary
			core.Field{Key: "quand_paris", Value: core.StringValue(m.At)},  //nolint:misspell // internal key, translated at the boundary
			core.Field{Key: "auteur", Value: core.StringValue(m.Author)},
			core.Field{Key: "texte", Value: core.StringValue(m.Text)},      //nolint:misspell // internal key, translated at the boundary
			core.Field{Key: "tronque", Value: core.BoolValue(m.Truncated)}, //nolint:misspell // internal key, translated at the boundary
		)
		if m.Channel != "" {
			obj.Set("canal", core.StringValue(m.Channel)) //nolint:misspell // internal key, translated at the boundary
			obj.Set("raisons", stringListValue(m.Reasons))
			obj.Set("commande", core.StringValue(m.Command)) //nolint:misspell // internal key, translated at the boundary
		}
		values[i] = core.ObjectValue(obj)
	}
	return core.ListValue(values)
}

// notesChatRef matches the reference of the owner's notes chat (`N:notes`).
var notesChatRef = regexp.MustCompile(`^[0-9]+:notes$`)

// notesRef says a channel reference is the owner's notes chat (`N:notes`).
func notesRef(ref string) bool {
	return notesChatRef.MatchString(ref)
}

// nonAddress says an expected member is written by name, not by address.
func nonAddress(member string) bool {
	return !strings.Contains(member, "@")
}

// membersOrNil is the member list, or nil when empty: no confirmed composition reads as none.
func membersOrNil(items []string) []string {
	if len(items) == 0 {
		return nil
	}
	return items
}

// refsOf lists the source references of messages.
func refsOf(messages []core.RereadMessage) []string {
	refs := make([]string, 0, len(messages))
	for _, m := range messages {
		if m.Ref != "" {
			refs = append(refs, m.Ref)
		}
	}
	return refs
}

// verifyModeOf is the `[approval] verify` mode, "" when unreadable (the gate then refuses).
func verifyModeOf(native nativeRead) string {
	mode, err := core.ApprovalVerifyMode(native.conf.Opt("approval", "verify"), native.rt.tr)
	if err != nil {
		return ""
	}
	return mode
}

// rowStringOf and the other small row readers below keep the maps the store answers readable.

// rowStringOf reads a text column of a row, "" when the row or the column is absent.
func rowStringOf(row map[string]any, key string) string {
	if row == nil {
		return ""
	}
	if value, ok := row[key].(string); ok {
		return value
	}
	return ""
}

// mustIntRow reads an integer column of a row, 0 when absent.
func mustIntRow(row map[string]any, key string) int64 {
	if row == nil {
		return 0
	}
	if value, ok := row[key].(int64); ok {
		return value
	}
	return 0
}

// refOf is the external reference of a channel.
func refOf(channel map[string]any) string { return rowStringOf(channel, "ref_externe") }
