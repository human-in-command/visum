// The matrix lines and state changes of a mandate as pure checks (ported from the write side of
// `assistant/services_regles.py`): which options describe a line, which scope a line has, what a `--line` text
// says, which send and mark it carries, and which state a mandate must be in for each owner decision. Pure: the
// references a line names are resolved by the store afterwards; nothing here reads or writes anything.

package core

import (
	"sort"
	"strings"
)

// Stored values of a mandate and its lines, shared with the Python schema byte for byte.
var (
	// MandateSends are the send modes of a matrix line (`ENVOIS`).
	MandateSends = []string{SendAuto, "proposition", "jamais"} //nolint:misspell // stored values shared with Python
	// MandateMarks are the marks of a matrix line (`MARQUES`).
	MandateMarks = []string{"marquee", "ninja"} //nolint:misspell // stored values shared with Python
	// MandateSupervisions are the supervision values of a mandate (`SUPERVISIONS`).
	MandateSupervisions = []string{SupervisionAfterEach, SupervisionAtCheckpoint, SupervisionNone, SupervisionPerPhase}
	// MandateOrigins are the origins of a mandate.
	MandateOrigins = []string{"titulaire", "suggere", "assistant", "import"} //nolint:misspell // stored values shared with Python
	// IncomingWakeupActions are the actions of `wakeup incoming`.
	IncomingWakeupActions = []string{"activer", "desactiver", "etat"} //nolint:misspell // internal values shared with Python
	// PhaseNames are the operating phases `phase set` accepts.
	PhaseNames = []string{PhaseAdoption, PhaseCruise}
)

// MandateOriginOwner is the origin of a mandate the owner set.
const MandateOriginOwner = "titulaire" //nolint:misspell // stored value shared with Python

// mandateLineKeys maps the keys of a `--line` text to the fields of a line (`CLES_LIGNE`).
var mandateLineKeys = map[string]string{
	"canal": "canal", "canal-type": "canal_type", "personne": "personne", "groupe": "groupe", //nolint:misspell // internal keys shared with Python
	"sujet": "sujet", "envoi": "envoi", "marque": "marque", "texte-marque": "texte_marque", //nolint:misspell // internal keys shared with Python
}

// MandateLineDraft is one matrix line as given, before its references are resolved. A nil field was not given;
// an empty one was given empty.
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

// draftScope is one scope field of a line: its internal option name and its value.
type draftScope struct {
	name  string
	value *string
}

// scopes are the scope fields of a line, in the order the reference checks them (`PORTEES_LIGNE`).
func (d MandateLineDraft) scopes() []draftScope {
	return []draftScope{{"canal", d.Channel}, {"canal_type", d.ChannelType}, {"personne", d.Person}, //nolint:misspell // internal names shared with Python
		{"groupe", d.Group}, {"sujet", d.Topic}} //nolint:misspell // internal names shared with Python
}

// usageError is an invalid call (`ErreurUsage` without a code).
func usageError(reason string) error { return &AppError{Code: "usage", Reason: reason} }

// lineOptionName is the English option of an internal field (`nom_option_en("--" + k.replace("_", "-"))`).
func lineOptionName(field string, tr *Translator) string {
	return tr.OptionName("--"+strings.ReplaceAll(field, "_", "-"), "")
}

// CheckMandateOptions refuses a scope or a mark given to `mandate set` without `--send`: it describes no line,
// so it is refused, never ignored (`controler_options_mandat`).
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

// ParseMandateLineText reads one `--line` text (`_ligne_depuis_texte`): `key=value` parts split by `;`, blank
// parts skipped, keys among the line keys only. A key given twice keeps its last value.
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

// CheckMandateLine checks a line before any lookup (`controler_portee` then the send and mark of `_ligne`): a
// scope given empty, an unknown channel type, an automatic line without scope, a send or a mark outside the
// closed lists are refused. It answers the send and the mark the line will carry; defaultMark is the configured
// default, used when the line names none.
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

// MandatePersonOrGroupError refuses a line that names a person and a group at once.
func MandatePersonOrGroupError(tr *Translator) error {
	return usageError(tr.T("msg.services_regles.line_person_or_group"))
}

// containsText reports whether list holds value.
func containsText(list []string, value string) bool {
	for _, item := range list {
		if item == value {
			return true
		}
	}
	return false
}

// MandateStateError refuses an owner decision on a mandate in another state (`_changer_etat`): a conflict, the
// states cited by their English names in English.
func MandateStateError(id int64, state string, expected []string, tr *Translator) error {
	names := make([]string, len(expected))
	for i, s := range expected {
		names[i] = tr.Value(s)
	}
	return &AppError{Code: codeStateConflict, Reason: tr.T("msg.services_regles.mandate_bad_state",
		IntParam("id", id), StringParam("etat", tr.Value(state)), StringParam("attendu", strings.Join(names, "|")))}
}

// MandateReviewStateError refuses the review of a mandate that is not active.
func MandateReviewStateError(id int64, state string, tr *Translator) error {
	return &AppError{Code: codeStateConflict, Reason: tr.T("msg.services_regles.review_needs_active",
		IntParam("id", id), StringParam("etat", tr.Value(state)))}
}

// MandateNotFoundError refuses an unknown mandate id.
func MandateNotFoundError(id int64, tr *Translator) error {
	return &AppError{Code: codeMandateNotFound, Reason: tr.T("msg.services_regles.mandate_not_found",
		IntParam("id", id))}
}

// MandateReviewReason is the journal reason of a monthly review: kept, with the owner's remark when there is one.
func MandateReviewReason(remark string, tr *Translator) string {
	reason := tr.T("msg.services_regles.review_kept")
	if remark != "" {
		reason += " — " + remark
	}
	return reason
}

// MandateExpiry reads the optional end date of a mandate (`--expires-at`), wall time in loc without a zone. An
// empty text is no end date.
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

// MandateOrigin is the origin a new mandate records: the one given, else the owner's when an approval backs it,
// else the assistant's. An owner origin without an approval is refused.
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

// MandateNeedsLineError refuses a mandate without any matrix line.
func MandateNeedsLineError(tr *Translator) error {
	return usageError(tr.T("msg.services_regles.mandate_needs_line"))
}

// MandateNoAutoLineError refuses `mandate topics` on a mandate without an automatic line.
func MandateNoAutoLineError(id int64, tr *Translator) error {
	return usageError(tr.T("msg.services_regles.no_auto_line", IntParam("id", id)))
}
