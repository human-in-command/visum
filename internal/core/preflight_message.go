// Pure: nothing here reads or writes; the caller owns the conversation and the database.
// The stages run in Python's order.

package core

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Refuses a text that starts with the mark the tool adds itself, so the mark cannot be faked.
const codeManualMark = "marque_manuelle" //nolint:misspell // internal code shared with Python

// A block longer than this many characters is too much.
const longSingleBlock = 400

// Unicode word boundaries, not Go's ASCII \b: the Python regex matches accented words.
type disclaimerBranch struct {
	re       *regexp.Regexp
	leading  bool
	trailing bool
}

var disclaimerBranches = []disclaimerBranch{
	{re: regexp.MustCompile(`(?i)en tant qu.{0,3}(?:assistant|intelligence)`), leading: true}, //nolint:misspell // French wording searched in the text
	{re: regexp.MustCompile(`(?i)en tant qu.{0,3}ia`), leading: true, trailing: true},         //nolint:misspell // French wording searched in the text
	{re: regexp.MustCompile(`(?i)je suis une? assistant`), leading: true},                     //nolint:misspell // French wording searched in the text
	{re: regexp.MustCompile(`(?i)je suis une? ia`), leading: true, trailing: true},            //nolint:misspell // French wording searched in the text
	{re: regexp.MustCompile(`(?i)mod[eè]le de langage`), leading: true, trailing: true},       //nolint:misspell // French wording searched in the text
}

func isPythonWordRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsNumber(r) || r == '_'
}

func hasDisclaimer(text string) bool {
	for _, b := range disclaimerBranches {
		for _, span := range b.re.FindAllStringIndex(text, -1) {
			start, end := span[0], span[1]
			if b.leading && start > 0 {
				prev, _ := utf8.DecodeLastRuneInString(text[:start])
				if isPythonWordRune(prev) {
					continue
				}
			}
			if b.trailing && end < len(text) {
				next, _ := utf8.DecodeRuneInString(text[end:])
				if isPythonWordRune(next) {
					continue
				}
			}
			return true
		}
	}
	return false
}

func TextWarnings(text string, tr *Translator) []string {
	warnings := []string{}
	if hasDisclaimer(text) {
		warnings = append(warnings, tr.T("msg.services_envoi.disclaimer_warning"))
	}
	if utf8.RuneCountInString(text) > longSingleBlock && !strings.Contains(pythonStrip(text), "\n") {
		warnings = append(warnings, tr.T("msg.services_envoi.long_single_block"))
	}
	return warnings
}

type MessageText struct {
	Text      string
	Mark      string
	Reference string
}

func CheckMessageText(m MessageText, tr *Translator) (text string, warnings []string, err error) {
	text = SealedText(m.Text)
	if text == "" {
		return "", nil, &AppError{Reason: tr.T("erreur.preflight.texte_vide")}
	}
	warnings = TextWarnings(text, tr)
	if m.Mark != MarkMarquee && strings.HasPrefix(text, DefaultMarkText) {
		return text, warnings, NewRefusals(Refusal{Code: codeManualMark, Rule: tr.T("regle.marque_manuelle"),
			Reason: tr.T("refus.preflight.marque_manuelle", StringParam("marque", DefaultMarkText))})
	}
	return text, warnings, nil
}

func CheckContentOverrides(overrides []string, tr *Translator) ([]string, error) {
	accepted, unknown := ContentOverrides(overrides)
	if len(unknown) > 0 {
		return nil, &AppError{Reason: tr.T("msg.content.unknown_override",
			StringParam("codes", strings.Join(unknown, ", ")),
			StringParam("valid", ContentLiteralEscape+", "+ContentUnfilled))}
	}
	return accepted, nil
}

type ContentOutcome struct {
	Findings Value
	Used     []string
	Warnings []string
}

// An unknown override code is an error before anything is checked.
func CheckMessageContent(text, target, mark string, overrides []string, tr *Translator) (ContentOutcome, error) {
	accepted, err := CheckContentOverrides(overrides, tr)
	if err != nil {
		return ContentOutcome{}, err
	}
	findings := CheckContent(text, target, mark)
	remaining, used := SplitContentBlocks(findings, accepted)
	if len(remaining) > 0 {
		return ContentOutcome{}, NewRefusals(ContentRefusals(remaining, tr)...)
	}
	outcome := ContentOutcome{Findings: ContentFindingsValue(findings), Used: used}
	if len(used) > 0 {
		outcome.Warnings = append(outcome.Warnings, tr.T("msg.content.overridden_warning", StringParam("codes", strings.Join(used, ", "))))
	}
	outcome.Warnings = append(outcome.Warnings, ContentWarnings(findings, false, tr)...)
	return outcome, nil
}

func ContentFindingsValue(findings []ContentFinding) Value {
	items := make([]Value, len(findings))
	for i, f := range findings {
		items[i] = ObjectValue(NewOrderedObject(
			Field{Key: "code", Value: StringValue(f.Code)},
			Field{Key: "excerpt", Value: StringValue(f.Excerpt)},
			Field{Key: "position", Value: IntValue(int64(f.Position))},
			Field{Key: "blocking", Value: BoolValue(f.Blocking)},
		))
	}
	return ListValue(items)
}

// Limit is the plain-text limit of the connector, zero for none.
type MessageDelivery struct {
	Mark       string
	MarkText   string
	Plain      bool
	Limit      int
	BodyImages []BodyImage
}

type MessageRendering struct {
	Fields   []Field
	Refusals []Refusal
	Warning  string
}

func RenderMessage(text string, d MessageDelivery, tr *Translator) MessageRendering {
	if d.Plain {
		marked := ApplyMark(text, d.Mark, &d.MarkText)
		fields := []Field{{Key: "texte_final", Value: StringValue(marked)},
			{Key: "taille_texte", Value: IntValue(int64(utf8.RuneCountInString(marked)))}}
		if d.Limit > 0 {
			fields = append(fields, Field{Key: "limite", Value: IntValue(int64(d.Limit))})
		}
		return MessageRendering{Fields: fields, Refusals: PlainSizeRefusals(marked, d.Limit, tr)}
	}
	body := MessageHTML(text, d.Mark, d.MarkText)
	if len(d.BodyImages) > 0 {
		body = EmbedImages(body, d.BodyImages)
	}
	refusals, warning := TeamsSizeRefusals(body, tr)
	return MessageRendering{Refusals: refusals, Warning: warning, Fields: []Field{
		{Key: "html", Value: StringValue(body)},
		{Key: "html_teams", Value: StringValue(body)}, // the former name, kept for the 1.x line
		{Key: "taille_html_octets", Value: IntValue(int64(len(body)))},
		{Key: "limite_html_octets", Value: IntValue(TeamsHTMLLimit)},
	}}
}
