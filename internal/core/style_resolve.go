// A style that is not validated is never presented as validated.

package core

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

var StyleChannelTypes = []string{"conversation_mail", "chat_1a1", "chat_groupe", "canal_equipe", "notes", "agenda"}

// An empty style holds "inconnu" in these fields.
var StyleEnumFields = []string{"tutoiement", "registre", "longueur", "emojis"} //nolint:misspell // stored field names, shared with Python

var StyleTextFields = []string{"ouverture", "cloture", "langue", "notes"} //nolint:misspell // stored field names, shared with Python

var StyleFields = []string{
	"tutoiement", "registre", "longueur", "emojis", //nolint:misspell // stored field names, shared with Python
	"ouverture", "cloture", "langue", "notes", "exemples", //nolint:misspell // stored field names, shared with Python
}

// An unknown level ranks lowest.
var StyleTrustRank = map[string]int{"faible": 0, "moyenne": 1, "haute": 2} //nolint:misspell // stored trust values, shared with Python

const (
	StyleStatusProposed  = "propose" //nolint:misspell // stored status value, shared with Python
	StyleStatusValidated = "valide"  //nolint:misspell // stored status value, shared with Python
	StyleStatusRefused   = "refuse"  //nolint:misspell // stored status value, shared with Python
)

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

type StyleLine struct {
	ID          int64
	PersonID    *int64
	GroupID     *int64
	ChannelType string
	ChannelID   *int64
	TopicID     *int64
	// "" reads as the stored empty value.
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

type StyleContext struct {
	PersonID    *int64
	Groups      []int64
	ChannelID   *int64
	ChannelType string
	TopicID     *int64
}

// Enumerated fields hold "inconnu" and text fields nil when nothing known stands.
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

func EmptyStyle() StyleValues {
	return StyleValues{
		AddressForm: StyleUnknown, Register: StyleUnknown, Length: StyleUnknown, Emojis: StyleUnknown,
		Examples: []string{}, Trust: StyleTrustLow,
	}
}

// A field left out was taken from no line.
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

type StyleResolution struct {
	Style            StyleValues       `json:"style"`
	UsedLines        []int64           `json:"used_lines"`
	Explanation      []string          `json:"explanation"`
	Validation       string            `json:"validation"`
	SourceFields     StyleFieldSources `json:"source_fields"`
	SourceFieldOrder []string          `json:"-"`
	Reach            string            `json:"reach"`
}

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
		parts = append(parts, tr.T("msg.style.scope_channel_type", StringParam("type", StateWord(line.ChannelType))))
	} else {
		parts = append(parts, tr.T("msg.style.scope_all_channels"))
	}
	return strings.Join(parts, ", ")
}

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

// A refused line is ignored; a proposed line is used only when no validated line matches, never mixed with one.
func ResolveStyle(lines []StyleLine, context StyleContext, tr *Translator) StyleResolution {
	tr = translatorOrEnglish(tr)
	retained, validation, explanation := partitionStyleLines(lines, context, tr)
	if validation == StyleValidationNone {
		return StyleResolution{
			Style: EmptyStyle(), UsedLines: []int64{}, Explanation: explanation,
			Validation: StyleValidationNone, SourceFields: StyleFieldSources{}, Reach: StyleReachNone,
		}
	}
	sortStyleLines(retained)
	style, sources, sourceOrder, contributing, mergeExplanation := mergeStyleLines(retained, tr)
	explanation = append(explanation, mergeExplanation...)
	explanation = appendMissingStyleFields(explanation, &sources, tr)
	if len(contributing) > 0 {
		style.Trust = lowestStyleTrust(retained, contributing)
	}
	return StyleResolution{
		Style:            style,
		UsedLines:        usedStyleLineIDs(retained, contributing),
		Explanation:      explanation,
		Validation:       validation,
		SourceFields:     sources,
		SourceFieldOrder: sourceOrder,
		Reach:            styleReachOf(retained, contributing),
	}
}

