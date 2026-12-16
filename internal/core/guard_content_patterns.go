// The patterns of the content check (ported from the first half of `assistant/noyau/contenu.py`): what a text left
// unfilled, escaped or unrendered looks like, and what is never read as a defect (code, addresses, the marks Visum
// puts itself). Go patterns have no look-around and know words in ASCII only, so a pattern whose match depends on its
// neighbours carries an accept function, and every class is spelled for Unicode.

package core

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// contentPattern is a pattern and, when its neighbours matter, what they must be.
type contentPattern struct {
	expr   *regexp.Regexp
	accept func(text string, start, end int) bool
}

// spans lists the matches of a pattern, as byte offsets (the groups follow the whole match).
func (p contentPattern) spans(text string) [][]int {
	if p.accept == nil {
		return p.expr.FindAllStringSubmatchIndex(text, -1)
	}
	return findAccepted(p.expr, text, func(groups []int) bool { return p.accept(text, groups[0], groups[1]) })
}

// masked blanks every match, line breaks kept: a masked text has the characters of the original at the same places.
func (p contentPattern) masked(text string) string {
	var out strings.Builder
	last := 0
	for _, span := range p.spans(text) {
		out.WriteString(text[last:span[0]])
		for _, r := range text[span[0]:span[1]] {
			if r == '\n' {
				out.WriteByte('\n')
			} else {
				out.WriteByte(' ')
			}
		}
		last = span[1]
	}
	out.WriteString(text[last:])
	return out.String()
}

// maskAll blanks the matches of some patterns, one after the other.
func maskAll(text string, patterns ...contentPattern) string {
	for _, p := range patterns {
		text = p.masked(text)
	}
	return text
}

// plainPattern is a pattern whose neighbours do not matter.
func plainPattern(expr string) contentPattern {
	return contentPattern{expr: regexp.MustCompile(expr)}
}

// isolatedWord accepts a match with no word character on either side.
func isolatedWord(text string, start, end int) bool {
	return !wordRuneBefore(text, start) && !wordRuneAfter(text, end)
}

// singleBraces accepts a match that is not inside double braces.
func singleBraces(text string, start, end int) bool {
	return !strings.HasSuffix(text[:start], "{") && !strings.HasPrefix(text[end:], "}")
}

// notALink accepts a match that no parenthesis follows: `[name](address)` is a link.
func notALink(text string, _, end int) bool { return !strings.HasPrefix(text[end:], "(") }

// inchesMark accepts a quotation mark that stands for inches: after a digit, before no word.
func inchesMark(text string, start, end int) bool {
	r, size := utf8.DecodeLastRuneInString(text[:start])
	return size > 0 && unicode.Is(unicode.Nd, r) && !wordRuneAfter(text, end)
}

// tightInside says whether what a pair of marks of that many bytes encloses starts and ends without a blank.
func tightInside(text string, start, end, mark int) bool {
	inside := text[start+mark : end-mark]
	first, _ := utf8.DecodeRuneInString(inside)
	last, _ := utf8.DecodeLastRuneInString(inside)
	return !searchSpace(first) && !searchSpace(last)
}

// tightPair accepts a pair of two-character marks around a text with no outer blank.
func tightPair(text string, start, end int) bool { return tightInside(text, start, end, 2) }

// tightIsolatedPair accepts the same pair outside any word.
func tightIsolatedPair(text string, start, end int) bool {
	return isolatedWord(text, start, end) && tightPair(text, start, end)
}

// tightSingle accepts a text between two lone stars, outside any word.
func tightSingle(text string, start, end int) bool {
	return isolatedWord(text, start, end) && !strings.HasSuffix(text[:start], "*") && !strings.HasPrefix(text[end:], "*") &&
		tightInside(text, start, end, 1)
}

const backquotes = "```"

