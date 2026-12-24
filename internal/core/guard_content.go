// Positions are in characters; an excerpt never shows a secret.

package core

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"
)

// The first two block a message; the others only warn.
const (
	ContentLiteralEscape    = "literal_escape"
	ContentUnfilled         = "unfilled_placeholder"
	ContentUnrenderedMarkup = "unrendered_markup"
	ContentTruncated        = "truncated_text"
)

const (
	ContentTargetChat  = "chat"
	ContentTargetMail  = "mail_html"
	ContentTargetPlain = "plain_text"

	excerptRadius      = 22
	excerptMax         = 60
	blockedDetailCount = 5
)

// An unknown target is read as a chat.
var unrenderedMarkup = map[string][]string{
	ContentTargetChat: {markupHTMLTag, markupCodeFence, markupInlineCode, markupLowLineBold, markupStrikethrough},
	ContentTargetMail: {markupHTMLTag, markupHeading, markupTable, markupBlockquote, markupCodeFence, markupInlineCode,
		markupLowLineBold, markupStrikethrough},
	ContentTargetPlain: {markupHTMLTag, markupBold, markupItalic, markupLink, markupHeading, markupTable, markupBlockquote,
		markupCodeFence, markupInlineCode, markupLowLineBold, markupStrikethrough},
}

func ContentTargetFor(channelType string, plainMail bool) string {
	switch {
	case channelType != ChannelMail:
		return ContentTargetChat
	case plainMail:
		return ContentTargetPlain
	}
	return ContentTargetMail
}

// A defect; its start is in characters.
type ContentFinding struct {
	Code     string
	Excerpt  string
	Position int
	Blocking bool
}

func isBlockingContent(code string) bool {
	return code == ContentLiteralEscape || code == ContentUnfilled
}

// Start and end are in characters.
type span struct{ start, end int }

// A masked text has as many characters as the original.
func runeSpan(text string, start, end int) span {
	first := utf8.RuneCountInString(text[:start])
	return span{first, first + utf8.RuneCountInString(text[start:end])}
}

type contentCheck struct {
	original []rune
	secrets  []span
	surface  string
	findings []ContentFinding
}

// The kept text is found again from the left and from the right; where the two differ, the widest place is hidden.
func secretSpans(text string) []span {
	kept := strings.Split(MaskSecrets(text), SecretMask)
	starts := make([]int, len(kept)-1)
	at := 0
	for i := range starts {
		index := strings.Index(text[at:], kept[i])
		if index < 0 {
			return []span{{0, utf8.RuneCountInString(text)}}
		}
		at += index + len(kept[i])
		starts[i] = at
	}
	spans := make([]span, len(starts))
	end := len(text)
	for i := len(starts) - 1; i >= 0; i-- {
		index := strings.LastIndex(text[:end], kept[i+1])
		if index < starts[i] {
			return []span{{0, utf8.RuneCountInString(text)}}
		}
		end = index
		spans[i] = runeSpan(text, starts[i], end)
	}
	return spans
}

func (c *contentCheck) visible(low, high int) string {
	var out strings.Builder
	at := low
	for _, secret := range c.secrets {
		if secret.end <= at || secret.start >= high {
			continue
		}
		out.WriteString(string(c.original[at:max(at, secret.start)]))
		out.WriteString(SecretMask)
		at = min(secret.end, high)
	}
	out.WriteString(string(c.original[at:high]))
	return out.String()
}

// On one line, with the secrets masked.
func (c *contentCheck) excerpt(at span) string {
	low, high := max(0, at.start-excerptRadius), min(len(c.original), at.end+excerptRadius)
	piece := lineBreaksPattern.ReplaceAllLiteralString(c.visible(low, high), " ")
	piece = MaskSecrets(strings.TrimFunc(piece, searchSpace))
	if low > 0 {
		piece = "…" + piece
	}
	if high < len(c.original) {
		piece += "…"
	}
	if utf8.RuneCountInString(piece) > excerptMax {
		piece = searchRunesPrefix(piece, excerptMax-1) + "…"
	}
	return piece
}

func (c *contentCheck) add(code string, at span) {
	c.findings = append(c.findings, ContentFinding{Code: code, Excerpt: c.excerpt(at), Position: at.start, Blocking: isBlockingContent(code)})
}

func (c *contentCheck) addSorted(code string, spans []span) {
	sort.SliceStable(spans, func(i, j int) bool {
		if spans[i].start != spans[j].start {
			return spans[i].start < spans[j].start
		}
		return spans[i].end < spans[j].end
	})
	for _, at := range spans {
		c.add(code, at)
	}
}

