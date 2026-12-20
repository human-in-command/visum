// The HTML of a chat message and its size (ported from `html_message`, `controle_taille_teams` and
// `controle_taille_texte` of `assistant/services_envoi.py`). Pure: the text and the mark in, the HTML or the refusal out.
// Nothing here belongs to the pre-flight: whoever writes a message to a chat reads it the same way.

package core

import "strings"

// Teams refuses a message beyond about 28 KB (`Request Entity Too Large`), the whole HTML body counted. A message is
// refused before any call beyond TeamsHTMLLimit bytes (UTF-8) and told about beyond TeamsHTMLWarning. Nothing is cut.
const (
	TeamsHTMLLimit   = 28000
	TeamsHTMLWarning = 24000
)

// CodeMessageTooLong refuses a message that its chat would refuse (exit 3).
const CodeMessageTooLong = "message_too_long"

// MessageHTML is the HTML of a message of a chat (`html_message`). Marked: the mark in bold at the head, an empty line,
// then the escaped text, the mark never written twice. Otherwise the escaped text alone. An empty mark text is the
// default mark.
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

// MessageText is the text of a message as a connector that sends plain text puts it: the mark at its head, once
// (`marquer_texte`).
func MessageText(text, mark, markedText string) string {
	if mark != MarkMarquee {
		return text
	}
	if markedText == "" {
		markedText = DefaultMarkText
	}
	if strings.HasPrefix(strings.TrimLeftFunc(text, searchSpace), markedText) {
		return text
	}
	return markedText + "\n" + text
}

// TeamsSizeRefusals are the refusals of the HTML of a message that Teams would refuse, and the warning of one that comes
// close (`controle_taille_teams`).
func TeamsSizeRefusals(htmlBody string, tr *Translator) (refusals []Refusal, warning string) {
	size := int64(len(htmlBody))
	switch {
	case size > TeamsHTMLLimit:
		return []Refusal{{Code: CodeMessageTooLong, Rule: tr.T("regle.limite_teams"), Reason: tr.T("msg.services_envoi.message_too_long",
			IntParam("n", size), IntParam("limite", TeamsHTMLLimit))}}, ""
	case size > TeamsHTMLWarning:
		return []Refusal{}, tr.T("msg.services_envoi.message_long_warning", IntParam("n", size))
	default:
		return []Refusal{}, ""
	}
}

// PlainSizeRefusals are the refusals of a plain text that its connector would refuse, counted in characters
// (`controle_taille_texte`). No limit, or a limit of zero, refuses nothing.
func PlainSizeRefusals(text string, limit int, tr *Translator) []Refusal {
	size := int64(len([]rune(text)))
	if limit <= 0 || size <= int64(limit) {
		return []Refusal{}
	}
	return []Refusal{{Code: CodeMessageTooLong, Rule: tr.T("regle.limite_texte"), Reason: tr.T("msg.services_envoi.text_too_long",
		IntParam("n", size), IntParam("limite", int64(limit)))}}
}
