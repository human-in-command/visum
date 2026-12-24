//nolint:misspell // the internal keys and values are French, translated at the boundary
package core

import (
	"strings"
	"unicode/utf8"
)

const CodeUncertainSendInChat = "send_uncertain"

// Limit is 0 without a length limit; Creation is nil for an existing conversation.
type FirstSendSummary struct {
	Mode        SendMode
	DefaultMark string
	AutoWay     bool
	Simulated   bool
	TargetKind  string
	MarkedText  string
	Refusals    []Refusal
	People      string
	Channel     string
	NewChat     bool
	Preflight   string
	Plain       bool
	Limit       int
	HTML        *string
	Images      []InspectedAttachment
	Creation    *Value
	Moved       []Value
}

func FirstSendSummaryValue(s FirstSendSummary, tr *Translator) Value {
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
	preflight := s.Preflight
	if preflight == "" {
		preflight = tr.M("msg.services_chat.preflight_missing")
	}
	obj := NewOrderedObject(
		Field{Key: "marque_calculee", Value: StringValue(MarkSentence(s.Mode.Mark, s.Mode.MarkedText, false, tr))},
		Field{Key: "autorise", Value: BoolValue(len(s.Refusals) == 0)},
		Field{Key: "simule", Value: BoolValue(s.Simulated)},
		Field{Key: "mode", Value: StringValue(s.Mode.Send)},
		Field{Key: "voie", Value: StringValue(way)},
		Field{Key: "marque", Value: StringValue(s.Mode.Mark)},
		Field{Key: "marque_defaut", Value: StringValue(s.DefaultMark)},
		Field{Key: "marque_surchargee", Value: BoolValue(s.Mode.Mark != s.DefaultMark)},
		Field{Key: "type_cible", Value: StringValue(s.TargetKind)},
		Field{Key: "texte_final", Value: StringValue(s.MarkedText)},
		Field{Key: "taille_texte", Value: IntValue(int64(len([]rune(s.MarkedText))))},
		Field{Key: "refus", Value: ListValue(refusals)},
		Field{Key: "explication_mode", Value: ListValue(explanation)},
		Field{Key: "personne", Value: StringValue(s.People)},
		Field{Key: "canal", Value: StringValue(s.Channel)},
		Field{Key: "nouveau_chat", Value: BoolValue(s.NewChat)},
		Field{Key: "preflight", Value: StringValue(preflight)},
	)
	switch {
	case s.Plain && s.Limit > 0:
		obj.Set("limite", IntValue(int64(s.Limit)))
	case !s.Plain && s.HTML != nil:
		obj.Set("taille_html_octets", IntValue(int64(len(*s.HTML))))
		obj.Set("limite_html_octets", IntValue(TeamsHTMLLimit))
		obj.Set("html_teams", StringValue(*s.HTML))
	}
	if len(s.Images) > 0 {
		obj.Set("images_en_ligne", AttachmentPublicValue(s.Images))
	}
	if s.Creation != nil {
		obj.Set("creation_du_chat", *s.Creation)
	}
	if len(s.Moved) > 0 {
		obj.Set("discussion_a_bouge", ListValue(s.Moved))
	}
	return ObjectValue(obj)
}

// ChatRef is "" when no creation opened the conversation.
type FirstSendDone struct {
	SendID        int64
	ProposalID    int64
	ChannelID     int64
	ChatRef       string
	MessageRef    string
	Status        int
	Approval      string
	Journal       string
	Report        *SendReport
	HTML          *string
	Commitment    bool
	ImagesCheck   *Value
	Deferred      *OwedQualifications
	MemoryPrompts *OrderedObject
}

func FirstSendDoneValue(summary FirstSendSummary, done FirstSendDone, tr *Translator) Value {
	out := FirstSendSummaryValue(summary, tr).Object
	ref, status, chat, html := NullValue(), NullValue(), NullValue(), NullValue()
	if done.MessageRef != "" {
		ref = StringValue(done.MessageRef)
	}
	if done.Status != 0 {
		status = IntValue(int64(done.Status))
	}
	if done.ChatRef != "" {
		chat = StringValue(done.ChatRef)
	}
	if done.HTML != nil {
		html = StringValue(*done.HTML)
	}
	for _, f := range []Field{{Key: "envoye", Value: BoolValue(true)}, {Key: "envoi_id", Value: IntValue(done.SendID)},
		{Key: "proposition_id", Value: IntValue(done.ProposalID)}, {Key: "ref_message", Value: ref},
		{Key: "http", Value: status}, {Key: "canal_id", Value: IntValue(done.ChannelID)}, {Key: "chat", Value: chat},
		{Key: "parole", Value: StringValue(done.Approval)}, {Key: "journal", Value: StringValue(done.Journal)},
		{Key: "compte_rendu", Value: SendReportValue(done.Report)}, {Key: "html", Value: html}} {
		out.Set(f.Key, f.Value)
	}
	if done.Commitment {
		out.Set("a_noter", StringValue(tr.M("msg.services_suite.after_commitment", StringParam("id", "ID"))))
	}
	if done.ImagesCheck != nil {
		out.Set("controle_images", *done.ImagesCheck)
	}
	if done.Deferred != nil {
		out.Set("qualification_differee", QualificationReminderValue(done.Deferred))
	}
	if done.MemoryPrompts != nil {
		out.Set("memory_prompts", ObjectValue(*done.MemoryPrompts))
	}
	return ObjectValue(out)
}

// PairTarget is nil unless a conversation of two is to be created; UncertainSend is nil without one.
type FirstSendChecks struct {
	PairTarget    *ChatTarget
	GroupRefusals []string
	UncertainSend *int64
	TargetSealed  bool // the person the first message is addressed to is sealed: refuse person_sealed
}

