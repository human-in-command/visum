//nolint:misspell // the internal keys and values are French, translated at the boundary
package core

// HTML is nil for a mail or a plain-text connector; Preflight is "" when none was given.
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
	Images      []InspectedAttachment
	Moved       []Value
}

// An empty rule is kept as an empty text.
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
		Field{Key: "html_teams", Value: html},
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
