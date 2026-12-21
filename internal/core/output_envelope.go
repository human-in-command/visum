// Name translation and envelopes of the output boundary, ported from `sortie.traduire` and
// `sortie.enveloppe` and the envelope builders of `assistant/cli.py`. The internal names of a response
// become the English names of the public surface here; an error block is inserted after translation and
// is never translated itself, exactly as `ecrire_sortie` places it.

package core

import (
	"errors"
	"strings"
	"time"
)

// Translate is `sortie.traduire`: a copy of a value with its keys, and the values under enumeration keys,
// in English. A key without a translation stands; when two keys of one object would take the same English
// name, the second keeps its internal name (no datum is overwritten, unless that name collides too, in
// which case assignment replaces in place, as a Python dict assignment does). Enumeration values translate
// only under a known enumeration key and only when the value is a known name; free text never changes. A
// nil translator translates nothing.
func Translate(v Value, tr *Translator) Value {
	switch v.Kind {
	case ValueObject:
		out := NewOrderedObject()
		for _, field := range v.Object.Fields() {
			translated := Translate(field.Value, tr)
			if tr != nil {
				if _, isEnum := tr.nameValue(CategoryEnumKeys, field.Key); isEnum {
					translated = translateEnumValue(translated, tr)
				}
			}
			key := field.Key
			if tr != nil {
				if english, ok := tr.nameValue(CategoryKeys, field.Key); ok {
					key = english
				}
			}
			if _, collides := out.Get(key); collides {
				key = field.Key
			}
			out.Set(key, translated)
		}
		return ObjectValue(out)
	case ValueList:
		items := make([]Value, len(v.List))
		for i, item := range v.List {
			items[i] = Translate(item, tr)
		}
		return ListValue(items)
	case ValueNull, ValueBool, ValueString, ValueInt, ValueFloat:
		return v.Clone()
	default:
		return v.Clone()
	}
}

// translateEnumValue is `sortie._valeur`: known enumeration names become English, recursively in lists;
// every other datum stands.
func translateEnumValue(v Value, tr *Translator) Value {
	switch v.Kind {
	case ValueString:
		return StringValue(tr.Name(CategoryValues, v.Text))
	case ValueList:
		items := make([]Value, len(v.List))
		for i, item := range v.List {
			items[i] = translateEnumValue(item, tr)
		}
		return ListValue(items)
	case ValueNull, ValueBool, ValueInt, ValueFloat, ValueObject:
		return v.Clone()
	default:
		return v.Clone()
	}
}

// CommandName is `sortie.nom_commande`: each word of an internal command name in English
// ("preflight ouvrir" becomes "preflight open"). Whitespace runs collapse, as Python's split does.
func CommandName(name string, tr *Translator) string {
	words := strings.Fields(name)
	for i, word := range words {
		if tr != nil {
			words[i] = tr.Name(CategoryCommands, word)
		}
	}
	return strings.Join(words, " ")
}

// TranslateEnvelope is `sortie.enveloppe`: the translated envelope, with the command it names translated
// too when it holds one (`command`, or `commande` before translation).
func TranslateEnvelope(v Value, tr *Translator) Value {
	translated := Translate(v, tr)
	if translated.Kind != ValueObject {
		return translated
	}
	obj := translated.Object
	for _, key := range []string{"command", "commande"} {
		if value, ok := obj.Get(key); ok && value.Kind == ValueString {
			obj.Set(key, StringValue(CommandName(value.Text, tr)))
		}
	}
	return ObjectValue(obj)
}

// objectOf returns the object of a value known to hold one (an envelope just translated), empty otherwise.
func objectOf(v Value) OrderedObject {
	if v.Kind == ValueObject {
		return v.Object.Clone()
	}
	return NewOrderedObject()
}

// SuccessEnvelope is the envelope of a successful call (`cli.enveloppe_ok`, translated): ok, command,
// local_time, data, warnings, in that order. command is the internal command name; it is translated here.
func SuccessEnvelope(command string, data Value, warnings []string, now time.Time, loc *time.Location, tr *Translator) OrderedObject {
	warningItems := make([]Value, len(warnings))
	for i, warning := range warnings {
		warningItems[i] = StringValue(warning)
	}
	internal := NewOrderedObject(
		Field{Key: "ok", Value: BoolValue(true)},
		Field{Key: "commande", Value: StringValue(command)}, //nolint:misspell // French internal key, translated at the boundary
		Field{Key: "heure_paris", Value: StringValue(LocalISO(now, loc))},
		Field{Key: "donnees", Value: data},
		Field{Key: "avertissements", Value: ListValue(warningItems)},
	)
	return objectOf(TranslateEnvelope(ObjectValue(internal), tr))
}

