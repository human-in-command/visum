// Style proposals: the pure checks around them (ported from `valider_proposition` of
// `assistant/noyau/style.py` and the pure helpers of `assistant/services_style.py`): what an import
// item may hold, how a correction parses, what comparable values a proposal normalizes to, and the
// short text put to the owner for validation. Nothing here resolves a person, a channel or a topic —
// that is the store layer's work.

package core

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

// StyleProposalFields are the fields an import item may carry (`CHAMPS_IMPORT`).
var StyleProposalFields = []string{
	"personne", "groupe", "canal_type", "canal", "sujet", "confiance", "exemples", //nolint:misspell // stored field names, shared with Python
	"tutoiement", "registre", "longueur", "emojis", "ouverture", "cloture", "langue", "notes", //nolint:misspell // stored field names, shared with Python
}

// StyleTextMax is the length bound of each free-text field (`MAX_TEXTE`).
var StyleTextMax = map[string]int{"ouverture": 120, "cloture": 120, "langue": 20, "notes": 600} //nolint:misspell // stored field names, shared with Python

// The bounds on examples (`MAX_EXEMPLES`, `MAX_EXEMPLE`).
const (
	StyleExamplesMax       = 10
	StyleExampleMaxRunes   = 240
	styleProposalTrustName = "confiance" //nolint:misspell // stored field name, shared with Python
)

// StyleEnumValues are the closed values of each enumerated field (`ENUMS`).
var StyleEnumValues = map[string][]string{
	"tutoiement": {"tu", "vous", "variable", "inconnu"},                               //nolint:misspell // stored values, shared with Python
	"registre":   {"familier", "cordial", "neutre", "formel", "technique", "inconnu"}, //nolint:misspell // stored values, shared with Python
	"longueur":   {"courte", "moyenne", "detaillee", "variable", "inconnu"},           //nolint:misspell // stored values, shared with Python
	"emojis":     {"jamais", "rare", "frequent", "inconnu"},                           //nolint:misspell // stored values, shared with Python
	"confiance":  {"faible", "moyenne", "haute"},                                      //nolint:misspell // stored values, shared with Python
}

// StyleProposal is one item of a style import file, typed for the pure check. ExtraFields names the
// fields the caller saw that the typed shape does not carry — the check refuses them, as the Python
// dict check does. Channel and Topic are the references as written (an id or a title/slug).
type StyleProposal struct {
	Person    string
	HasPerson bool
	Group     *string
	Channel   *string
	Topic     *string

	AddressForm *string
	Register    *string
	Length      *string
	Emojis      *string
	Trust       *string
	ChannelType *string
	Opening     *string
	Closing     *string
	Language    *string
	Notes       *string

	Examples    []string
	HasExamples bool
	// ExamplesValid is false when the caller found examples that cannot be read as a list of
	// non-blank texts at all (the Python check then refuses the item as a whole).
	ExamplesValid bool

	ExtraFields []string
}

// enumPointerOf reads an enumerated field pointer of a proposal.
func styleProposalEnumOf(prop StyleProposal, field string) *string {
	switch field {
	case "tutoiement":
		return prop.AddressForm
	case "registre":
		return prop.Register
	case "longueur":
		return prop.Length
	case "emojis":
		return prop.Emojis
	case styleProposalTrustName:
		return prop.Trust
	default:
		return nil
	}
}

// styleProposalTextOf reads a text-or-reference field pointer of a proposal.
func styleProposalTextOf(prop StyleProposal, field string) *string {
	switch field {
	case "canal_type":
		return prop.ChannelType
	case "canal":
		return prop.Channel
	case "sujet":
		return prop.Topic
	case "ouverture":
		return prop.Opening
	case "cloture":
		return prop.Closing
	case "langue":
		return prop.Language
	case "notes":
		return prop.Notes
	default:
		return nil
	}
}

// styleProposalIsInformative says whether a proposal carries anything worth taking in a field
// (`_informatif` on a proposal dict): past the unknown marker, a non-blank text, or examples.
func styleProposalIsInformative(prop StyleProposal, field string) bool {
	switch field {
	case "exemples":
		return prop.HasExamples && len(prop.Examples) > 0
	case "tutoiement", "registre", "longueur", "emojis":
		value := styleProposalEnumOf(prop, field)
		return value != nil && *value != "" && *value != StyleUnknown
	default:
		value := styleProposalTextOf(prop, field)
		return value != nil && strings.TrimSpace(*value) != ""
	}
}

