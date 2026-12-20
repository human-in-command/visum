// The owner's writing style: resolution (ported from `assistant/noyau/style.py`). A style line says how
// the owner writes for a scope (a person or a group, a channel or a channel type, a topic; empty is
// everyone/everything). Resolution picks the lines that apply to a context, merges them field by field
// from the most specific to the least, and says whether the result is validated by the owner. A style
// that is not validated is never presented as validated. Pure: lines and context are values, the
// wording comes from the translator handed in.

package core

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// StyleChannelTypes are the channel types a style line can scope to (`CANAL_TYPES`).
var StyleChannelTypes = []string{"conversation_mail", "chat_1a1", "chat_groupe", "canal_equipe", "notes", "agenda"}

// StyleEnumFields are the enumerated style fields (`CHAMPS_ENUM`); an empty style holds "inconnu" there.
var StyleEnumFields = []string{"tutoiement", "registre", "longueur", "emojis"} //nolint:misspell // stored field names, shared with Python

// StyleTextFields are the free-text style fields (`CHAMPS_TEXTE`).
var StyleTextFields = []string{"ouverture", "cloture", "langue", "notes"} //nolint:misspell // stored field names, shared with Python

// StyleFields are every field a resolution merges, in merge order (`CHAMPS_STYLE`).
var StyleFields = []string{
	"tutoiement", "registre", "longueur", "emojis", //nolint:misspell // stored field names, shared with Python
	"ouverture", "cloture", "langue", "notes", "exemples", //nolint:misspell // stored field names, shared with Python
}

// StyleTrustRank is the rank of a trust level (`RANG_CONFIANCE`); an unknown level ranks lowest.
var StyleTrustRank = map[string]int{"faible": 0, "moyenne": 1, "haute": 2} //nolint:misspell // stored trust values, shared with Python

// The statuses of a style line (`statut`): proposed, validated, refused.
const (
	StyleStatusProposed  = "propose" //nolint:misspell // stored status value, shared with Python
	StyleStatusValidated = "valide"  //nolint:misspell // stored status value, shared with Python
	StyleStatusRefused   = "refuse"  //nolint:misspell // stored status value, shared with Python
)

// The valid other values, internal names first in the comments: "valide", "non_validee", "aucun".
const (
	StyleValidationValidated   = "valide"      //nolint:misspell // stored validation value, shared with Python
	StyleValidationProposed    = "non_validee" //nolint:misspell // stored validation value, shared with Python
	StyleValidationNone        = "aucun"       //nolint:misspell // stored validation value, shared with Python
	StyleReachOwn              = "propre"      //nolint:misspell // stored reach value, shared with Python
	StyleReachGroup            = "groupe"      //nolint:misspell // stored reach value, shared with Python
	StyleReachDefault          = "defaut"      //nolint:misspell // stored reach value, shared with Python
	StyleReachNone             = "aucune"      //nolint:misspell // stored reach value, shared with Python
	StyleUnknown               = "inconnu"     //nolint:misspell // stored unknown marker, shared with Python
	StyleTrustLow              = "faible"      //nolint:misspell // stored trust value, shared with Python
	StyleScopeEveryoneTopicAll = "all"
)

// StyleLine is one row of the owner's style table as the resolution reads it.
type StyleLine struct {
	ID          int64
	PersonID    *int64
	GroupID     *int64
	ChannelType string
	ChannelID   *int64
	TopicID     *int64
	// The enumerated fields, stored spelled; "" reads as the stored empty value.
	AddressForm string
	Register    string
	Length      string
	Emojis      string
	Opening     *string
	Closing     *string
	Language    *string
	Notes       *string
	Examples    []string
	Trust       string
	Status      string
	ValidTo     string // valide_au; "" while the line stands
}

// StyleContext is what a style applies to (`resoudre_style` reads the same fields).
type StyleContext struct {
	PersonID    *int64
	Groups      []int64
	ChannelID   *int64
	ChannelType string
	TopicID     *int64
}

// StyleValues is a resolved style: the enumerated fields hold "inconnu" when nothing known stands,
// the text fields hold nil, and the trust is the weakest of the contributing lines.
type StyleValues struct {
	AddressForm string   `json:"address_form"`
	Register    string   `json:"register"`
	Length      string   `json:"length"`
	Emojis      string   `json:"emojis"`
	Opening     *string  `json:"opening"`
	Closing     *string  `json:"closing"`
	Language    *string  `json:"language"`
	Notes       *string  `json:"notes"`
	Examples    []string `json:"examples"`
	Trust       string   `json:"trust"`
}

