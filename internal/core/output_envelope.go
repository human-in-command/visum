// An error block is inserted after translation and never translated itself.

package core

import (
	"errors"
	"strings"
	"time"
)

// On a clash of English names the second key keeps its internal name, so no datum is overwritten.
// Free text never changes; a nil translator translates nothing.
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

func CommandName(name string, tr *Translator) string {
	if tr != nil {
		if full := tr.Name(CategoryCommands, name); full != name {
			return full
		}
	}
	words := strings.Fields(name)
	for i, word := range words {
		if tr != nil {
			words[i] = tr.Name(CategoryCommands, word)
		}
	}
	return strings.Join(words, " ")
}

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

func objectOf(v Value) OrderedObject {
	if v.Kind == ValueObject {
		return v.Object.Clone()
	}
	return NewOrderedObject()
}

// Keys in order: ok, command, local_time, data, warnings.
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

// An empty list gives a null refusal and an empty refusals list.
// Refusal codes are public and are never translated.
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

func AdvisedBlock(failure Failure, tr *Translator) ErrorBlock {
	block := failure.Block()
	texts := []string{block.Reason}
	var refusals *RefusalsError
	if errors.As(failure, &refusals) {
		for _, refusal := range refusals.Refusals {
			texts = append(texts, refusal.Reason)
		}
	}
	block.Fix = tr.Advise(block.Fix, texts...)
	return block
}

// A nil failure answers as usage.
func FailureEnvelope(command string, failure Failure, now time.Time, loc *time.Location, tr *Translator) OrderedObject {
	if failure == nil {
		failure = &AppError{}
	}
	var refusals *RefusalsError
	if errors.As(failure, &refusals) {
		base := RefusalEnvelope(command, refusals.Refusals, now, loc, tr)
		return insertError(base, errorBlockValue(AdvisedBlock(failure, tr)))
	}
	internal := NewOrderedObject(
		Field{Key: "ok", Value: BoolValue(false)},
		Field{Key: "commande", Value: StringValue(command)}, //nolint:misspell // French internal key, translated at the boundary
	)
	base := objectOf(TranslateEnvelope(ObjectValue(internal), tr))
	return insertError(base, errorBlockValue(AdvisedBlock(failure, tr)))
}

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