func FirstSendRefusals(c FirstSendChecks, tr *Translator) []Refusal {
	refusals := sealedPersonRefusals(c.TargetSealed, tr)
	if c.PairTarget != nil && c.PairTarget.Refusal != "" {
		refusals = append(refusals, Refusal{Code: CodeCannotCreateChat, RuleFirst: true,
			Rule: tr.T("msg.services_chat.rule_pair_chat"), Reason: c.PairTarget.Refusal})
	}
	if len(c.GroupRefusals) > 0 {
		refusals = append(refusals, Refusal{Code: CodeCannotCreateChat, RuleFirst: true,
			Rule: tr.T("msg.services_chat.rule_group"), Reason: strings.Join(c.GroupRefusals, tr.ListSeparator())})
	}
	if c.UncertainSend != nil {
		refusals = append(refusals, Refusal{Code: CodeUncertainSendInChat, RuleFirst: true,
			Rule:   tr.T("msg.services_chat.rule_single_send"),
			Reason: tr.M("msg.services_chat.uncertain_send_in_chat", IntParam("envoi", *c.UncertainSend))})
	}
	return refusals
}

// Empty when the person has no account to invite.
func PlannedPairCalls(target ChatTarget, pseudoRef string, tr *Translator) Value {
	if target.User == "" {
		return ListValue([]Value{})
	}
	return ListValue([]Value{
		plannedCall("POST", "/chats", tr.T("msg.services_chat.call_create_pair"),
			Field{Key: "membres", Value: ListValue([]Value{StringValue(tr.T("msg.services_chat.owner_me")),
				StringValue(target.User + " (" + target.By + ")")})}),
		plannedCall("GET", "/chats/{chat}/members", tr.T("msg.services_chat.call_reread_pair")),
		plannedCall("POST", "/chats/{chat}/messages", tr.T("msg.services_chat.call_message")),
		plannedBase(pseudoRef, tr),
	})
}

// No creation when a previous attempt already made the group, which would duplicate it.
func PlannedGroupCalls(targets GroupTargets, pseudoRef, title, createdRef string, tr *Translator) Value {
	if len(targets.Refusals) > 0 {
		return ListValue([]Value{})
	}
	calls := []Value{}
	chat := "{chat}"
	if createdRef != "" {
		chat = createdRef
	} else {
		members := []Value{StringValue(tr.T("msg.services_chat.owner_me") + ", owner")}
		for _, t := range targets.Targets {
			members = append(members, StringValue(t.Name+" : "+t.User+" ("+t.By+"), owner"))
		}
		titleValue := NullValue()
		if title != "" {
			titleValue = StringValue(title)
		}
		calls = append(calls, ObjectValue(NewOrderedObject(Field{Key: "methode", Value: StringValue("POST")},
			Field{Key: "chemin", Value: StringValue("/chats")}, Field{Key: "chatType", Value: StringValue("group")},
			Field{Key: "topic", Value: titleValue},
			Field{Key: "role", Value: StringValue(tr.T("msg.services_chat.call_create_group"))},
			Field{Key: "membres", Value: ListValue(members)})))
	}
	return ListValue(append(calls,
		plannedCall("GET", "/chats/"+chat+"/members", tr.T("msg.services_chat.call_reread_group",
			IntParam("n", int64(len(targets.Targets))))),
		plannedCall("POST", "/chats/"+chat+"/messages", tr.T("msg.services_chat.call_message")),
		plannedBase(pseudoRef, tr)))
}

func plannedCall(method, path, role string, extra ...Field) Value {
	fields := append([]Field{{Key: "methode", Value: StringValue(method)}, {Key: "chemin", Value: StringValue(path)},
		{Key: "role", Value: StringValue(role)}}, extra...)
	return ObjectValue(NewOrderedObject(fields...))
}

func plannedBase(pseudoRef string, tr *Translator) Value {
	return ObjectValue(NewOrderedObject(Field{Key: "base",
		Value: StringValue(tr.T("msg.services_chat.call_channel_takes_id", StringParam("ref", pseudoRef)))}))
}

func WithCalls(render, calls Value) Value {
	if render.Kind != ValueObject {
		return render
	}
	obj := render.Object.Clone()
	obj.Set("appels_graph_prevus", calls)
	return ObjectValue(obj)
}

// nil below 300. A 5xx may have left the message, so its outcome is uncertain.
// Anything else is certain.
func FirstSendHTTPFailure(label string, status int, tr *Translator) error {
	if status < 300 {
		return nil
	}
	failure := &ConnectorError{Code: CodeExternal, Status: status, Reason: tr.T("msg.services_chat.http_error",
		StringParam("systeme", label), IntParam("http", int64(status)))}
	if status >= 500 {
		failure.Code = CodeWriteUncertain
	}
	return failure
}

// The reservation is kept: it blocks any second send until someone checks the conversation.
func UncertainFirstSendFailure(sendID int64, names string, cause error, tr *Translator) error {
	detail := cause.Error()
	if utf8.RuneCountInString(detail) > sendUncertainDetailRunes {
		detail = string([]rune(detail)[:sendUncertainDetailRunes])
	}
	return &ConnectorError{Code: CodeWriteUncertain, Reason: tr.T("msg.services_chat.uncertain_send",
		StringParam("noms", names), IntParam("envoi", sendID), StringParam("erreur", pythonFailureKind(cause)),
		StringParam("detail", detail))}
}

func FirstSendReportSummary(sendID int64, tr *Translator) string {
	return tr.T("msg.services_chat.auto_send_summary", IntParam("envoi", sendID))
}