// EmptyStyle is the style of no line at all (`style_vide`).
func EmptyStyle() StyleValues {
	return StyleValues{
		AddressForm: StyleUnknown, Register: StyleUnknown, Length: StyleUnknown, Emojis: StyleUnknown,
		Examples: []string{}, Trust: StyleTrustLow,
	}
}

// StyleFieldSources says which line each taken field came from (`champs_source`): a field left out
// was taken from no line.
type StyleFieldSources struct {
	AddressForm *int64 `json:"address_form,omitempty"`
	Register    *int64 `json:"register,omitempty"`
	Length      *int64 `json:"length,omitempty"`
	Emojis      *int64 `json:"emojis,omitempty"`
	Opening     *int64 `json:"opening,omitempty"`
	Closing     *int64 `json:"closing,omitempty"`
	Language    *int64 `json:"language,omitempty"`
	Notes       *int64 `json:"notes,omitempty"`
	Examples    *int64 `json:"examples,omitempty"`
}

// StyleResolution is the answer of a resolution: the merged style, the contributing lines, the
// explanation, and whether the owner validated it.
type StyleResolution struct {
	Style            StyleValues       `json:"style"`
	UsedLines        []int64           `json:"used_lines"`
	Explanation      []string          `json:"explanation"`
	Validation       string            `json:"validation"`
	SourceFields     StyleFieldSources `json:"source_fields"`
	SourceFieldOrder []string          `json:"-"`
	Reach            string            `json:"reach"`
}

// ParseStyleExamples reads the examples of a line (`lire_exemples`): a list as-is, a JSON text parsed
// (a non-list JSON holds nothing), any other text as one example, and nothing for an absent value.
func ParseStyleExamples(value string) []string {
	if value == "" {
		return []string{}
	}
	var decoded any
	if err := json.Unmarshal([]byte(value), &decoded); err != nil {
		return []string{value}
	}
	list, ok := decoded.([]any)
	if !ok {
		return []string{}
	}
	out := make([]string, 0, len(list))
	for _, item := range list {
		out = append(out, pythonStr(item))
	}
	return out
}

// styleLineFieldInformative says whether a field of a line carries anything worth taking
// (`_informatif`): an enumeration past the unknown marker, a non-blank text, or examples.
func styleLineFieldInformative(line StyleLine, field string) bool {
	switch field {
	case "exemples":
		return len(line.Examples) > 0
	case "tutoiement":
		return line.AddressForm != "" && line.AddressForm != StyleUnknown
	case "registre":
		return line.Register != "" && line.Register != StyleUnknown
	case "longueur":
		return line.Length != "" && line.Length != StyleUnknown
	case "emojis":
		return line.Emojis != "" && line.Emojis != StyleUnknown
	case "ouverture":
		return line.Opening != nil && strings.TrimSpace(*line.Opening) != ""
	case "cloture":
		return line.Closing != nil && strings.TrimSpace(*line.Closing) != ""
	case "langue":
		return line.Language != nil && strings.TrimSpace(*line.Language) != ""
	case "notes":
		return line.Notes != nil && strings.TrimSpace(*line.Notes) != ""
	default:
		return false
	}
}

// StyleSpecificity ranks a line's scope (`specificite`): person over group over none, a precise topic,
// then a precise channel over a channel type over all.
func StyleSpecificity(line StyleLine) [3]int {
	person := 0
	if line.PersonID != nil {
		person = 2
	} else if line.GroupID != nil {
		person = 1
	}
	topic := 0
	if line.TopicID != nil {
		topic = 1
	}
	channel := 0
	if line.ChannelID != nil {
		channel = 2
	} else if line.ChannelType != "" {
		channel = 1
	}
	return [3]int{person, topic, channel}
}

// StyleLineMatches says whether every stated constraint of a line is met by the context (`correspond`).
func StyleLineMatches(line StyleLine, context StyleContext) bool {
	if line.PersonID != nil && (context.PersonID == nil || *line.PersonID != *context.PersonID) {
		return false
	}
	if line.GroupID != nil && !containsInt64(context.Groups, *line.GroupID) {
		return false
	}
	if line.ChannelID != nil && (context.ChannelID == nil || *line.ChannelID != *context.ChannelID) {
		return false
	}
	if line.ChannelType != "" && line.ChannelType != context.ChannelType {
		return false
	}
	if line.TopicID != nil && (context.TopicID == nil || *line.TopicID != *context.TopicID) {
		return false
	}
	return true
}

