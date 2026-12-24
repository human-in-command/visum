package core

import (
	"sort"
	"strings"
)

// Stored values, byte for byte as the Python schema has them.
var (
	MandateSends          = []string{SendAuto, "proposition", "jamais"} //nolint:misspell // stored values shared with Python
	MandateMarks          = []string{"marquee", "ninja"}                //nolint:misspell // stored values shared with Python
	MandateSupervisions   = []string{SupervisionAfterEach, SupervisionAtCheckpoint, SupervisionNone, SupervisionPerPhase}
	MandateOrigins        = []string{"titulaire", "suggere", "assistant", "import"} //nolint:misspell // stored values shared with Python
	IncomingWakeupActions = []string{"activer", "desactiver", "etat"}               //nolint:misspell // internal values shared with Python
	PhaseNames            = []string{PhaseAdoption, PhaseCruise}
)

const MandateOriginOwner = "titulaire" //nolint:misspell // stored value shared with Python

var mandateLineKeys = map[string]string{
	"canal": "canal", "canal-type": "canal_type", "personne": "personne", "groupe": "groupe", //nolint:misspell // internal keys shared with Python
	"sujet": "sujet", "envoi": "envoi", "marque": "marque", "texte-marque": "texte_marque", //nolint:misspell // internal keys shared with Python
}

// A nil field was not given; an empty one was given empty.
type MandateLineDraft struct {
	Channel     *string
	ChannelType *string
	Person      *string
	Group       *string
	Topic       *string
	Send        *string
	Mark        *string
	MarkedText  *string
}

type draftScope struct {
	name  string
	value *string
}

func (d MandateLineDraft) scopes() []draftScope {
	return []draftScope{{"canal", d.Channel}, {"canal_type", d.ChannelType}, {"personne", d.Person}, //nolint:misspell // internal names shared with Python
		{"groupe", d.Group}, {"sujet", d.Topic}} //nolint:misspell // internal names shared with Python
}

func usageError(reason string) error { return &AppError{Code: "usage", Reason: reason} }

func lineOptionName(field string, tr *Translator) string {
	return tr.OptionName("--"+strings.ReplaceAll(field, "_", "-"), "")
}

// A scope or mark without --send describes no line: refused, never ignored.
func CheckMandateOptions(d MandateLineDraft, tr *Translator) error {
	alone := []string{}
	for _, s := range append(d.scopes(), draftScope{"marque", d.Mark}, draftScope{"texte_marque", d.MarkedText}) { //nolint:misspell // internal names shared with Python
		if s.value != nil {
			alone = append(alone, lineOptionName(s.name, tr))
		}
	}
	if len(alone) > 0 && (d.Send == nil || *d.Send == "") {
		return usageError(tr.T("msg.services_regles.scope_without_send",
			StringParam("options", strings.Join(alone, ", "))))
	}
	return nil
}

func ParseMandateLineText(text string, tr *Translator) (MandateLineDraft, error) {
	raw := map[string]string{}
	for _, part := range strings.Split(text, ";") {
		if pythonStrip(part) == "" {
			continue
		}
		key, value, found := strings.Cut(part, "=")
		if !found {
			return MandateLineDraft{}, usageError(tr.T("msg.services_regles.line_bad_part", StringParam("part", part)))
		}
		key = pythonStrip(key)
		field, known := mandateLineKeys[key]
		if !known {
			allowed := make([]string, 0, len(mandateLineKeys))
			for k := range mandateLineKeys {
				allowed = append(allowed, strings.TrimLeft(tr.OptionName("--"+k, ""), "-"))
			}
			sort.Strings(allowed)
			return MandateLineDraft{}, usageError(tr.T("msg.services_regles.line_unknown_key",
				StringParam("cle", key), StringParam("permises", strings.Join(allowed, ", ")))) //nolint:misspell // locale parameter name shared with Python
		}
		raw[field] = pythonStrip(value)
	}
	pick := func(field string) *string {
		if value, ok := raw[field]; ok {
			return &value
		}
		return nil
	}
	return MandateLineDraft{Channel: pick("canal"), ChannelType: pick("canal_type"), Person: pick("personne"), //nolint:misspell // internal names shared with Python
		Group: pick("groupe"), Topic: pick("sujet"), Send: pick("envoi"), Mark: pick("marque"), //nolint:misspell // internal names shared with Python
		MarkedText: pick("texte_marque")}, nil //nolint:misspell // internal name shared with Python
}