// RefusalEnvelope is the envelope of a guardrail refusal (`cli.enveloppe_refus`, translated): ok, command,
// local_time, refusal (the first), refusals (all), before the error block is inserted. An empty refusal
// list gives a null refusal and an empty refusals list; Python would crash on the first, and no guardrail
// should raise none. Refusal codes are public from the catalogue, so translation leaves them standing.
func RefusalEnvelope(command string, refusals []Refusal, now time.Time, loc *time.Location, tr *Translator) OrderedObject {
	items := make([]Value, len(refusals))
	for i, refusal := range refusals {
		items[i] = refusalValue(refusal)
	}
	first := NullValue()
	if len(items) > 0 {
		first = items[0]
	}
	internal := NewOrderedObject(
		Field{Key: "ok", Value: BoolValue(false)},
		Field{Key: "commande", Value: StringValue(command)}, //nolint:misspell // French internal key, translated at the boundary
		Field{Key: "heure_paris", Value: StringValue(LocalISO(now, loc))},
		Field{Key: "refus", Value: first},
		Field{Key: "refus_tous", Value: ListValue(items)},
	)
	return objectOf(TranslateEnvelope(ObjectValue(internal), tr))
}

// refusalValue is one refusal as the envelope keeps it, with the public code (the shape Refusal marshals). The rule
// keeps its internal key, as in Python's refusal: a rule that names an enumeration (`proposition`, `parole`) becomes
// English at the boundary.
func refusalValue(r Refusal) Value {
	rule := NullValue()
	if r.Rule != "" {
		rule = StringValue(r.Rule)
	}
	fields := []Field{
		{Key: "code", Value: StringValue(PublicCode(r.Code))},
		{Key: "reason", Value: StringValue(r.Reason)},
		{Key: "regle", Value: rule}, //nolint:misspell // internal key: an enumeration, translated at the boundary as Python's
	}
	if r.RuleFirst {
		fields[1], fields[2] = fields[2], fields[1]
	}
	if r.Messages != nil {
		refs := make([]Value, len(r.Messages))
		for i, ref := range r.Messages {
			refs[i] = StringValue(ref)
		}
		fields = append(fields, Field{Key: "messages", Value: ListValue(refs)})
	}
	if r.Excerpt != nil {
		fields = append(fields, Field{Key: "excerpt", Value: StringValue(*r.Excerpt)})
	}
	if r.Position != nil {
		fields = append(fields, Field{Key: "position", Value: IntValue(int64(*r.Position))})
	}
	if r.QualificationRequired != nil {
		fields = append(fields, Field{Key: "qualification_requise", Value: r.QualificationRequired.Clone()}) //nolint:misspell // internal key, translated at the boundary
	}
	for _, detail := range r.Details {
		fields = append(fields, Field{Key: detail.Key, Value: detail.Value.Clone()})
	}
	return ObjectValue(NewOrderedObject(fields...))
}

// FailureEnvelope is the envelope of a failed call (`cli.echec` with `ecrire_sortie`): a refusal failure
// keeps command, local_time, error, refusal, refusals; any other failure keeps ok, command, error, with no
// local_time, as Python builds it. The error block stands just after the command (after local_time for a
// refusal), inserted after translation and never translated itself. A nil failure answers as usage.
func FailureEnvelope(command string, failure Failure, now time.Time, loc *time.Location, tr *Translator) OrderedObject {
	if failure == nil {
		failure = &AppError{}
	}
	var refusals *RefusalsError
	if errors.As(failure, &refusals) {
		base := RefusalEnvelope(command, refusals.Refusals, now, loc, tr)
		return insertError(base, errorBlockValue(refusals.Block()))
	}
	internal := NewOrderedObject(
		Field{Key: "ok", Value: BoolValue(false)},
		Field{Key: "commande", Value: StringValue(command)}, //nolint:misspell // French internal key, translated at the boundary
	)
	base := objectOf(TranslateEnvelope(ObjectValue(internal), tr))
	return insertError(base, errorBlockValue(failure.Block()))
}

// insertError places the error block where Python's `_avec_erreur` does: just before the first of
// refusal, refusals or error, else last; an error already there is replaced by this one.
func insertError(obj OrderedObject, errValue Value) OrderedObject {
	out := NewOrderedObject()
	inserted := false
	for _, field := range obj.Fields() {
		if (field.Key == "refusal" || field.Key == "refusals" || field.Key == "error") && !inserted {
			out.Set("error", errValue)
			inserted = true
		}
		if field.Key != "error" {
			out.Set(field.Key, field.Value)
		}
	}
	if !inserted {
		out.Set("error", errValue)
	}
	return out
}

// errorBlockValue is an ErrorBlock as an object Value, fields in envelope order.
func errorBlockValue(block ErrorBlock) Value {
	fix := NullValue()
	if block.Fix != nil {
		fix = StringValue(*block.Fix)
	}
	fields := []Field{
		{Key: "code", Value: StringValue(block.Code)},
		{Key: "exit", Value: IntValue(int64(block.Exit))},
		{Key: "family", Value: StringValue(block.Family)},
		{Key: "message", Value: StringValue(block.Message)},
		{Key: "reason", Value: StringValue(block.Reason)},
		{Key: "fix", Value: fix},
	}
	if block.Subcode != "" {
		fields = append(fields, Field{Key: "subcode", Value: StringValue(block.Subcode)})
	}
	if block.RetryAfter != nil {
		fields = append(fields, Field{Key: "retry_after", Value: FloatValue(*block.RetryAfter)})
	}
	return ObjectValue(NewOrderedObject(fields...))
}