// DescribeStyleScope is a line's scope in words: who, which topic, which channel.
func DescribeStyleScope(line StyleLine, tr *Translator) string {
	tr = translatorOrEnglish(tr)
	parts := []string{}
	if line.PersonID != nil {
		parts = append(parts, tr.T("msg.style.scope_person", IntParam("id", *line.PersonID)))
	} else if line.GroupID != nil {
		parts = append(parts, tr.T("msg.style.scope_group", IntParam("id", *line.GroupID)))
	} else {
		parts = append(parts, tr.T("msg.style.scope_anyone"))
	}
	if line.TopicID != nil {
		parts = append(parts, tr.T("msg.style.scope_topic", IntParam("id", *line.TopicID)))
	} else {
		parts = append(parts, tr.T("msg.style.scope_all_topics"))
	}
	if line.ChannelID != nil {
		parts = append(parts, tr.T("msg.style.scope_channel", IntParam("id", *line.ChannelID)))
	} else if line.ChannelType != "" {
		parts = append(parts, tr.T("msg.style.scope_channel_type", StringParam("type", line.ChannelType)))
	} else {
		parts = append(parts, tr.T("msg.style.scope_all_channels"))
	}
	return strings.Join(parts, ", ")
}

// styleFieldSourceOf reads the source slot of a field.
func styleFieldSourceOf(sources *StyleFieldSources, field string) **int64 {
	switch field {
	case "tutoiement":
		return &sources.AddressForm
	case "registre":
		return &sources.Register
	case "longueur":
		return &sources.Length
	case "emojis":
		return &sources.Emojis
	case "ouverture":
		return &sources.Opening
	case "cloture":
		return &sources.Closing
	case "langue":
		return &sources.Language
	case "notes":
		return &sources.Notes
	case "exemples":
		return &sources.Examples
	default:
		return nil
	}
}

// styleSetField writes a taken field of a line into the merged style.
func styleSetField(style *StyleValues, line StyleLine, field string) {
	switch field {
	case "tutoiement":
		style.AddressForm = line.AddressForm
	case "registre":
		style.Register = line.Register
	case "longueur":
		style.Length = line.Length
	case "emojis":
		style.Emojis = line.Emojis
	case "ouverture":
		style.Opening = line.Opening
	case "cloture":
		style.Closing = line.Closing
	case "langue":
		style.Language = line.Language
	case "notes":
		style.Notes = line.Notes
	case "exemples":
		style.Examples = append([]string{}, line.Examples...)
	}
}

// styleFieldValue renders a taken field for the explanation (`%s=%s`, examples as a count).
func styleFieldValue(style StyleValues, field string, tr *Translator) string {
	switch field {
	case "tutoiement":
		return style.AddressForm
	case "registre":
		return style.Register
	case "longueur":
		return style.Length
	case "emojis":
		return style.Emojis
	case "ouverture":
		return styleTextOrEmpty(style.Opening)
	case "cloture":
		return styleTextOrEmpty(style.Closing)
	case "langue":
		return styleTextOrEmpty(style.Language)
	case "notes":
		return styleTextOrEmpty(style.Notes)
	case "exemples":
		return tr.T("msg.style.examples_count", IntParam("n", int64(len(style.Examples))))
	default:
		return ""
	}
}