func (c *contentCheck) findEscapes() {
	surface := maskAll(c.surface, contentCodeFence, contentInlineCode, contentURL, contentWindowsPath)
	for _, m := range literalEscapePattern.spans(surface) {
		c.add(ContentLiteralEscape, runeSpan(surface, m[0], m[1]))
	}
}

func (c *contentCheck) findPlaceholders() {
	surface := maskAll(c.surface, contentCodeFence, contentInlineCode, contentURL, contentAngleAddr)
	taken := [][2]int{}
	take := func(m []int) {
		for _, t := range taken {
			if m[1] > t[0] && m[0] < t[1] {
				return
			}
		}
		taken = append(taken, [2]int{m[0], m[1]})
	}
	for _, pattern := range []contentPattern{doubleBracePattern, bracePhrasePattern, anglePhrasePattern, bracketPattern} {
		for _, m := range pattern.spans(surface) {
			take(m)
		}
	}
	for _, m := range singleBracePattern.spans(surface) {
		if strings.HasSuffix(surface[:m[0]], "/") && strings.HasPrefix(surface[m[1]:], "/") {
			continue
		}
		take(m)
	}
	for _, m := range angleUpperPattern.spans(surface) {
		if !htmlTagNames[strings.TrimFunc(surface[m[2]:m[3]], searchSpace)] {
			take(m)
		}
	}
	for _, m := range standaloneTodoPattern.spans(surface) {
		take(m)
	}
	spans := []span{}
	for _, t := range taken {
		spans = append(spans, runeSpan(surface, t[0], t[1]))
	}
	c.addSorted(ContentUnfilled, spans)
}

func (c *contentCheck) findMarkup(target string) {
	kinds, known := unrenderedMarkup[target]
	if !known {
		kinds = unrenderedMarkup[ContentTargetChat]
	}
	withCode := maskAll(c.surface, contentURL, contentAngleAddr)
	withoutFences := maskAll(withCode, contentCodeFence)
	withoutCode := maskAll(withoutFences, contentInlineCode)
	spans := []span{}
	for _, kind := range kinds {
		surface := withoutCode
		switch kind {
		case markupHTMLTag, markupCodeFence:
			surface = withCode
		case markupInlineCode:
			surface = withoutFences
		case markupLink:
			surface = maskAll(c.surface, contentCodeFence, contentInlineCode)
		case markupItalic:
			surface = maskAll(withoutCode, markupPatterns[markupBold])
		}
		if found := markupPatterns[kind].spans(surface); len(found) > 0 {
			spans = append(spans, runeSpan(surface, found[0][0], found[0][1]))
		}
	}
	c.addSorted(ContentUnrenderedMarkup, spans)
}

func firstUnbalanced(surface []rune) (int, bool) {
	closing := map[rune]rune{')': '(', ']': '[', '}': '{', '»': '«'}
	opened := map[rune][]int{'(': nil, '[': nil, '{': nil, '«': nil}
	quotes := []int{}
	for i, r := range surface {
		if _, opens := opened[r]; opens {
			opened[r] = append(opened[r], i)
			continue
		}
		if opener, closes := closing[r]; closes {
			stack := opened[opener]
			if len(stack) == 0 {
				return i, true
			}
			opened[opener] = stack[:len(stack)-1]
			continue
		}
		if r == '"' {
			quotes = append(quotes, i)
		}
	}
	first := -1
	keep := func(at int) {
		if first < 0 || at < first {
			first = at
		}
	}
	for _, stack := range opened {
		for _, at := range stack {
			keep(at)
		}
	}
	if len(quotes)%2 == 1 {
		keep(quotes[len(quotes)-1])
	}
	return first, first >= 0
}

func (c *contentCheck) findTruncation() {
	surface := maskAll(c.surface, contentCodeFence, contentInlineCode, contentURL, contentAngleAddr, contentEmoticon,
		contentListNumber, contentInches)
	if at, unbalanced := firstUnbalanced([]rune(surface)); unbalanced {
		c.add(ContentTruncated, span{at, at + 1})
		return
	}
	end := strings.TrimRightFunc(surface, searchSpace)
	if end == "" {
		return
	}
	if strings.HasSuffix(end, ",") || strings.HasSuffix(end, ";") {
		c.add(ContentTruncated, runeSpan(end, len(end)-1, len(end)))
		return
	}
	if len(contentWordPattern.FindAllStringIndex(end, 2)) < 2 {
		return
	}
	if m := trailingElisionPattern.FindStringSubmatchIndex(end); m != nil {
		c.add(ContentTruncated, runeSpan(end, m[2], m[3]))
		return
	}
	if m := trailingWordPattern.FindStringSubmatchIndex(end); m != nil && danglingWords[foldCase(end[m[2]:m[3]])] {
		c.add(ContentTruncated, runeSpan(end, m[2], m[3]))
	}
}

