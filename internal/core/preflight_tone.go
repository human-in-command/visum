// The tone check of a pre-flight text, as `verifier_ton_ou_reutiliser` of `assistant/services_style.py` hands it to the
// confirmation: which style rules of the context count, and the verdict as the context keeps it. Pure.

package core

// DecodeJSON reads one whole JSON document to a Value, keeping the order of its keys and telling whole numbers from
// decimals.
func DecodeJSON(document string) (Value, error) { return decodeValue([]byte(document)) }

// ToneStylesOf reads the style rules a pre-flight context holds (`_styles_valides`): one rule or a list of them, each
// either the rule itself or an object that holds it under `style`. Only the rules the owner validated are kept.
func ToneStylesOf(styles Value) []ToneStyle {
	items := styles.List // a list; any other kind has none
	if styles.Kind == ValueObject {
		items = []Value{styles}
	}
	out := []ToneStyle{}
	for _, item := range items {
		if item.Kind != ValueObject {
			continue
		}
		validation, _ := item.Object.Get("validation")
		if validation.Kind != ValueString || validation.Text != StyleValidationValidated {
			continue
		}
		body := item
		if inner, ok := item.Object.Get("style"); ok && inner.Kind == ValueObject {
			body = inner
		}
		out = append(out, ToneStyle{Validation: StyleValidationValidated, Register: textOf(body.Object, "registre"),
			Length: textOf(body.Object, "longueur"), Emojis: textOf(body.Object, "emojis")})
	}
	return out
}

// textOf is a field that holds text, "" when it is missing or holds anything else.
func textOf(obj OrderedObject, key string) string {
	if v, ok := obj.Get(key); ok && v.Kind == ValueString {
		return v.Text
	}
	return ""
}

// ToneCheckValue is a computed tone check as the context stores it (`evaluer_ton`).
func ToneCheckValue(check ToneCheck) Value {
	features := make([]Value, len(check.Features))
	for i, feature := range check.Features {
		features[i] = StringValue(feature)
	}
	contributions := NewOrderedObject()
	for _, c := range check.Contributions {
		contributions.Set(c.Feature, FloatValue(c.Value))
	}
	score := FloatValue(check.Score)
	if check.Score == 0 && len(check.Contributions) == 0 && !check.NoText {
		score = IntValue(0) // Python: `round(min(1.0, sum({}.values())), 3)` is the integer 0
	}
	return ObjectValue(NewOrderedObject(
		Field{Key: "score", Value: score},
		Field{Key: "threshold", Value: FloatValue(check.Threshold)},
		Field{Key: "alert", Value: BoolValue(check.Alert)},
		Field{Key: "features", Value: ListValue(features)},
		Field{Key: "contributions", Value: ObjectValue(contributions)},
		Field{Key: "sample_size", Value: IntValue(int64(check.SampleSize))},
	))
}