// Refuses an empty scope, an unknown channel type, an automatic line without scope, or a send or mark outside its list.
func CheckMandateLine(d MandateLineDraft, defaultMark string, tr *Translator) (string, string, error) {
	given := false
	for _, s := range d.scopes() {
		if s.value == nil {
			continue
		}
		given = true
		if pythonStrip(*s.value) == "" {
			return "", "", usageError(tr.T("msg.services_regles.line_empty_scope",
				StringParam("cle", strings.TrimLeft(lineOptionName(s.name, tr), "-"))))
		}
	}
	if d.ChannelType != nil && !containsText(StyleChannelTypes, *d.ChannelType) {
		return "", "", usageError(tr.T("msg.services_regles.line_bad_channel_type",
			StringParam("recu", *d.ChannelType), StringParam("valides", strings.Join(StyleChannelTypes, "|"))))
	}
	if d.Send != nil && *d.Send == SendAuto && !given {
		return "", "", usageError(tr.T("msg.services_regles.line_auto_needs_scope"))
	}
	if d.Send == nil || !containsText(MandateSends, *d.Send) {
		var received any
		if d.Send != nil {
			received = *d.Send
		}
		return "", "", usageError(tr.T("msg.services_regles.line_bad_send",
			StringParam("valides", strings.Join(MandateSends, "|")), Param{Key: "recu", Value: received}))
	}
	mark := defaultMark
	if d.Mark != nil && *d.Mark != "" {
		mark = *d.Mark
	}
	if !containsText(MandateMarks, mark) {
		return "", "", usageError(tr.T("msg.services_regles.line_bad_mark",
			StringParam("valides", strings.Join(MandateMarks, "|"))))
	}
	return *d.Send, mark, nil
}

func MandatePersonOrGroupError(tr *Translator) error {
	return usageError(tr.T("msg.services_regles.line_person_or_group"))
}

func containsText(list []string, value string) bool {
	for _, item := range list {
		if item == value {
			return true
		}
	}
	return false
}

// Refuses a decision on a mandate in another state; states are cited by their English names.
func MandateStateError(id int64, state string, expected []string, tr *Translator) error {
	names := make([]string, len(expected))
	for i, s := range expected {
		names[i] = tr.Value(s)
	}
	return &AppError{Code: codeStateConflict, Reason: tr.T("msg.services_regles.mandate_bad_state",
		IntParam("id", id), StringParam("etat", tr.Value(state)), StringParam("attendu", strings.Join(names, "|")))}
}

func MandateReviewStateError(id int64, state string, tr *Translator) error {
	return &AppError{Code: codeStateConflict, Reason: tr.T("msg.services_regles.review_needs_active",
		IntParam("id", id), StringParam("etat", tr.Value(state)))}
}

func MandateNotFoundError(id int64, tr *Translator) error {
	return &AppError{Code: codeMandateNotFound, Reason: tr.T("msg.services_regles.mandate_not_found",
		IntParam("id", id))}
}

func MandateReviewReason(remark string, tr *Translator) string {
	reason := tr.T("msg.services_regles.review_kept")
	if remark != "" {
		reason += " — " + remark
	}
	return reason
}

// Wall time in loc, no zone; an empty text is no end date.
func MandateExpiry(text string, parse func(string) (string, error), tr *Translator) (*string, error) {
	if text == "" {
		return nil, nil
	}
	at, err := parse(text)
	if err != nil {
		return nil, usageError(tr.T("msg.services_regles.expires_at_bad_date"))
	}
	return &at, nil
}

// An owner origin without an approval is refused.
func MandateOrigin(given string, approved bool, tr *Translator) (string, error) {
	origin := given
	if origin == "" {
		origin = "assistant"
		if approved {
			origin = MandateOriginOwner
		}
	}
	if origin == MandateOriginOwner && !approved {
		return "", usageError(tr.T("msg.services_regles.owner_origin_needs_approval"))
	}
	return origin, nil
}

func MandateNeedsLineError(tr *Translator) error {
	return usageError(tr.T("msg.services_regles.mandate_needs_line"))
}

func MandateNoAutoLineError(id int64, tr *Translator) error {
	return usageError(tr.T("msg.services_regles.no_auto_line", IntParam("id", id)))
}