func partitionStyleLines(lines []StyleLine, context StyleContext, tr *Translator) ([]StyleLine, string, []string) {
	validated := []StyleLine{}
	proposed := []StyleLine{}
	for _, line := range lines {
		if line.ValidTo != "" || line.Status == StyleStatusRefused || !StyleLineMatches(line, context) {
			continue
		}
		switch line.Status {
		case StyleStatusValidated:
			validated = append(validated, line)
		case StyleStatusProposed:
			proposed = append(proposed, line)
		default:
		}
	}
	explanation := []string{}
	if len(validated) > 0 {
		for _, line := range proposed {
			explanation = append(explanation, tr.T("msg.style.proposed_ignored", IntParam("id", line.ID)))
		}
		return validated, StyleValidationValidated, explanation
	}
	if len(proposed) > 0 {
		return proposed, StyleValidationProposed, append(explanation, tr.T("msg.style.only_proposed"))
	}
	return nil, StyleValidationNone, append(explanation, tr.T("msg.style.no_match"))
}

func sortStyleLines(retained []StyleLine) {
	sort.SliceStable(retained, func(i, j int) bool {
		a, b := StyleSpecificity(retained[i]), StyleSpecificity(retained[j])
		if a != b {
			return a[0] > b[0] || (a[0] == b[0] && (a[1] > b[1] || (a[1] == b[1] && a[2] > b[2])))
		}
		return retained[i].ID > retained[j].ID
	})
}

func mergeStyleLines(retained []StyleLine, tr *Translator) (StyleValues, StyleFieldSources, []string, map[int64]StyleLine, []string) {
	style := EmptyStyle()
	sources := StyleFieldSources{}
	sourceOrder := []string{}
	contributing := map[int64]StyleLine{}
	explanation := []string{}
	for _, line := range retained {
		taken := takeStyleLineFields(&style, &sources, &sourceOrder, line)
		if len(taken) > 0 {
			contributing[line.ID] = line
		}
		explanation = append(explanation, tr.T("msg.style.line_fields",
			IntParam("id", line.ID),
			StringParam("perimetre", DescribeStyleScope(line, tr)),           //nolint:misspell // message parameter name, shared with Python
			StringParam("statut", StateWord(line.Status)),                    //nolint:misspell // message parameter name, shared with Python
			StringParam("champs", formatTakenStyleFields(taken, style, tr)))) //nolint:misspell // message parameter name, shared with Python
	}
	return style, sources, sourceOrder, contributing, explanation
}

func takeStyleLineFields(style *StyleValues, sources *StyleFieldSources, sourceOrder *[]string, line StyleLine) []string {
	taken := []string{}
	for _, field := range StyleFields {
		slot := styleFieldSourceOf(sources, field)
		if slot == nil || *slot != nil || !styleLineFieldInformative(line, field) {
			continue
		}
		styleSetField(style, line, field)
		id := line.ID
		*slot = &id
		*sourceOrder = append(*sourceOrder, field)
		taken = append(taken, field)
	}
	return taken
}

func formatTakenStyleFields(taken []string, style StyleValues, tr *Translator) string {
	if len(taken) == 0 {
		return tr.T("msg.style.nothing_more")
	}
	rendered := make([]string, 0, len(taken))
	for _, field := range taken {
		value := styleFieldValue(style, field, tr)
		rendered = append(rendered, fmt.Sprintf("%s=%s", FieldWord(field), *StyleHistoryWord(field, &value)))
	}
	return strings.Join(rendered, ", ")
}

func appendMissingStyleFields(explanation []string, sources *StyleFieldSources, tr *Translator) []string {
	for _, field := range StyleFields {
		if slot := styleFieldSourceOf(sources, field); slot == nil || *slot == nil {
			explanation = append(explanation, tr.T("msg.style.field_missing", StringParam("champ", FieldWord(field)))) //nolint:misspell // message parameter name, shared with Python
		}
	}
	return explanation
}

func lowestStyleTrust(retained []StyleLine, contributing map[int64]StyleLine) string {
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
	return trust
}

func styleReachOf(retained []StyleLine, contributing map[int64]StyleLine) string {
	hasGroup := false
	for _, line := range retained {
		if _, ok := contributing[line.ID]; !ok {
			continue
		}
		if line.PersonID != nil {
			return StyleReachOwn
		}
		if line.GroupID != nil {
			hasGroup = true
		}
	}
	if hasGroup {
		return StyleReachGroup
	}
	return StyleReachDefault
}

func usedStyleLineIDs(retained []StyleLine, contributing map[int64]StyleLine) []int64 {
	used := []int64{}
	for _, line := range retained {
		if _, ok := contributing[line.ID]; ok {
			used = append(used, line.ID)
		}
	}
	return used
}
