// Everything is escaped first, so no free HTML passes; a link keeps only http, https or mailto.
// Inline marks are read as Python's look-around regexes read them, so both give the same HTML.

package core

import (
	"fmt"
	"regexp"
	"strings"
)

var (
	mdHeading  = regexp.MustCompile(`^(#{1,6})[ \t]+(.+?)[ \t]*#*[ \t]*$`)
	mdRule     = regexp.MustCompile(`^[ \t]{0,3}(?:-(?:[ \t]*-){2,}|\*(?:[ \t]*\*){2,}|_(?:[ \t]*_){2,})[ \t]*$`)
	mdBullet   = regexp.MustCompile(`^( *)- (.*)$`)
	mdTableSep = regexp.MustCompile(`^[ \t]*\|?[ \t]*:?-{3,}:?[ \t]*(?:\|[ \t]*:?-{3,}:?[ \t]*)*\|?[ \t]*$`)

	mdLinkSchemes = []string{"http://", "https://", "mailto:"}
)

// Same as Python's html.escape(text, quote=True): Go's escaper spells the quotes differently.
func escapeHTML(text string) string { return htmlEscaper.Replace(text) }

type mdLink struct{ text, url string }

func linkAt(r []rune, start int) (link mdLink, end int, ok bool) {
	j := start + 1
	for j < len(r) && r[j] != ']' && r[j] != '\n' {
		j++
	}
	if j == start+1 || j+1 >= len(r) || r[j] != ']' || r[j+1] != '(' {
		return mdLink{}, 0, false
	}
	k := j + 2
	for k < len(r) && r[k] != ')' && !searchSpace(r[k]) {
		k++
	}
	if k == j+2 || k >= len(r) || r[k] != ')' {
		return mdLink{}, 0, false
	}
	return mdLink{text: string(r[start+1 : j]), url: string(r[j+2 : k])}, k + 1, true
}

func hasLinkScheme(url string) bool {
	lower := strings.ToLower(url)
	for _, scheme := range mdLinkSchemes {
		if strings.HasPrefix(lower, scheme) {
			return true
		}
	}
	return false
}

func keepLinks(raw string, links *[]mdLink) string {
	r := []rune(raw)
	var out strings.Builder
	for i := 0; i < len(r); {
		if r[i] == '[' {
			if link, end, ok := linkAt(r, i); ok {
				if hasLinkScheme(link.url) {
					fmt.Fprintf(&out, "\x00%d\x00", len(*links))
					*links = append(*links, link)
				} else {
					out.WriteString(string(r[i:end]))
				}
				i = end
				continue
			}
		}
		out.WriteRune(r[i])
		i++
	}
	return out.String()
}

func boldAt(r []rune, p int) (inner string, end int, ok bool) {
	if p+2 >= len(r) || r[p] != '*' || r[p+1] != '*' || searchSpace(r[p+2]) || r[p+2] == '\n' {
		return "", 0, false
	}
	for e := p + 3; e+1 < len(r); e++ {
		if r[e-1] == '\n' {
			return "", 0, false
		}
		if !searchSpace(r[e-1]) && r[e] == '*' && r[e+1] == '*' {
			return string(r[p+2 : e]), e + 2, true
		}
	}
	return "", 0, false
}

func italicAt(r []rune, p int) (inner string, end int, ok bool) {
	if r[p] != '*' || (p > 0 && (r[p-1] == '*' || isGuardWordRune(r[p-1]))) {
		return "", 0, false
	}
	if p+1 >= len(r) || searchSpace(r[p+1]) || r[p+1] == '*' || r[p+1] == '\n' {
		return "", 0, false
	}
	for e := p + 2; e < len(r); e++ {
		if r[e-1] == '\n' {
			return "", 0, false
		}
		if r[e] == '*' && !searchSpace(r[e-1]) && r[e-1] != '*' && (e+1 == len(r) || (r[e+1] != '*' && !isGuardWordRune(r[e+1]))) {
			return string(r[p+1 : e]), e + 1, true
		}
	}
	return "", 0, false
}