// What is never read as a defect.
var (
	contentCodeFence  = plainPattern(`(?ms)^[ \t]*` + backquotes + `[^\n]*\n.*?^[ \t]*` + backquotes + `[ \t]*$`)
	contentInlineCode = plainPattern("`[^`\n]+`")
	contentURL        = plainPattern(`(?i)https?://[^` + guardSpaceSet + `<>)\]]+|mailto:[^` + guardSpaceSet + `<>)\]]+`)
	contentAngleAddr  = plainPattern(`(?i)<(?:https?://[^>` + guardSpaceSet + `]+|mailto:[^>` + guardSpaceSet +
		`]+|[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,})>`)
	contentWindowsPath = plainPattern(`(?:[A-Za-z]:\\|\\\\[A-Za-z0-9_.-]+\\|%[A-Za-z0-9_]+%\\)[^` + guardSpaceSet + `"'<>|]+`)
	contentImageMark   = plainPattern(`(?i)\[image:[ \t]*([^\]\n]+?)[ \t]*\]`)
	contentBlockMark   = plainPattern(regexp.QuoteMeta(assistantBlockMark))
	contentEmoticon    = contentPattern{regexp.MustCompile(`[:;=]-?[)D(Pp/|\\]|<3`), isolatedWord}
	contentListNumber  = plainPattern(`(?m)^[ \t]*(?:\p{Nd}+|[a-zA-Z])\)`)
	contentInches      = contentPattern{regexp.MustCompile(`"`), inchesMark}
)

// assistantBlockMark opens a block the assistant adds to a text.
const assistantBlockMark = "[Bloc assistant]" //nolint:misspell // mark shared with Python

// literalEscapePattern is an escape sequence written out instead of the character it stands for.
var literalEscapePattern = plainPattern(`\\(?:[nrt"']|u[0-9a-fA-F]{4})`)

// What stands for "to complete" in a placeholder, in English then in French; %s is the closing mark a free part stops
// at.
const (
	placeholderEnglish = `to[ \t]+(?:complete|be[ \t]+completed|fill|confirm|define)|tbd|tba|todo|fixme|`
	placeholderFrench  = `[àa][ \t]+(?:compl[ée]ter|remplir|d[ée]finir|confirmer|pr[ée]ciser|v[ée]rifier|ajouter)|` //nolint:misspell // French placeholders to detect
)

// freePlaceholder is a placeholder with a free part, up to a closing mark.
func freePlaceholder(closing string) string {
	free := `[ \t]+[^` + closing + `\n]{1,40}`
	return `insert` + free + `|your` + free + `|ins[ée]rer` + free + `|votre` + free //nolint:misspell // French placeholders to detect
}

// The unfilled placeholders.
var (
	doubleBracePattern = plainPattern(`\{\{[ \t]*[A-Za-zÀ-ÿ_][` + guardWordSet + `À-ÿ .'-]{0,40}[ \t]*\}\}`)
	singleBracePattern = contentPattern{regexp.MustCompile(`\{[A-Za-zÀ-ÿ_][A-Za-zÀ-ÿ0-9_-]{0,30}\}`), singleBraces}
	bracePhrasePattern = contentPattern{ignoreCase(`\{(?:` + placeholderEnglish + placeholderFrench +
		freePlaceholder(`}`) + `)\}`), singleBraces}
	angleUpperPattern  = plainPattern(`<([A-ZÀ-Ý][A-ZÀ-Ý0-9_ -]{1,35})>`)
	anglePhrasePattern = contentPattern{expr: ignoreCase(`<(?:placeholder|` + placeholderEnglish + placeholderFrench + freePlaceholder(`>`) + `)>`)}
	bracketPattern     = contentPattern{ignoreCase(`\[(?:` + placeholderEnglish + placeholderFrench + freePlaceholder(`\]`) +
		`|to[ \t]+be[ \t]+defined|xxx|placeholder|insert|enter[ \t]+[^\]\n]{1,40}` +
		`|name|first[ _]name|last[ _]name|company|link|url|email|date|time|amount` +
		`|ins[ée]rer|nom(?:[ \t]+de[ \t]+[^\]\n]{1,30})?|pr[ée]nom|heure|lien|montant|entreprise|soci[ée]t[ée])\]`), notALink} //nolint:misspell // French placeholders to detect
	standaloneTodoPattern = contentPattern{regexp.MustCompile(`TODO|TBD|FIXME|XXX`), isolatedWord}
)

