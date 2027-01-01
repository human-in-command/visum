// Resolves nothing: a person, a channel or a topic is the store layer's work.

package core

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

var StyleProposalFields = []string{
	"personne", "groupe", "canal_type", "canal", "sujet", "confiance", "exemples", //nolint:misspell // stored field names, shared with Python
	"tutoiement", "registre", "longueur", "emojis", "ouverture", "cloture", "langue", "notes", //nolint:misspell // stored field names, shared with Python
}

// Length bound of each free-text field, in runes.
var StyleTextMax = map[string]int{"ouverture": 120, "cloture": 120, "langue": 20, "notes": 600} //nolint:misspell // stored field names, shared with Python

const (
	StyleExamplesMax       = 10
	StyleExampleMaxRunes   = 240
	styleProposalTrustName = "confiance" //nolint:misspell // stored field name, shared with Python
)

var StyleEnumValues = map[string][]string{
	"tutoiement": {"tu", "vous", "variable", "inconnu"},                               //nolint:misspell // stored values, shared with Python
	"registre":   {"familier", "cordial", "neutre", "formel", "technique", "inconnu"}, //nolint:misspell // stored values, shared with Python
	"longueur":   {"courte", "moyenne", "detaillee", "variable", "inconnu"},           //nolint:misspell // stored values, shared with Python
	"emojis":     {"jamais", "rare", "frequent", "inconnu"},                           //nolint:misspell // stored values, shared with Python
	"confiance":  {"faible", "moyenne", "haute"},                                      //nolint:misspell // stored values, shared with Python
}

// ExtraFields names fields the typed shape does not carry; the check refuses them.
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
	// False when the examples are unreadable: the whole item is refused.
	ExamplesValid bool

	ExtraFields []string
}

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
	errorsList = append(errorsList, styleEnumErrors(prop, tr)...)
	errorsList = append(errorsList, styleTextErrors(prop, tr)...)
	errorsList = append(errorsList, styleChannelErrors(prop, tr)...)
	errorsList = append(errorsList, styleExampleErrors(prop, tr)...)
	if len(errorsList) == 0 && !styleProposalHasField(prop) {
		add(tr.T("msg.style.no_field"))
	}
	return len(errorsList) == 0, errorsList
}

func styleEnumErrors(prop StyleProposal, tr *Translator) []string {
	var out []string
	for _, field := range append(append([]string{}, StyleEnumFields...), styleProposalTrustName) {
		if value := styleProposalEnumOf(prop, field); value != nil {
			if !containsString(StyleEnumValues[field], *value) {
				out = append(out, tr.T("msg.style.out_of_range",
					StringParam("champ", FieldWord(field)), StringParam("valeur", *value), //nolint:misspell // message parameter names, shared with Python
					StringParam("attendus", styleWordList(StyleEnumValues[field])))) //nolint:misspell // message parameter names, shared with Python
			}
		}
	}
	return out
}

func styleTextErrors(prop StyleProposal, tr *Translator) []string {
	var out []string
	for _, field := range []string{"canal_type", "canal", "sujet", "ouverture", "cloture", "langue", "notes"} { //nolint:misspell // stored field names, shared with Python
		value := styleProposalTextOf(prop, field)
		if value == nil {
			continue
		}
		if limit, bounded := StyleTextMax[field]; bounded && len([]rune(*value)) > limit {
			out = append(out, tr.T("msg.style.too_long",
				StringParam("champ", FieldWord(field)), IntParam("n", int64(len([]rune(*value)))), //nolint:misspell // message parameter names, shared with Python
				IntParam("max", int64(limit))))
		}
	}
	return out
}

func styleChannelErrors(prop StyleProposal, tr *Translator) []string {
	var out []string
	if prop.ChannelType != nil && !containsString(StyleChannelTypes, *prop.ChannelType) {
		out = append(out, tr.T("msg.style.out_of_range",
			StringParam("champ", FieldWord("canal_type")), StringParam("valeur", *prop.ChannelType), //nolint:misspell // message parameter names, shared with Python
			StringParam("attendus", styleWordList(StyleChannelTypes)))) //nolint:misspell // message parameter names, shared with Python
	}
	if prop.ChannelType != nil && prop.Channel != nil {
		out = append(out, tr.T("msg.style.channel_and_type"))
	}
	return out
}

func styleExampleErrors(prop StyleProposal, tr *Translator) []string {
	if !prop.HasExamples {
		return nil
	}
	if !styleExamplesReadable(prop) {
		return []string{tr.T("msg.style.examples_list")}
	}
	if len(prop.Examples) > StyleExamplesMax || anyExampleTooLong(prop.Examples) {
		return []string{tr.T("msg.style.examples_limits",
			IntParam("max", int64(StyleExamplesMax)), IntParam("longueur", int64(StyleExampleMaxRunes)))} //nolint:misspell // message parameter names, shared with Python
	}
	return nil
}

func styleExamplesReadable(prop StyleProposal) bool {
	if !prop.ExamplesValid {
		return false
	}
	for _, example := range prop.Examples {
		if strings.TrimSpace(example) == "" {
			return false
		}
	}
	return true
}

