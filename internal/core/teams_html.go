package core

import "strings"

// Limits in bytes (UTF-8) of the whole HTML body: Teams refuses about 28 KB. Nothing is cut.
const (
	TeamsHTMLLimit   = 28000
	TeamsHTMLWarning = 24000
)

const CodeMessageTooLong = "message_too_long"

// An empty mark text is the default mark.
func MessageHTML(text, mark, markedText string) string {
	if mark != MarkMarquee {
		return MarkdownHTML(text)
	}
	if markedText == "" {
		markedText = DefaultMarkText
	}
	rest := strings.TrimLeft(text, "\n")
	if strings.HasPrefix(rest, markedText) {
		rest = strings.TrimLeft(rest[len(markedText):], "\n")
	}
	return "<b>" + escapeHTML(markedText) + "</b><br><br>" + MarkdownHTML(rest)
}

func TeamsSizeRefusals(htmlBody string, tr *Translator) (refusals []Refusal, warning string) {
	size := int64(len(htmlBody))
	switch {
	case size > TeamsHTMLLimit:
		return []Refusal{{Code: CodeMessageTooLong, RuleFirst: true, Rule: tr.T("regle.limite_teams"), Reason: tr.T("msg.services_envoi.message_too_long",
			IntParam("n", size), IntParam("limite", TeamsHTMLLimit))}}, ""
	case size > TeamsHTMLWarning:
		return []Refusal{}, tr.T("msg.services_envoi.message_long_warning", IntParam("n", size))
	default:
		return []Refusal{}, ""
	}
}

// The limit is in characters; no limit, or zero, refuses nothing.
func PlainSizeRefusals(text string, limit int, tr *Translator) []Refusal {
	size := int64(len([]rune(text)))
	if limit <= 0 || size <= int64(limit) {
		return []Refusal{}
	}
	return []Refusal{{Code: CodeMessageTooLong, RuleFirst: true, Rule: tr.T("regle.limite_texte"), Reason: tr.T("msg.services_envoi.text_too_long",
		IntParam("n", size), IntParam("limite", int64(limit)))}}
}
