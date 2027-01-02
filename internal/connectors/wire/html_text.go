package wire

import (
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

type htmlTextTag struct {
	name        string
	attrs       string
	closing     bool
	selfClosing bool
}

type htmlTextCell struct {
	table int
	start int
}

type htmlPlainText struct {
	out        strings.Builder
	space      bool
	lines      int
	pre        bool
	tableDepth int
	cells      []htmlTextCell
}

type htmlTextReader struct {
	text       htmlPlainText
	hiddenText htmlPlainText
	hidden     htmlHiddenStack
	markHidden bool
	inHead     bool
	missingEnd map[string]bool
}

func HTMLToText(source string) string {
	return htmlToText(source, true)
}

func HTMLToPlainText(source string) string {
	return htmlToText(source, false)
}

func htmlToText(source string, markHidden bool) string {
	reader := htmlTextReader{
		missingEnd: map[string]bool{},
		markHidden: markHidden,
	}
	if markHidden {
		reader.hidden = newHTMLHiddenStack(source)
	}
	for source != "" {
		source = reader.consume(source)
	}
	reader.flushHidden()
	return strings.TrimSpace(reader.text.out.String())
}

func (r *htmlTextReader) write(source string) {
	if r.inHead {
		return
	}
	if r.markHidden && r.hidden.isHidden() {
		r.hiddenText.write(source)
		return
	}
	r.text.write(source)
}

func (r *htmlTextReader) flushHidden() {
	if !r.markHidden || r.hiddenText.out.Len() == 0 {
		r.hiddenText = htmlPlainText{}
		return
	}
	marker := formatHiddenMarker(r.hiddenText.out.String())
	r.hiddenText = htmlPlainText{}
	if marker != "" {
		r.text.writeLiteral(marker)
	}
}

func (r *htmlTextReader) consume(source string) string {
	i := strings.IndexByte(source, '<')
	if i < 0 {
		r.write(source)
		return ""
	}
	r.write(source[:i])
	source = source[i:]
	if strings.HasPrefix(source, "<!--") {
		return r.skipComment(source)
	}
	tag, n := readHTMLTextTag(source)
	if n == 0 {
		r.write("<")
		return source[1:]
	}
	return r.consumeTag(source[n:], tag)
}

func (r *htmlTextReader) skipComment(source string) string {
	if !r.missingEnd["comment"] {
		if end := strings.Index(source[4:], "-->"); end >= 0 {
			return source[end+7:]
		}
		r.missingEnd["comment"] = true
	}
	source = source[4:]
	if end := strings.IndexAny(source, "<>"); end >= 0 {
		if source[end] == '>' {
			end++
		}
		return source[end:]
	}
	return source
}

func (r *htmlTextReader) skipBlock(source, name string) string {
	if !r.missingEnd[name] {
		if rest, ok := skipHTMLTextBlock(source, name); ok {
			return rest
		}
		r.missingEnd[name] = true
	}
	return source
}

func (r *htmlTextReader) consumeTag(source string, tag htmlTextTag) string {
	switch {
	case tag.name == "":
		return source
	case tag.name == "head":
		r.inHead = !tag.closing
		return source
	case tag.name == "body" && !tag.closing:
		r.inHead = false
		if r.markHidden {
			r.consumeOpenTag(tag)
		}
		return source
	case !tag.closing && (tag.name == "script" || tag.name == "style" || tag.name == "title"):
		return r.skipBlock(source, tag.name)
	case r.inHead && !tag.closing && (tag.name == "p" || tag.name == "div" || tag.name == "table"):
		r.inHead = false
	case r.inHead:
		return source
	}
	if !r.markHidden {
		r.text.tag(tag)
		return source
	}
	r.consumeMarkedTag(tag)
	return source
}

func (r *htmlTextReader) consumeMarkedTag(tag htmlTextTag) {
	if tag.closing {
		wasHidden := r.hidden.isHidden()
		r.hidden.pop(tag.name)
		nowHidden := r.hidden.isHidden()
		if wasHidden && !nowHidden {
			r.flushHidden()
		}
		if !wasHidden || !nowHidden {
			r.text.tag(tag)
		} else {
			r.hiddenText.tag(tag)
		}
		return
	}
	if htmlVoidTags[tag.name] {
		r.consumeVoidTag(tag)
		return
	}
	r.consumeOpenTag(tag)
}

func (r *htmlTextReader) consumeVoidTag(tag htmlTextTag) {
	if r.hidden.isHidden() {
		r.hiddenText.tag(tag)
		return
	}
	if tag.name == "img" {
		attrs := parseHTMLAttrs(tag.attrs)
		if r.hidden.evalChild(tag, attrs).isHidden() {
			if attrs.alt != "" {
				if marker := formatHiddenMarker(core.UnescapeHTML(attrs.alt)); marker != "" {
					r.text.writeLiteral(marker)
				}
			}
			return
		}
	}
	r.text.tag(tag)
}

func (r *htmlTextReader) consumeOpenTag(tag htmlTextTag) {
	attrs := parseHTMLAttrs(tag.attrs)
	wasHidden := r.hidden.isHidden()
	r.hidden.push(tag, attrs)
	nowHidden := r.hidden.isHidden()
	switch {
	case wasHidden && !nowHidden:
		r.flushHidden()
		r.text.tag(tag)
	case !wasHidden && nowHidden:
		if tag.name != "pre" {
			r.text.tag(tag)
		}
	case nowHidden:
		r.hiddenText.tag(tag)
	default:
		r.text.tag(tag)
	}
}

func htmlTextSpace(c byte) bool {
	return strings.ContainsRune(" \t\r\n\f", rune(c))
}

func htmlTextLetter(c byte) bool {
	return c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z'
}

func htmlTextNameChar(c byte) bool {
	return htmlTextLetter(c) || c >= '0' && c <= '9' || c == ':' || c == '-' || c == '_'
}

func readHTMLTextTag(source string) (htmlTextTag, int) {
	var tag htmlTextTag
	if len(source) < 2 || source[0] != '<' {
		return tag, 0
	}
	start := 1
	if source[start] == '/' {
		tag.closing = true
		start++
	}
	if start >= len(source) {
		return tag, 0
	}
	i := start
	if source[i] == '!' || source[i] == '?' {
		end, _ := htmlTextTagEnd(source, i+1)
		if end < 0 {
			return tag, 0
		}
		return tag, end + 1
	}
	if !htmlTextLetter(source[i]) {
		return tag, 0
	}
	for i < len(source) && !htmlTextSpace(source[i]) && source[i] != '/' && source[i] != '>' {
		c := source[i]
		if !htmlTextNameChar(c) {
			return tag, 0
		}
		i++
	}
	end, selfClosing := htmlTextTagEnd(source, i)
	if end < 0 {
		return tag, 0
	}
	tag.name = strings.ToLower(source[start:i])
	tag.selfClosing = !tag.closing && selfClosing
	attrs := source[i:end]
	if tag.selfClosing {
		attrs = strings.TrimRight(attrs, " \t\r\n\f")
		attrs = strings.TrimSuffix(attrs, "/")
	}
	tag.attrs = attrs
	return tag, end + 1
}

func htmlTextTagEnd(source string, start int) (int, bool) {
	var quote byte
	valueStart, unquoted, slashPending := false, false, false
	for i := start; i < len(source); i++ {
		c := source[i]
		if quote != 0 {
			if c == quote {
				quote = 0
			}
			continue
		}
		switch {
		case c == '>':
			return i, slashPending
		case c == '<':
			return -1, false
		case htmlTextSpace(c):
			unquoted = false
		case unquoted:
			continue
		case valueStart:
			valueStart = false
			slashPending = false
			if c == '\'' || c == '"' {
				quote = c
			} else {
				unquoted = true
			}
		case c == '=':
			valueStart = true
			slashPending = false
		case c == '/':
			slashPending = true
		default:
			slashPending = false
		}
	}
	return -1, false
}

func skipHTMLTextBlock(source, name string) (string, bool) {
	for source != "" {
		i := strings.Index(source, "</")
		if i < 0 {
			break
		}
		tag, n := readHTMLTextTag(source[i:])
		if n > 0 && tag.closing && tag.name == name {
			return source[i+n:], true
		}
		source = source[i+2:]
	}
	return "", false
}

func htmlTextImageAlt(attrs string) string {
	return parseHTMLAttrs(attrs).alt
}

func htmlTextAttributeValue(attrs string) (string, string) {
	if attrs == "" {
		return "", ""
	}
	if attrs[0] == '\'' || attrs[0] == '"' {
		end := strings.IndexByte(attrs[1:], attrs[0])
		if end < 0 {
			return attrs[1:], ""
		}
		return attrs[1 : end+1], attrs[end+2:]
	}
	end := strings.IndexAny(attrs, " \t\r\n\f")
	if end < 0 {
		return attrs, ""
	}
	return attrs[:end], attrs[end:]
}

func (t *htmlPlainText) tag(tag htmlTextTag) {
	switch tag.name {
	case "br":
		t.line(min(2, t.lines+1))
	case "td", "th":
		t.finishCell()
		if !tag.closing {
			t.cells = append(t.cells, htmlTextCell{t.tableDepth, t.out.Len()})
			t.space = true
		}
	case "tr":
		t.finishCell()
		t.line(1)
	case "table":
		if tag.closing {
			t.finishCell()
			t.tableDepth = max(0, t.tableDepth-1)
		}
		t.line(1)
		if !tag.closing {
			t.tableDepth++
		}
	case "p", "li", "ul", "ol", "div", "blockquote", "h1", "h2", "h3", "h4", "h5", "h6", "hr":
		t.line(1)
	case "pre":
		t.line(1)
		t.pre = !tag.closing
	case "img":
		if alt := htmlTextImageAlt(tag.attrs); !tag.closing && strings.TrimSpace(alt) != "" {
			t.space = true
			t.write(alt)
			t.space = true
		}
	}
}

func (t *htmlPlainText) finishCell() {
	n := len(t.cells)
	if n == 0 || t.cells[n-1].table != t.tableDepth {
		return
	}
	if t.out.Len() > t.cells[n-1].start {
		t.lines = 0
		t.space = true
	}
	t.cells = t.cells[:n-1]
}

func (t *htmlPlainText) line(n int) {
	if n := len(t.cells); n > 0 && t.out.Len() == t.cells[n-1].start {
		return
	}
	t.lines = max(n, t.lines)
	t.space = false
}

func (t *htmlPlainText) flush() {
	if t.lines == 0 && !t.space {
		return
	}
	if t.out.Len() > 0 {
		s := t.out.String()
		if t.lines > 0 {
			existing := 0
			for i := len(s) - 1; i >= 0 && s[i] == '\n' && existing < t.lines; i-- {
				existing++
			}
			for i := existing; i < t.lines; i++ {
				t.out.WriteByte('\n')
			}
		} else if t.space && !htmlTextSpace(s[len(s)-1]) {
			t.out.WriteByte(' ')
		}
	}
	t.lines = 0
	t.space = false
}

func (t *htmlPlainText) writeLiteral(s string) {
	if s == "" {
		return
	}
	if t.out.Len() > 0 && t.lines == 0 {
		t.space = true
	}
	t.flush()
	t.out.WriteString(s)
	t.space = true
}

func (t *htmlPlainText) write(source string) {
	source = core.UnescapeHTML(source)
	if source == "" {
		return
	}
	if t.pre {
		t.flush()
		t.out.WriteString(strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(source))
		return
	}
	for _, r := range source {
		if r == ' ' || r == '\t' || r == '\r' || r == '\n' || r == '\f' || r == '\u00a0' {
			t.space = true
			continue
		}
		t.flush()
		t.out.WriteRune(r)
	}
}
