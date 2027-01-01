// A check not ported to Go is answered by Python, never skipped and never turned into a warning.

package core

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

const agendaTextPrefix = "agenda:"

var rereadChannelTypes = []string{"chat_1a1", "chat_groupe", ChannelMail}

// ChannelType is "" when the channel is not in the database.
type ConfirmFacts struct {
	Action           string
	MailOperation    string
	ChannelType      string
	ChannelRef       string
	Text             string
	Seen             string
	FilePath         string
	Readable         bool
	SourceNative     bool
	MailSourceNative bool
	ReactionNative   bool
}

// Decided from the stored facts before anything is written: a check that is not ported is never skipped.
func ConfirmsNatively(f ConfirmFacts) bool {
	if !f.Readable || !storable(f.Text) || !storable(f.Seen) || !storable(f.FilePath) {
		return false
	}
	switch f.Action {
	case PreflightActionAgenda:
		return f.MailOperation == "" && !containsString(rereadChannelTypes, f.ChannelType)
	case PreflightActionMessage:
		return f.MailOperation == "" &&
			(f.ChannelType == ChannelTypeChat1a1 || f.ChannelType == ChannelTypeGroupChat || f.ChannelType == ChannelNotes) &&
			f.SourceNative
	case PreflightActionReaction:
		return f.MailOperation == "" && f.ReactionNative && f.SourceNative &&
			(f.ChannelType == ChannelTypeChat1a1 || f.ChannelType == ChannelTypeGroupChat || f.ChannelType == ChannelNotes)
	case PreflightActionMail:
		return f.ChannelRef == NewMailChannelRef || (f.ChannelType == ChannelMail && f.MailSourceNative)
	default:
		return false
	}
}

func storable(text string) bool { return utf8.ValidString(text) && !strings.ContainsRune(text, 0) }

// The mode never has a mandate.
type PreflightModeFacts struct {
	Send                string
	CommitmentMandateID *int64
	Mark                string // "marquee" or "ninja"; "" when the mode says none
	MarkText            string // the text of the mark; "" when the mode says none
}

// An empty or null mode is no mode; false when the mode is not what Python reads.
func ParsePreflightMode(stored string) (PreflightModeFacts, bool) {
	var facts PreflightModeFacts
	if strings.TrimSpace(stored) == "" {
		return facts, true
	}
	value, err := decodeValue([]byte(stored))
	if err != nil {
		return facts, false
	}
	if value.Kind == ValueNull {
		return facts, true
	}
	if value.Kind != ValueObject {
		return facts, false
	}
	if send, present := value.Object.Get("envoi"); present {
		if send.Kind == ValueString {
			facts.Send = send.Text
		} else if send.Kind != ValueNull {
			return facts, false
		}
	}
	for key, target := range map[string]*string{"marque": &facts.Mark, "texte_marque": &facts.MarkText} {
		field, present := value.Object.Get(key)
		switch {
		case !present || field.Kind == ValueNull:
		case field.Kind == ValueString:
			*target = field.Text
		default:
			return facts, false
		}
	}
	key := "mandat_id"
	if _, own := value.Object.Get("engagement_mandat_id"); own {
		key = "engagement_mandat_id"
	}
	id, present := value.Object.Get(key)
	switch {
	case !present || id.Kind == ValueNull || facts.Send == SendNever || (id.Kind == ValueInt && id.Int == 0):
	case id.Kind == ValueInt:
		facts.CommitmentMandateID = &id.Int
	default:
		return facts, false
	}
	return facts, true
}

// An empty or null context is an empty one; false when it is not what Python reads.
func ParseConfirmContext(stored string) (OrderedObject, []PreflightAlert, bool) {
	empty := NewOrderedObject()
	if strings.TrimSpace(stored) == "" {
		return empty, nil, true
	}
	value, err := decodeValue([]byte(stored))
	if err != nil {
		return empty, nil, false
	}
	if value.Kind == ValueNull {
		return empty, nil, true
	}
	if value.Kind != ValueObject {
		return empty, nil, false
	}
	list, present := value.Object.Get("alertes")
	if !present {
		return value.Object, nil, true
	}
	if list.Kind != ValueList {
		return empty, nil, false
	}
	alerts := make([]PreflightAlert, 0, len(list.List))
	for _, item := range list.List {
		alert, ok := storedAlert(item)
		if !ok {
			return empty, nil, false
		}
		alerts = append(alerts, alert)
	}
	return value.Object, alerts, true
}

func storedAlert(item Value) (PreflightAlert, bool) {
	if item.Kind != ValueObject {
		return PreflightAlert{}, false
	}
	texts := [3]string{}
	for i, key := range []string{"code", "gravite", "texte"} {
		field, present := item.Object.Get(key)
		if !present || field.Kind != ValueString {
			return PreflightAlert{}, false
		}
		texts[i] = field.Text
	}
	return PreflightAlert{Code: texts[0], Severity: texts[1], Text: texts[2]}, true
}

// Kept for the audit: nothing is added when the agent said nothing.
func WithSeenByAgent(context OrderedObject, seen string) OrderedObject {
	if seen == "" {
		return context
	}
	out := context.Clone()
	out.Set("vu_par_l_agent", StringValue(seen))
	return out
}

type AgendaConfirmation struct {
	PreflightConfirmation
	Text      string
	Overrides []string
}

// Size is the length in characters; Seal is the SHA-256 of the text as sealed.
type BoundText struct {
	Text string
	Seal string
	Size int
}

func ConfirmAgenda(c AgendaConfirmation, tr *Translator) (BoundText, error) {
	if refusals := EvaluatePreflightConfirmation(c.PreflightConfirmation, tr); len(refusals) > 0 {
		return BoundText{}, NewRefusals(refusals...)
	}
	text := SealedText(c.Text)
	if !strings.HasPrefix(text, agendaTextPrefix) {
		return BoundText{}, &AppError{Reason: tr.T("erreur.preflight.agenda_texte", StringParam("ref", c.Reference))}
	}
	if _, err := CheckContentOverrides(c.Overrides, tr); err != nil {
		return BoundText{}, err
	}
	seal := SealText(text)
	if seal == "" {
		return BoundText{}, &AppError{Reason: fmt.Sprintf("pre-flight %s: the text cannot be sealed", c.Reference)}
	}
	return BoundText{Text: text, Seal: seal, Size: utf8.RuneCountInString(text)}, nil
}

func CancelConflict(reference, state string, tr *Translator) error {
	return &AppError{Code: "etat_conflit", //nolint:misspell // internal error code shared with Python
		Reason: tr.T("msg.services_preflight.nothing_to_cancel",
			StringParam("ref", reference), StringParam("etat", tr.Value(state)))}
}

func ConfirmedNext(reference string, tr *Translator) string {
	return tr.M("msg.services_preflight.next_send", StringParam("ref", reference))
}

func ConfirmedReactionNext(messageID *int64, reference string, tr *Translator) string {
	msgParam := StringParam("message", "None")
	if messageID != nil {
		msgParam = IntParam("message", *messageID)
	}
	return tr.M("msg.services_preflight.next_react", msgParam, StringParam("ref", reference))
}

func PreflightAlreadyConsumed(tr *Translator) error {
	return NewRefusals(Refusal{Code: CodePreflightAlreadyUsed, Rule: tr.T("regle.preflight"),
		Reason: tr.T("refus.preflight.deja_consomme")})
}