// mark is the signature mark that leaves with the text, "" for none; it is never a defect.
func CheckContent(text, target, mark string) []ContentFinding {
	if strings.TrimFunc(text, searchSpace) == "" {
		return []ContentFinding{}
	}
	surface := maskAll(text, contentImageMark, contentBlockMark)
	for _, own := range []string{DefaultMarkText, mark} {
		if own = strings.TrimFunc(own, searchSpace); own != "" {
			surface = maskAll(surface, contentPattern{expr: regexp.MustCompile(regexp.QuoteMeta(own))})
		}
	}
	check := &contentCheck{original: []rune(text), secrets: secretSpans(text), surface: surface, findings: []ContentFinding{}}
	check.findEscapes()
	check.findPlaceholders()
	check.findMarkup(target)
	check.findTruncation()
	sort.SliceStable(check.findings, func(i, j int) bool {
		a, b := check.findings[i], check.findings[j]
		if a.Blocking != b.Blocking {
			return a.Blocking
		}
		if a.Position != b.Position {
			return a.Position < b.Position
		}
		return a.Code < b.Code
	})
	return check.findings
}

// A warning cannot be overridden: it blocks nothing.
func ContentOverrides(given []string) (codes, unknown []string) {
	codes, unknown = []string{}, []string{}
	for _, raw := range given {
		for _, piece := range strings.Split(raw, ",") {
			code := strings.TrimFunc(piece, searchSpace)
			switch {
			case code == "":
			case isBlockingContent(code):
				if !containsString(codes, code) {
					codes = append(codes, code)
				}
			case !containsString(unknown, code):
				unknown = append(unknown, code)
			}
		}
	}
	sort.Strings(codes)
	return codes, unknown
}

func SplitContentBlocks(findings []ContentFinding, overridden []string) (remaining []ContentFinding, used []string) {
	remaining, used = []ContentFinding{}, []string{}
	for _, f := range findings {
		switch {
		case !f.Blocking:
		case !containsString(overridden, f.Code):
			remaining = append(remaining, f)
		case !containsString(used, f.Code):
			used = append(used, f.Code)
		}
	}
	sort.Strings(used)
	return remaining, used
}

func contentLine(f ContentFinding, tr *Translator) string {
	key := "msg.content.advisory_warning"
	if f.Blocking {
		key = "msg.content.blocking_warning"
	}
	return tr.T(key, StringParam("code", f.Code), IntParam("position", int64(f.Position)), StringParam("excerpt", f.Excerpt))
}

func ContentWarnings(findings []ContentFinding, withBlocking bool, tr *Translator) []string {
	lines := []string{}
	for _, f := range findings {
		if withBlocking || !f.Blocking {
			lines = append(lines, contentLine(f, tr))
		}
	}
	return lines
}

func ContentBlockedReason(remaining []ContentFinding, tr *Translator) string {
	codes, details := []string{}, []string{}
	for i, f := range remaining {
		if !containsString(codes, f.Code) {
			codes = append(codes, f.Code)
		}
		if i < blockedDetailCount {
			details = append(details, fmt.Sprintf("%s @%d (%s)", f.Code, f.Position, f.Excerpt))
		}
	}
	sort.Strings(codes)
	return tr.T("msg.content.blocked_reason", StringParam("details", strings.Join(details, ", ")), StringParam("codes", strings.Join(codes, ", ")))
}

// The subcode base in the refusal list is the internal name Python uses (`code:finding`); the error keeps the public code.
const contentBlockedSubcoded = "contenu_bloque" //nolint:misspell // internal name shared with Python

// One refusal per blocking finding; an empty list lets the text go.
func ContentRefusals(remaining []ContentFinding, tr *Translator) []Refusal {
	refusals := []Refusal{}
	for _, f := range remaining {
		excerpt, position := f.Excerpt, f.Position
		refusals = append(refusals, Refusal{Code: contentBlockedSubcoded + ":" + f.Code, Reason: contentLine(f, tr),
			Rule: tr.T("regle.contenu"), Excerpt: &excerpt, Position: &position})
	}
	return refusals
}
