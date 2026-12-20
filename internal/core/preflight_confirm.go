// The confirmation of a pre-flight (ported from `cmd_confirmer` of `assistant/services_preflight.py`, the calendar
// action) and the facts it reads from the stored row. Pure: the row and the call in, the refusal or the bound text out.
//
// The native confirmation covers the calendar action only. Everything that needs another check (a source to read
// again, a file to read, a mail to seal) is answered by Python, decided from the stored facts before anything is
// written or printed: a check that is not ported is never skipped, never turned into a warning.

package core

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// agendaTextPrefix starts the text a calendar pre-flight binds: the canonical text of the operation.
const agendaTextPrefix = "agenda:"

// Channel types a confirmation reads again at the source.
var rereadChannelTypes = []string{"chat_1a1", "chat_groupe", ChannelMail}

// ConfirmFacts is what is known of a confirmation before anyone answers it. ChannelType is "" when the channel is not
// in the database. Readable says the stored mode and context could be read. SourceNative says the connector of the
// channel is one Go answers for on chats, MailSourceNative on mail conversations. ReactionNative says the active
// connector for reaction validation is ported to Go.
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

// ConfirmsNatively says whether the confirmation is answered natively (`true`) or by Python. It is decided from the
// stored facts, before anything is written or printed: a check that is not ported is never skipped. Native: calendar,
// one-to-one or group chat messages on native sources, reactions on native chat/notes sources, and mail confirmations
// when no unported source needs to be read again (`m365` / `gmail` stay with Python for source rereads).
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
			f.SourceNative && DisclaimerCertain(f.Text)
	case PreflightActionReaction:
		return f.MailOperation == "" && f.ReactionNative && f.SourceNative &&
			(f.ChannelType == ChannelTypeChat1a1 || f.ChannelType == ChannelTypeGroupChat || f.ChannelType == ChannelNotes)
	case PreflightActionMail:
		return (f.ChannelRef == NewMailChannelRef || (f.ChannelType == ChannelMail && f.MailSourceNative)) &&
			DisclaimerCertain(f.Text)
	default:
		return false
	}
}

// storable says whether a text goes to the database as it is: valid UTF-8, no NUL.
func storable(text string) bool { return utf8.ValidString(text) && !strings.ContainsRune(text, 0) }

// PreflightModeFacts is the part of the stored mode a confirmation reads: the send mode, and the mandate that may
// allow a commitment (`engagement_du_mandat`). The mode never has none.
type PreflightModeFacts struct {
	Send                string
	CommitmentMandateID *int64
	Mark                string // "marquee" or "ninja"; "" when the mode says none
	MarkText            string // the text of the mark; "" when the mode says none
}

// ParsePreflightMode reads the stored mode. An empty or null mode is no mode. It is false when the mode is not what
// Python reads.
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

// ParseConfirmContext reads the stored context of a pre-flight and its alerts. An empty or null context is an empty
// one. It is false when the context is not what Python reads.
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

// storedAlert reads one alert of a stored context.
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

// WithSeenByAgent is the context with the summary of what the agent reviewed (`vu_par_l_agent`), kept for the audit.
// Nothing is added when the agent said nothing.
func WithSeenByAgent(context OrderedObject, seen string) OrderedObject {
	if seen == "" {
		return context
	}
	out := context.Clone()
	out.Set("vu_par_l_agent", StringValue(seen))
	return out
}

// AgendaConfirmation is a calendar pre-flight about to be confirmed, with the text and the overrides of the call.
type AgendaConfirmation struct {
	PreflightConfirmation
	Text      string
	Overrides []string
}

// BoundText is the text a confirmation binds: as sealed, its SHA-256, its length in characters.
type BoundText struct {
	Text string
	Seal string
	Size int
}

// ConfirmAgenda decides the confirmation of a calendar pre-flight (`cmd_confirmer`), in Python's order: a pre-flight
// that is over, a blocking alert, a commitment nothing allows, then the text (the canonical text of the operation),
// then the overrides of the content check (an unknown code). The answer is the refusal or the error, or the text to bind.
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

// CancelConflict is the error of a pre-flight that cannot be cancelled (`cmd_annuler`): it is used, over, or already
// cancelled. State is the state it has now.
func CancelConflict(reference, state string, tr *Translator) error {
	return &AppError{Code: "etat_conflit", //nolint:misspell // internal error code shared with Python
		Reason: tr.T("msg.services_preflight.nothing_to_cancel",
			StringParam("ref", reference), StringParam("etat", state))}
}

// ConfirmedNext is what the agent does next with a confirmed calendar or message pre-flight.
func ConfirmedNext(reference string, tr *Translator) string {
	return tr.M("msg.services_preflight.next_send", StringParam("ref", reference))
}

// ConfirmedReactionNext is what the agent does next with a confirmed reaction pre-flight.
func ConfirmedReactionNext(messageID *int64, reference string, tr *Translator) string {
	msgParam := StringParam("message", "None")
	if messageID != nil {
		msgParam = IntParam("message", *messageID)
	}
	return tr.M("msg.services_preflight.next_react", msgParam, StringParam("ref", reference))
}

// PreflightAlreadyConsumed is the refusal of a pre-flight that another call used between the reading and the write.
func PreflightAlreadyConsumed(tr *Translator) error {
	return NewRefusals(Refusal{Code: CodePreflightAlreadyUsed, Rule: tr.T("regle.preflight"),
		Reason: tr.T("refus.preflight.deja_consomme")})
}