// ValidateStyleProposal checks one import item (`valider_proposition`): the person's presence, the
// closed enumerations, the text lengths, channel-versus-type exclusivity, and the examples. It
// resolves nothing. The second answer holds the refusal lines, in the Python order.
func ValidateStyleProposal(prop StyleProposal, tr *Translator) (bool, []string) {
	tr = translatorOrEnglish(tr)
	errorsList := []string{}
	add := func(text string) { errorsList = append(errorsList, text) }
	for _, field := range prop.ExtraFields {
		add(tr.T("msg.style.unknown_field", StringParam("champ", field))) //nolint:misspell // message parameter names, shared with Python
	}
	if !prop.HasPerson || strings.TrimSpace(prop.Person) == "" {
		add(tr.T("msg.style.person_required"))
	}
	for _, field := range append(append([]string{}, StyleEnumFields...), styleProposalTrustName) {
		if value := styleProposalEnumOf(prop, field); value != nil {
			if !containsString(StyleEnumValues[field], *value) {
				add(tr.T("msg.style.out_of_range",
					StringParam("champ", field), StringParam("valeur", *value), //nolint:misspell // message parameter names, shared with Python
					StringParam("attendus", strings.Join(StyleEnumValues[field], "|")))) //nolint:misspell // message parameter names, shared with Python
			}
		}
	}
	for _, field := range []string{"canal_type", "canal", "sujet", "ouverture", "cloture", "langue", "notes"} { //nolint:misspell // stored field names, shared with Python
		value := styleProposalTextOf(prop, field)
		if value == nil {
			continue
		}
		if limit, bounded := StyleTextMax[field]; bounded && len([]rune(*value)) > limit {
			add(tr.T("msg.style.too_long",
				StringParam("champ", field), IntParam("n", int64(len([]rune(*value)))), //nolint:misspell // message parameter names, shared with Python
				IntParam("max", int64(limit))))
		}
	}
	if prop.ChannelType != nil && !containsString(StyleChannelTypes, *prop.ChannelType) {
		add(tr.T("msg.style.out_of_range",
			StringParam("champ", "canal_type"), StringParam("valeur", *prop.ChannelType), //nolint:misspell // message parameter names, shared with Python
			StringParam("attendus", strings.Join(StyleChannelTypes, "|")))) //nolint:misspell // message parameter names, shared with Python
	}
	if prop.ChannelType != nil && prop.Channel != nil {
		add(tr.T("msg.style.channel_and_type"))
	}
	if prop.HasExamples {
		valid := prop.ExamplesValid
		if valid {
			for _, example := range prop.Examples {
				if strings.TrimSpace(example) == "" {
					valid = false
				}
			}
		}
		if !valid {
			add(tr.T("msg.style.examples_list"))
		} else if len(prop.Examples) > StyleExamplesMax || anyExampleTooLong(prop.Examples) {
			add(tr.T("msg.style.examples_limits",
				IntParam("max", int64(StyleExamplesMax)), IntParam("longueur", int64(StyleExampleMaxRunes)))) //nolint:misspell // message parameter names, shared with Python
		}
	}
	if len(errorsList) == 0 {
		informative := false
		for _, field := range StyleFields {
			if styleProposalIsInformative(prop, field) {
				informative = true
			}
		}
		if !informative {
			add(tr.T("msg.style.no_field"))
		}
	}
	return len(errorsList) == 0, errorsList
}

func anyExampleTooLong(examples []string) bool {
	for _, example := range examples {
		if len([]rune(example)) > StyleExampleMaxRunes {
			return len([]rune(example)) > StyleExampleMaxRunes
		}
	}
	return false
}

// StyleProposalValues are the comparable column values of a proposal (`normaliser_valeurs`): defaults
// filled, texts trimmed or absent, examples as their JSON text.
type StyleProposalValues struct {
	AddressForm string
	Register    string
	Length      string
	Emojis      string
	Opening     *string
	Closing     *string
	Language    *string
	Notes       *string
	Examples    *string // JSON text, nil when there are no examples
	Trust       string
}