func styleTextOrEmpty(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

// ResolveStyle is the style applicable to a context (`resoudre_style`): only current lines count, a
// refused line is ignored, and a proposed line is used only when no validated line matches — the two
// are never mixed.
func ResolveStyle(lines []StyleLine, context StyleContext, tr *Translator) StyleResolution {
	tr = translatorOrEnglish(tr)
	explanation := []string{}
	candidates := []StyleLine{}
	for _, line := range lines {
		if line.ValidTo == "" && line.Status != StyleStatusRefused && StyleLineMatches(line, context) {
			candidates = append(candidates, line)
		}
	}
	validated := []StyleLine{}
	proposed := []StyleLine{}
	for _, line := range candidates {
		switch line.Status {
		case StyleStatusValidated:
			validated = append(validated, line)
		case StyleStatusProposed:
			proposed = append(proposed, line)
		default:
			// A status outside the closed list matches nothing the resolution can use.
		}
	}
	var retained []StyleLine
	validation := ""
	if len(validated) > 0 {
		retained, validation = validated, StyleValidationValidated
		for _, line := range proposed {
			explanation = append(explanation, tr.T("msg.style.proposed_ignored", IntParam("id", line.ID)))
		}
	} else if len(proposed) > 0 {
		retained, validation = proposed, StyleValidationProposed
		explanation = append(explanation, tr.T("msg.style.only_proposed"))
	} else {
		explanation = append(explanation, tr.T("msg.style.no_match"))
		return StyleResolution{
			Style: EmptyStyle(), UsedLines: []int64{}, Explanation: explanation,
			Validation: StyleValidationNone, SourceFields: StyleFieldSources{}, Reach: StyleReachNone,
		}
	}
	// Most specific first; at equal specificity, the newest (the greatest id).
	sort.SliceStable(retained, func(i, j int) bool {
		a, b := StyleSpecificity(retained[i]), StyleSpecificity(retained[j])
		if a != b {
			return a[0] > b[0] || (a[0] == b[0] && (a[1] > b[1] || (a[1] == b[1] && a[2] > b[2])))
		}
		return retained[i].ID > retained[j].ID
	})
	style := EmptyStyle()
	sources := StyleFieldSources{}
	sourceOrder := []string{}
	contributing := map[int64]StyleLine{}
	for _, line := range retained {
		taken := []string{}
		for _, field := range StyleFields {
			slot := styleFieldSourceOf(&sources, field)
			if slot == nil || *slot != nil || !styleLineFieldInformative(line, field) {
				continue
			}
			styleSetField(&style, line, field)
			id := line.ID
			*slot = &id
			sourceOrder = append(sourceOrder, field)
			taken = append(taken, field)
		}
		if len(taken) > 0 {
			contributing[line.ID] = line
		}
		fieldsText := ""
		if len(taken) > 0 {
			rendered := make([]string, 0, len(taken))
			for _, field := range taken {
				rendered = append(rendered, fmt.Sprintf("%s=%s", field, styleFieldValue(style, field, tr)))
			}
			fieldsText = strings.Join(rendered, ", ")
		} else {
			fieldsText = tr.T("msg.style.nothing_more")
		}
		explanation = append(explanation, tr.T("msg.style.line_fields",
			IntParam("id", line.ID),
			StringParam("perimetre", DescribeStyleScope(line, tr)), //nolint:misspell // message parameter name, shared with Python
			StringParam("statut", line.Status),                     //nolint:misspell // message parameter name, shared with Python
			StringParam("champs", fieldsText)))                     //nolint:misspell // message parameter name, shared with Python
	}
	for _, field := range StyleFields {
		if slot := styleFieldSourceOf(&sources, field); slot == nil || *slot == nil {
			explanation = append(explanation, tr.T("msg.style.field_missing", StringParam("champ", field))) //nolint:misspell // message parameter name, shared with Python
		}
	}
	if len(contributing) > 0 {
		trust := ""
		trustRank := 0
		first := true
		for _, line := range retained {
			if _, ok := contributing[line.ID]; !ok {
				continue
			}
			candidate := line.Trust
			if candidate == "" {
				candidate = StyleTrustLow
			}
			rank := StyleTrustRank[candidate]
			if first || rank < trustRank {
				trust, trustRank, first = candidate, rank, false
			}
		}
		style.Trust = trust
	}
	reach := StyleReachDefault
	hasGroup := false
	for _, line := range retained {
		if _, ok := contributing[line.ID]; !ok {
			continue
		}
		if line.PersonID != nil {
			reach = StyleReachOwn
			break
		}
		if line.GroupID != nil {
			hasGroup = true
		}
	}
	if reach != StyleReachOwn && hasGroup {
		reach = StyleReachGroup
	}
	used := []int64{}
	for _, line := range retained {
		if _, ok := contributing[line.ID]; ok {
			used = append(used, line.ID)
		}
	}
	return StyleResolution{
		Style: style, UsedLines: used, Explanation: explanation,
		Validation: validation, SourceFields: sources, SourceFieldOrder: sourceOrder, Reach: reach,
	}
}