// htmlTagNames are read as markup, not as an upper-case placeholder.
var htmlTagNames = wordSet(
	"A B I P S U BR HR EM LI OL UL TD TH TR DIV IMG PRE CODE FONT HEAD HTML BODY SPAN STYLE TABLE TBODY THEAD TFOOT",
	"STRONG SCRIPT BLOCKQUOTE H1 H2 H3 H4 H5 H6",
)

// The kinds of markup a target may not render.
const (
	markupHTMLTag       = "html_tag"
	markupCodeFence     = "code_fence"
	markupInlineCode    = "inline_code"
	markupLowLineBold   = "low_line_bold"
	markupStrikethrough = "strikethrough"
	markupBold          = "bold"
	markupItalic        = "italic"
	markupLink          = "link"
	markupHeading       = "heading"
	markupTable         = "table"
	markupBlockquote    = "blockquote"
)

// markupPatterns recognizes each kind of markup.
var markupPatterns = map[string]contentPattern{
	markupHTMLTag: {expr: ignoreCase(`</?(?:p|br|b|i|u|s|em|strong|a|div|span|ul|ol|li|h[1-6]|table|tr|td|th|thead|tbody|tfoot|` +
		`blockquote|pre|code|hr|img|font|style|script)(?:[^` + guardWordSet + `>][^>]*)?>`)},
	markupCodeFence:     plainPattern(`(?m)^[ \t]*` + backquotes),
	markupInlineCode:    contentInlineCode,
	markupLowLineBold:   {regexp.MustCompile(`__[^\n_]+__`), tightIsolatedPair},
	markupStrikethrough: {regexp.MustCompile(`~~[^\n~]+~~`), tightPair},
	markupBold:          {regexp.MustCompile(`\*\*[^\n*]+\*\*`), tightPair},
	markupItalic:        {regexp.MustCompile(`\*[^\n*]+\*`), tightSingle},
	markupLink:          {expr: ignoreCase(`\[([^\]\n]+)\]\((?:https?://|mailto:)[^)` + guardSpaceSet + `]+\)`)},
	markupHeading:       plainPattern(`(?m)^[ \t]*#{1,6}[ \t]+` + guardNotSpace),
	markupTable:         plainPattern(`(?m)^[ \t]*\|.+\|[ \t]*\n[ \t]*\|?[ \t]*:?-{3,}:?[ \t]*(?:\|[ \t]*:?-{3,}:?[ \t]*)+\|?[ \t]*$`),
	markupBlockquote:    plainPattern(`(?m)^[ \t]*>[ \t]+` + guardNotSpace),
}

// danglingWords never end a finished sentence.
var danglingWords = wordSet(
	"and or but because that which the a an to of with for from into if when while whether until unless",
	"et ou mais car donc que qui dont le la les un une des du au aux de à avec dans sur par chez entre", //nolint:misspell // French words to detect
	"vers sous sans si quand lorsque puisque parce",                                                     //nolint:misspell // French words to detect
)

var (
	contentWordPattern     = regexp.MustCompile(`[A-Za-zÀ-ÿ0-9]+`)
	trailingElisionPattern = regexp.MustCompile(`(?:^|[` + guardSpaceSet + `])([A-Za-zÀ-ÿ]{1,4}['’])$`)
	trailingWordPattern    = regexp.MustCompile(`(?:^|[` + guardSpaceSet + `])([A-Za-zÀ-ÿ]+)$`)
	lineBreaksPattern      = regexp.MustCompile(`[\r\n\t]+`)
)