func markEmphasis(text, tag string, read func([]rune, int) (string, int, bool)) string {
	r := []rune(text)
	var out strings.Builder
	for i := 0; i < len(r); {
		if inner, end, ok := read(r, i); ok {
			out.WriteString("<" + tag + ">" + inner + "</" + tag + ">")
			i = end
			continue
		}
		out.WriteRune(r[i])
		i++
	}
	return out.String()
}

func emphasis(escaped string) string {
	return markEmphasis(markEmphasis(escaped, "strong", boldAt), "em", italicAt)
}

func InlineHTML(line string) string {
	var links []mdLink
	escaped := emphasis(escapeHTML(keepLinks(strings.ReplaceAll(line, "\x00", ""), &links)))
	for i, link := range links {
		anchor := `<a href="` + escapeHTML(link.url) + `">` + emphasis(escapeHTML(link.text)) + `</a>`
		escaped = strings.ReplaceAll(escaped, fmt.Sprintf("\x00%d\x00", i), anchor)
	}
	return escaped
}

type mdElement struct {
	Kind  string
	Text  string
	Depth int
}

const (
	mdItem  = "li"
	mdBlock = "bloc" //nolint:misspell // element kind named as in Python
	mdEmpty = "vide" //nolint:misspell // element kind named as in Python
	mdText  = "txt"
)

func isBlank(line string) bool { return strings.TrimFunc(line, searchSpace) == "" }

func tableCells(line string) []string {
	text := strings.ReplaceAll(strings.TrimFunc(line, searchSpace), `\|`, "\x01")
	text = strings.TrimSuffix(strings.TrimPrefix(text, "|"), "|")
	cells := strings.Split(text, "|")
	for i, cell := range cells {
		cells[i] = strings.ReplaceAll(strings.TrimFunc(cell, searchSpace), "\x01", "|")
	}
	return cells
}

func tableHTML(header []string, rows [][]string) string {
	row := func(cells []string, tag string) string {
		var out strings.Builder
		for i := range header {
			cell := ""
			if i < len(cells) {
				cell = cells[i]
			}
			out.WriteString("<" + tag + ">" + InlineHTML(cell) + "</" + tag + ">")
		}
		return "<tr>" + out.String() + "</tr>"
	}
	var body strings.Builder
	for _, cells := range rows {
		body.WriteString(row(cells, "td"))
	}
	return "<table>" + row(header, "th") + body.String() + "</table>"
}

func listHTML(items []mdElement) string {
	var out strings.Builder
	depth := 0
	for _, item := range items {
		level := min(item.Depth, depth)
		for depth > level+1 {
			out.WriteString("</li></ul>")
			depth--
		}
		if depth == level+1 {
			out.WriteString("</li><li>" + InlineHTML(item.Text))
		} else {
			out.WriteString("<ul><li>" + InlineHTML(item.Text))
			depth++
		}
	}
	out.WriteString(strings.Repeat("</li></ul>", depth))
	return out.String()
}

func readQuote(lines []string, i int) (mdElement, int) {
	quoted := []string{}
	for i < len(lines) && strings.HasPrefix(lines[i], ">") {
		line := strings.TrimPrefix(lines[i], ">")
		quoted = append(quoted, strings.TrimPrefix(line, " "))
		i++
	}
	return mdElement{Kind: mdBlock, Text: "<blockquote>" + MarkdownHTML(strings.Join(quoted, "\n")) + "</blockquote>"}, i
}

func readTable(lines []string, i int) (mdElement, int) {
	header := tableCells(lines[i])
	rows := [][]string{}
	i += 2
	for i < len(lines) && strings.HasPrefix(strings.TrimLeftFunc(lines[i], searchSpace), "|") {
		rows = append(rows, tableCells(lines[i]))
		i++
	}
	return mdElement{Kind: mdBlock, Text: tableHTML(header, rows)}, i
}

func startsTable(lines []string, i int) bool {
	return strings.HasPrefix(strings.TrimLeftFunc(lines[i], searchSpace), "|") && i+1 < len(lines) &&
		mdTableSep.MatchString(lines[i+1]) && strings.Contains(lines[i+1], "|")
}