// NormalizeStyleProposal fills a proposal into its comparable values.
func NormalizeStyleProposal(prop StyleProposal) StyleProposalValues {
	valueOrUnknown := func(value *string) string {
		if value == nil || *value == "" {
			return StyleUnknown
		}
		return *value
	}
	textOrNil := func(value *string) *string {
		if value == nil || strings.TrimSpace(*value) == "" {
			return nil
		}
		trimmed := strings.TrimSpace(*value)
		return &trimmed
	}
	out := StyleProposalValues{
		AddressForm: valueOrUnknown(prop.AddressForm),
		Register:    valueOrUnknown(prop.Register),
		Length:      valueOrUnknown(prop.Length),
		Emojis:      valueOrUnknown(prop.Emojis),
		Opening:     textOrNil(prop.Opening),
		Closing:     textOrNil(prop.Closing),
		Language:    textOrNil(prop.Language),
		Notes:       textOrNil(prop.Notes),
	}
	if prop.HasExamples && len(prop.Examples) > 0 {
		text := marshalStyleExamples(prop.Examples)
		out.Examples = &text
	}
	out.Trust = StyleTrustLow
	if prop.Trust != nil && *prop.Trust != "" {
		out.Trust = *prop.Trust
	}
	return out
}

// styleTextOfValue reads a stored value the way the comparison does (`_texte`): absent or empty is nil.
func styleTextOfValue(value *string) *string {
	if value == nil || *value == "" {
		return nil
	}
	return value
}

