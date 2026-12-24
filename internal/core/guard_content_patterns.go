// Go patterns have no look-around and know ASCII words only: a pattern that depends on its neighbours carries an accept function, and classes are spelled for Unicode.

package core

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

type contentPattern struct {
	expr   *regexp.Regexp
	accept func(text string, start, end int) bool
}

// Byte offsets of the matches; the groups follow the whole match.
func (p contentPattern) spans(text string) [][]int {
	if p.accept == nil {
		return p.expr.FindAllStringSubmatchIndex(text, -1)
	}
	return findAccepted(p.expr, text, func(groups []int) bool { return p.accept(text, groups[0], groups[1]) })
}

// Blanks every match, line breaks kept, so positions stay those of the original.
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

func maskAll(text string, patterns ...contentPattern) string {
	for _, p := range patterns {
		text = p.masked(text)
	}
	return text
}

func plainPattern(expr string) contentPattern {
	return contentPattern{expr: regexp.MustCompile(expr)}
}

func isolatedWord(text string, start, end int) bool {
	return !wordRuneBefore(text, start) && !wordRuneAfter(text, end)
}

func singleBraces(text string, start, end int) bool {
	return !strings.HasSuffix(text[:start], "{") && !strings.HasPrefix(text[end:], "}")
}

func notALink(text string, _, end int) bool { return !strings.HasPrefix(text[end:], "(") }

func inchesMark(text string, start, end int) bool {
	r, size := utf8.DecodeLastRuneInString(text[:start])
	return size > 0 && unicode.Is(unicode.Nd, r) && !wordRuneAfter(text, end)
}

// Whether a pair of marks of that many bytes encloses text with no outer blank.
func tightInside(text string, start, end, mark int) bool {
	inside := text[start+mark : end-mark]
	first, _ := utf8.DecodeRuneInString(inside)
	last, _ := utf8.DecodeLastRuneInString(inside)
	return !searchSpace(first) && !searchSpace(last)
}

func tightPair(text string, start, end int) bool { return tightInside(text, start, end, 2) }

func tightIsolatedPair(text string, start, end int) bool {
	return isolatedWord(text, start, end) && tightPair(text, start, end)
}

func tightSingle(text string, start, end int) bool {
	return isolatedWord(text, start, end) && !strings.HasSuffix(text[:start], "*") && !strings.HasPrefix(text[end:], "*") &&
		tightInside(text, start, end, 1)
}

const backquotes = "```"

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

const assistantBlockMark = "[Bloc assistant]" //nolint:misspell // mark shared with Python

var literalEscapePattern = plainPattern(`\\(?:[nrt"']|u[0-9a-fA-F]{4})`)

const (
	placeholderEnglish = `to[ \t]+(?:complete|be[ \t]+completed|fill|confirm|define)|tbd|tba|todo|fixme|`
	placeholderFrench  = `[àa][ \t]+(?:compl[ée]ter|remplir|d[ée]finir|confirmer|pr[ée]ciser|v[ée]rifier|ajouter)|` //nolint:misspell // French placeholders to detect
)

func freePlaceholder(closing string) string {
	free := `[ \t]+[^` + closing + `\n]{1,40}`
	return `insert` + free + `|your` + free + `|ins[ée]rer` + free + `|votre` + free //nolint:misspell // French placeholders to detect
}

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

var htmlTagNames = wordSet(
	"A B I P S U BR HR EM LI OL UL TD TH TR DIV IMG PRE CODE FONT HEAD HTML BODY SPAN STYLE TABLE TBODY THEAD TFOOT",
	"STRONG SCRIPT BLOCKQUOTE H1 H2 H3 H4 H5 H6",
)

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
