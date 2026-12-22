// The checks a chat message goes through when its pre-flight is confirmed (ported from `cmd_confirmer` of
// `assistant/services_preflight.py`, the `message` action): the text, the content, the size of what leaves. Each stage
// answers the refusal or the error in Python's order, and nothing here reads or writes: the conversation read again,
// the tone and the database belong to the caller.

package core

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// codeManualMark refuses a text that starts with the mark the tool adds itself.
const codeManualMark = "marque_manuelle" //nolint:misspell // internal code shared with Python

// longSingleBlock is how long a text is before one block of it is too much (`avertissements_texte`).
const longSingleBlock = 400

// disclaimerBranch is one branch of Python's `_DISCLAIMER` regex (`services_envoi.py`), matched with Unicode word
// boundaries (`\w` = Unicode letter, Unicode number, or `_`) rather than Go's ASCII `\b`.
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

// TextWarnings are the reminders of the guide on a text written in the owner's name (`avertissements_texte`).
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

// MessageText is the text of a message pre-flight as the call gives it, with the mark of its mode.
type MessageText struct {
	Text      string
	Mark      string // the mark of the mode: "marquee" or "ninja"
	Reference string
}

// CheckMessageText normalizes the text and refuses what cannot be a message (`cmd_confirmer`): an empty text, a text that
// starts with the mark the tool adds itself. The warnings of the guide come with the text, or with the refusal.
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

// CheckContentOverrides validates `--despite-content` override codes, returning an error on the first unknown code.
func CheckContentOverrides(overrides []string, tr *Translator) ([]string, error) {
	accepted, unknown := ContentOverrides(overrides)
	if len(unknown) > 0 {
		return nil, &AppError{Reason: tr.T("msg.content.unknown_override",
			StringParam("codes", strings.Join(unknown, ", ")),
			StringParam("valid", ContentLiteralEscape+", "+ContentUnfilled))}
	}
	return accepted, nil
}

// ContentOutcome is what the content check leaves to the context of the pre-flight: the findings, the blocking codes the
// call overrode, and the warnings the findings that do not block give.
type ContentOutcome struct {
	Findings Value
	Used     []string
	Warnings []string
}

// CheckMessageContent checks the content of a text for its target, in the owner's mark (`cmd_confirmer`). The overrides
// name the blocking codes the call accepts: an unknown one is an error before anything is checked, a finding that still
// blocks is a refusal each.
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

// ContentFindingsValue is the findings as the context keeps them (`controler_contenu`).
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

// MessageDelivery is how a message leaves: the mark of its mode, the hosted body images when any, and the plain text
// limit of its connector when it sends plain text only (zero: none).
type MessageDelivery struct {
	Mark       string
	MarkText   string
	Plain      bool
	Limit      int
	BodyImages []BodyImage
}

// MessageRendering is what leaves, to be read again, and the refusals of a size the chat would refuse.
type MessageRendering struct {
	Fields   []Field // the keys the confirmation shows
	Refusals []Refusal
	Warning  string // the HTML comes close to the limit; shown once the text is bound
}

// RenderMessage renders the message that would leave (`cmd_confirmer`): the plain text with its mark, or the HTML of the
// chat (with inline images embedded when present), and the refusals of the size.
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
