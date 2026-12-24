//nolint:misspell // the internal keys of the summary are French, translated at the boundary
package main

import (
	"regexp"

	"github.com/human-in-command/visum/internal/core"
)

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

var notesChatRef = regexp.MustCompile(`^[0-9]+:notes$`)

func notesRef(ref string) bool {
	return notesChatRef.MatchString(ref)
}

// Nil when empty: no confirmed composition reads as none.
func membersOrNil(items []string) []string {
	if len(items) == 0 {
		return nil
	}
	return items
}

func refsOf(messages []core.RereadMessage) []string {
	refs := make([]string, 0, len(messages))
	for _, m := range messages {
		if m.Ref != "" {
			refs = append(refs, m.Ref)
		}
	}
	return refs
}

// "" when the mode is unreadable: the gate then refuses.
func verifyModeOf(native nativeRead) string {
	mode, err := core.ApprovalVerifyMode(native.conf.Opt("approval", "verify"), native.rt.tr)
	if err != nil {
		return ""
	}
	return mode
}

// "" when the row or the column is absent.
func rowStringOf(row map[string]any, key string) string {
	if row == nil {
		return ""
	}
	if value, ok := row[key].(string); ok {
		return value
	}
	return ""
}

// 0 when the row or the column is absent.
func mustIntRow(row map[string]any, key string) int64 {
	if row == nil {
		return 0
	}
	if value, ok := row[key].(int64); ok {
		return value
	}
	return 0
}

func refOf(channel map[string]any) string { return rowStringOf(channel, "ref_externe") }