func styleTextsEqual(a, b *string) bool {
	a, b = styleTextOfValue(a), styleTextOfValue(b)
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// SameStyleValues says whether a stored line and comparable values hold the same style
// (`memes_valeurs`): every field compared as text, absent and empty alike.
func SameStyleValues(line StyleLine, values StyleProposalValues) bool {
	if line.AddressForm != values.AddressForm || line.Register != values.Register ||
		line.Length != values.Length || line.Emojis != values.Emojis || line.Trust != values.Trust {
		return false
	}
	if !styleTextsEqual(line.Opening, values.Opening) || !styleTextsEqual(line.Closing, values.Closing) ||
		!styleTextsEqual(line.Language, values.Language) || !styleTextsEqual(line.Notes, values.Notes) {
		return false
	}
	// Examples compare through their parsed lists, the way `_texte` compares the stored JSON text
	// against the normalized one only when both are read back: the caller stores the JSON text, so
	// compare the texts after parsing both sides to the same JSON shape.
	lineExamples := ""
	if len(line.Examples) > 0 {
		lineExamples = marshalStyleExamples(line.Examples)
	}
	return styleTextsEqual(styleStringPtr(lineExamples), values.Examples)
}

// marshalStyleExamples is the JSON text of an examples list, without HTML escaping.
func marshalStyleExamples(examples []string) string {
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(examples); err != nil {
		return ""
	}
	return strings.TrimSuffix(buffer.String(), "\n")
}

func styleStringPtr(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}

// StyleCorrections are the parsed `--correct field=value` items (`parse_corrections`).
type StyleCorrections struct {
	AddressForm *string
	Register    *string
	Length      *string
	Emojis      *string
	Trust       *string
	Opening     *string
	Closing     *string
	Language    *string
	Notes       *string
	Examples    []string
	HasExamples bool
}

// ParseStyleCorrections reads correction items: the examples take JSON when they start with `[`,
// else `|`-separated texts. An unreadable item is refused.
func ParseStyleCorrections(items []string, tr *Translator) (StyleCorrections, error) {
	tr = translatorOrEnglish(tr)
	out := StyleCorrections{}
	correctable := append(append([]string{}, StyleFields...), styleProposalTrustName)
	for _, item := range items {
		field, value, found := strings.Cut(item, "=")
		if !found {
			return StyleCorrections{}, fmt.Errorf("%s", tr.T("msg.services_style.correct_format", StringParam("valeur", item))) //nolint:misspell // message parameter name, shared with Python
		}
		field = strings.TrimSpace(field)
		if !containsString(correctable, field) {
			return StyleCorrections{}, fmt.Errorf("%s", tr.T("msg.services_style.correct_unknown_field",
				StringParam("champ", field), StringParam("attendus", strings.Join(correctable, ", ")))) //nolint:misspell // message parameter names, shared with Python
		}
		switch field {
		case "tutoiement":
			out.AddressForm = &value
		case "registre":
			out.Register = &value
		case "longueur":
			out.Length = &value
		case "emojis":
			out.Emojis = &value
		case styleProposalTrustName:
			out.Trust = &value
		case "ouverture":
			out.Opening = &value
		case "cloture":
			out.Closing = &value
		case "langue":
			out.Language = &value
		case "notes":
			out.Notes = &value
		case "exemples":
			out.HasExamples = true
			if strings.HasPrefix(strings.TrimSpace(value), "[") {
				var decoded []any
				if err := json.Unmarshal([]byte(value), &decoded); err != nil {
					return StyleCorrections{}, fmt.Errorf("%s", tr.T("msg.services_style.correct_bad_json"))
				}
				out.Examples = make([]string, 0, len(decoded))
				for _, entry := range decoded {
					out.Examples = append(out.Examples, pythonStr(entry))
				}
			} else {
				out.Examples = []string{}
				for _, part := range strings.Split(value, "|") {
					if trimmed := strings.TrimSpace(part); trimmed != "" {
						out.Examples = append(out.Examples, trimmed)
					}
				}
			}
		}
	}
	return out, nil
}

var styleYouPattern = regexp.MustCompile(`\btu(toi\w*)?\b`)
var styleFormalPattern = regexp.MustCompile(`\bvou(s|voi\w*)\b`)

// AddressFormFromFact reads the informal or formal address from a profile fact:
// both words mean variable, neither means unknown.
func AddressFormFromFact(value string) string {
	lowered := strings.ToLower(value)
	informal := styleYouPattern.MatchString(lowered)
	formal := styleFormalPattern.MatchString(lowered)
	switch {
	case informal && formal:
		return "variable"
	case informal:
		return "tu"
	case formal:
		return "vous"
	default:
		return StyleUnknown
	}
}

// StyleToValidateLine is one proposed line as the validation text reads it.
type StyleToValidateLine struct {
	ID           int64
	ChannelScope string // the readable channel scope
	AddressForm  string
	Register     string
	Length       string
	Emojis       string
	Opening      *string
	Closing      *string
	Notes        *string
	Examples     []string
	Trust        string
}

// StyleValidationText is the short text put to the owner (`texte_a_valider`): one contact or topic,
// its proposed lines and their examples.
func StyleValidationText(name, topicLabel string, lines []StyleToValidateLine, tr *Translator) string {
	tr = translatorOrEnglish(tr)
	parts := make([]string, 0, len(lines))
	for _, line := range lines {
		champs := []string{}
		if line.AddressForm != StyleUnknown {
			address := strings.ReplaceAll(tr.Value(line.AddressForm), "_", " ")
			champs = append(champs, tr.T("msg.services_style.address", StringParam("valeur", address))) //nolint:misspell // message parameter name, shared with Python
		}
		if line.Register != StyleUnknown {
			champs = append(champs, tr.Value(line.Register))
		}
		if line.Length != StyleUnknown {
			champs = append(champs, tr.T("msg.services_style.replies", StringParam("longueur", tr.Value(line.Length)))) //nolint:misspell // message parameter name, shared with Python
		}
		if line.Emojis != StyleUnknown {
			champs = append(champs, tr.T("msg.services_style.emojis", StringParam("emojis", tr.Value(line.Emojis))))
		}
		if line.Opening != nil && *line.Opening != "" {
			champs = append(champs, tr.T("msg.services_style.opening", StringParam("texte", *line.Opening))) //nolint:misspell // message parameter name, shared with Python
		}
		if line.Closing != nil && *line.Closing != "" {
			champs = append(champs, tr.T("msg.services_style.closing", StringParam("texte", *line.Closing))) //nolint:misspell // message parameter name, shared with Python
		}
		if line.Notes != nil && *line.Notes != "" {
			champs = append(champs, PreviewText(*line.Notes, 120))
		}
		examplesText := ""
		examples := line.Examples
		if len(examples) > 2 {
			examples = examples[:2]
		}
		if len(examples) > 0 {
			quoted := make([]string, 0, len(examples))
			for _, example := range examples {
				quoted = append(quoted, tr.T("msg.services_style.quoted", StringParam("texte", PreviewText(example, 80)))) //nolint:misspell // message parameter name, shared with Python
			}
			examplesText = tr.T("msg.services_style.examples", StringParam("exemples", strings.Join(quoted, " / "))) //nolint:misspell // message parameter names, shared with Python
		}
		fieldsText := strings.Join(champs, ", ")
		if fieldsText == "" {
			fieldsText = tr.T("msg.services_style.nothing_specific")
		}
		parts = append(parts, tr.T("msg.services_style.line",
			IntParam("id", line.ID), StringParam("etiquette", line.ChannelScope), //nolint:misspell // message parameter names, shared with Python
			StringParam("champs", fieldsText), StringParam("exemples", examplesText), //nolint:misspell // message parameter names, shared with Python
			StringParam("confiance", tr.Value(line.Trust)))) //nolint:misspell // message parameter argument, shared with Python
	}
	return tr.T("msg.services_style.question",
		StringParam("nom", name), StringParam("sujet", topicLabel), StringParam("lignes", strings.Join(parts, " | "))) //nolint:misspell // message parameter names, shared with Python
}
