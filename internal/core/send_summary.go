// The answer of a send checked without sending (ported from the `resume` of `cmd_envoyer` in
// `assistant/services_envoi.py`): the mode and the mark it would leave under, the text and the body, every refusal with
// the internal code Python keeps in its data, and the messages that arrived since the pre-flight.

//nolint:misspell // the internal keys and values are French, translated at the boundary
package core

// SendSummary is what a dry run of a send reports. HTML is nil for a mail or a plain-text connector; Preflight is the
// reference given, "" when none was.
type SendSummary struct {
	Mode        SendMode
	DefaultMark string
	AutoWay     bool
	Simulated   bool
	TargetKind  string
	MarkedText  string
	HTML        *string
	Refusals    []Refusal
	Channel     string
	Preflight   string
	Images      []InspectedAttachment // the inline images, numbered for the hosted contents
	Moved       []Value
}

// SendRefusalValue is a refusal as Python keeps it in the data of a send: its internal code, its rule and its reason in
// the order the refusal was written, an empty rule kept as text, and the messages it shows.
func SendRefusalValue(r Refusal) Value {
	code := r.Code
	if entry, ok := Lookup(code); ok {
		code = entry.Internal
	}
	fields := []Field{{Key: "code", Value: StringValue(code)}, {Key: "raison", Value: StringValue(r.Reason)},
		{Key: "regle", Value: StringValue(r.Rule)}}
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
	return ObjectValue(NewOrderedObject(fields...))
}

// SendSummaryValue is the data of a dry run, in Python's key order.
func SendSummaryValue(s SendSummary, tr *Translator) Value {
	refusals := make([]Value, len(s.Refusals))
	for i, r := range s.Refusals {
		refusals[i] = SendRefusalValue(r)
	}
	explanation := make([]Value, len(s.Mode.Explanation))
	for i, line := range s.Mode.Explanation {
		explanation[i] = StringValue(line)
	}
	way := "valide"
	if s.AutoWay {
		way = SendAuto
	}
	html := NullValue()
	if s.HTML != nil {
		html = StringValue(*s.HTML)
	}
	targetKind := NullValue()
	if s.TargetKind != "" {
		targetKind = StringValue(s.TargetKind)
	}
	preflight := s.Preflight
	if preflight == "" {
		preflight = tr.M("msg.services_envoi.preflight_absent")
	}
	obj := NewOrderedObject(
		Field{Key: "marque_calculee", Value: StringValue(MarkSentence(s.Mode.Mark, s.Mode.MarkedText,
			s.TargetKind == TargetMail, tr))},
		Field{Key: "autorise", Value: BoolValue(len(s.Refusals) == 0)},
		Field{Key: "simule", Value: BoolValue(s.Simulated)},
		Field{Key: "mode", Value: StringValue(s.Mode.Send)},
		Field{Key: "voie", Value: StringValue(way)},
		Field{Key: "marque", Value: StringValue(s.Mode.Mark)},
		Field{Key: "marque_defaut", Value: StringValue(s.DefaultMark)},
		Field{Key: "marque_surchargee", Value: BoolValue(s.Mode.Mark != s.DefaultMark)},
		Field{Key: "type_cible", Value: targetKind},
		Field{Key: "texte_final", Value: StringValue(s.MarkedText)},
		Field{Key: "html", Value: html},
		Field{Key: "html_teams", Value: html}, // the former name, kept for the 1.x line
		Field{Key: "refus", Value: ListValue(refusals)},
		Field{Key: "explication_mode", Value: ListValue(explanation)},
		Field{Key: "canal", Value: StringValue(s.Channel)},
		Field{Key: "preflight", Value: StringValue(preflight)},
	)
	if len(s.Images) > 0 {
		obj.Set("images_en_ligne", AttachmentPublicValue(s.Images))
	}
	if len(s.Moved) > 0 {
		obj.Set("discussion_a_bouge", ListValue(s.Moved))
	}
	return ObjectValue(obj)
}