func styleProposalHasField(prop StyleProposal) bool {
	for _, field := range StyleFields {
		if styleProposalIsInformative(prop, field) {
			return true
		}
	}
	return false
}

func anyExampleTooLong(examples []string) bool {
	for _, example := range examples {
		if len([]rune(example)) > StyleExampleMaxRunes {
			return len([]rune(example)) > StyleExampleMaxRunes
		}
	}
	return false
}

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

// Absent or empty is nil.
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

// Every field is compared as text; absent and empty are alike.
func SameStyleValues(line StyleLine, values StyleProposalValues) bool {
	if line.AddressForm != values.AddressForm || line.Register != values.Register ||
		line.Length != values.Length || line.Emojis != values.Emojis || line.Trust != values.Trust {
		return false
	}
	if !styleTextsEqual(line.Opening, values.Opening) || !styleTextsEqual(line.Closing, values.Closing) ||
		!styleTextsEqual(line.Language, values.Language) || !styleTextsEqual(line.Notes, values.Notes) {
		return false
	}
	// The stored examples are JSON text: both sides are parsed to the same JSON shape before the comparison.
	lineExamples := ""
	if len(line.Examples) > 0 {
		lineExamples = marshalStyleExamples(line.Examples)
	}
	return styleTextsEqual(styleStringPtr(lineExamples), values.Examples)
}

// JSON text without HTML escaping, as the stored text was written.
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

var StyleCorrectableFields = append(append([]string{}, StyleFields...), styleProposalTrustName)

func ParseStyleCorrections(items []string, tr *Translator) (StyleCorrections, error) {
	tr = translatorOrEnglish(tr)
	out := StyleCorrections{}
	for _, item := range items {
		field, value, found := strings.Cut(item, "=")
		if !found {
			return StyleCorrections{}, fmt.Errorf("%s", tr.T("msg.services_style.correct_format", StringParam("valeur", item))) //nolint:misspell // message parameter name, shared with Python
		}
		field = strings.TrimSpace(field)
		if !containsString(StyleCorrectableFields, field) {
			return StyleCorrections{}, fmt.Errorf("%s", tr.T("msg.services_style.correct_unknown_field",
				StringParam("champ", field), StringParam("attendus", styleFieldWords(StyleCorrectableFields)))) //nolint:misspell // message parameter names, shared with Python
		}
		if err := setStyleCorrection(&out, field, value, tr); err != nil {
			return StyleCorrections{}, err
		}
	}
	return out, nil
}

func styleFieldWords(stored []string) string {
	words := make([]string, len(stored))
	for i, field := range stored {
		words[i] = FieldWord(field)
	}
	return strings.Join(words, ", ")
}

func setStyleCorrection(out *StyleCorrections, field, value string, tr *Translator) error {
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
		examples, err := parseStyleExamples(value, tr)
		if err != nil {
			return err
		}
		out.HasExamples, out.Examples = true, examples
	}
	return nil
}

func parseStyleExamples(value string, tr *Translator) ([]string, error) {
	if strings.HasPrefix(strings.TrimSpace(value), "[") {
		var decoded []any
		if err := json.Unmarshal([]byte(value), &decoded); err != nil {
			return nil, fmt.Errorf("%s", tr.T("msg.services_style.correct_bad_json"))
		}
		examples := make([]string, 0, len(decoded))
		for _, entry := range decoded {
			examples = append(examples, pythonStr(entry))
		}
		return examples, nil
	}
	examples := []string{}
	for _, part := range strings.Split(value, "|") {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			examples = append(examples, trimmed)
		}
	}
	return examples, nil
}

var styleYouPattern = regexp.MustCompile(`\btu(toi\w*)?\b`)
var styleFormalPattern = regexp.MustCompile(`\bvou(s|voi\w*)\b`)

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

type StyleToValidateLine struct {
	ID           int64
	ChannelScope string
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

func StyleValidationText(name, topicLabel string, lines []StyleToValidateLine, tr *Translator) string {
	tr = translatorOrEnglish(tr)
	parts := make([]string, 0, len(lines))
	for _, line := range lines {
		champs := styleValidationFields(line, tr)
		examplesText := styleValidationExamples(line.Examples, tr)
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

func styleValidationFields(line StyleToValidateLine, tr *Translator) []string {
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
	return champs
}

func styleValidationExamples(examples []string, tr *Translator) string {
	if len(examples) > 2 {
		examples = examples[:2]
	}
	if len(examples) == 0 {
		return ""
	}
	quoted := make([]string, 0, len(examples))
	for _, example := range examples {
		quoted = append(quoted, tr.T("msg.services_style.quoted", StringParam("texte", PreviewText(example, 80)))) //nolint:misspell // message parameter name, shared with Python
	}
	return tr.T("msg.services_style.examples", StringParam("exemples", strings.Join(quoted, " / "))) //nolint:misspell // message parameter names, shared with Python
}

func styleWordList(stored []string) string {
	words := make([]string, len(stored))
	for i, word := range stored {
		words[i] = StateWord(word)
	}
	return strings.Join(words, "|")
}