func readElement(lines []string, i int) (mdElement, int) {
	line := lines[i]
	if m := mdBullet.FindStringSubmatch(line); m != nil {
		return mdElement{Kind: mdItem, Text: m[2], Depth: len(m[1]) / 2}, i + 1
	}
	switch {
	case isBlank(line):
		return mdElement{Kind: mdEmpty}, i + 1
	case strings.HasPrefix(line, ">"):
		return readQuote(lines, i)
	case startsTable(lines, i):
		return readTable(lines, i)
	}
	if m := mdHeading.FindStringSubmatch(line); m != nil {
		level := min(len(m[1]), 3)
		return mdElement{Kind: mdBlock, Text: fmt.Sprintf("<h%d>%s</h%d>", level, InlineHTML(m[2]), level)}, i + 1
	}
	if mdRule.MatchString(line) {
		return mdElement{Kind: mdBlock, Text: "<hr>"}, i + 1
	}
	return mdElement{Kind: mdText, Text: line}, i + 1
}

func isBlockKind(kind string) bool { return kind == mdItem || kind == mdBlock }

func keptElements(elements []mdElement) []mdElement {
	kept := []mdElement{}
	for i, e := range elements {
		if e.Kind == mdEmpty && ((i > 0 && isBlockKind(elements[i-1].Kind)) || (i+1 < len(elements) && isBlockKind(elements[i+1].Kind))) {
			continue
		}
		kept = append(kept, e)
	}
	return kept
}

// The text is escaped first: no free HTML passes.
func MarkdownHTML(text string) string {
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	lines := strings.Split(text, "\n")
	elements := []mdElement{}
	for i := 0; i < len(lines); {
		var e mdElement
		e, i = readElement(lines, i)
		elements = append(elements, e)
	}
	kept := keptElements(elements)
	var out strings.Builder
	items := []mdElement{}
	flush := func() {
		if len(items) > 0 {
			out.WriteString(listHTML(items))
			items = items[:0]
		}
	}
	for i, e := range kept {
		if e.Kind == mdItem {
			items = append(items, e)
			continue
		}
		flush()
		switch e.Kind {
		case mdEmpty:
			out.WriteString("<br>")
		case mdBlock:
			out.WriteString(e.Text)
		default:
			out.WriteString(InlineHTML(e.Text))
			if i+1 >= len(kept) || !isBlockKind(kept[i+1].Kind) {
				out.WriteString("<br>")
			}
		}
	}
	flush()
	return out.String()
}

// Links keep only http, https or mailto; the text is escaped first.
func MailMarkdownHTML(text, mark string) string {
	normalized := strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	lines := strings.Split(normalized, "\n")
	var blocks, para, list []string
	flushPara := func() {
		if len(para) == 0 {
			return
		}
		inline := make([]string, len(para))
		for i, line := range para {
			inline[i] = InlineHTML(line)
		}
		blocks = append(blocks, "<p>"+strings.Join(inline, "<br>")+"</p>")
		para = para[:0]
	}
	flushList := func() {
		if len(list) == 0 {
			return
		}
		var items strings.Builder
		items.WriteString("<ul>")
		for _, item := range list {
			items.WriteString("<li>" + InlineHTML(item) + "</li>")
		}
		items.WriteString("</ul>")
		blocks = append(blocks, items.String())
		list = list[:0]
	}
	for _, line := range lines {
		switch {
		case isBlank(line):
			flushPara()
			flushList()
		case strings.HasPrefix(line, "- "):
			flushPara()
			list = append(list, strings.TrimFunc(line[2:], searchSpace))
		default:
			flushList()
			para = append(para, strings.TrimRightFunc(line, searchSpace))
		}
	}
	flushPara()
	flushList()
	if mark != "" {
		blocks = append([]string{"<p><strong>" + escapeHTML(mark) + "</strong></p>"}, blocks...)
	}
	return strings.Join(blocks, "")
}
