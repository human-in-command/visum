package wire

import (
	"html"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

type htmlHiddenRewriter struct {
	source         string
	out            strings.Builder
	rewrote        bool
	copyFrom       int
	inHead         bool
	hidden         htmlHiddenStack
	hiddenText     htmlPlainText
	hiddenBlock    bool
	openedBlockDiv bool
	missingEnd     map[string]bool
	inlineTagText  func(name, attrs string) string
}

func MarkHiddenHTML(source string, inlineTagText func(name, attrs string) string) string {
	rw := htmlHiddenRewriter{
		source:        source,
		hidden:        newHTMLHiddenStack(source),
		missingEnd:    map[string]bool{},
		inlineTagText: inlineTagText,
	}
	rw.run()
	if !rw.rewrote {
		return source
	}
	return rw.out.String()
}

func (rw *htmlHiddenRewriter) run() {
	pos := 0
	for pos < len(rw.source) {
		rel := strings.IndexByte(rw.source[pos:], '<')
		if rel < 0 {
			rw.handleText(pos, len(rw.source))
			break
		}
		tagStart := pos + rel
		rw.handleText(pos, tagStart)
		pos = rw.handleAngle(tagStart)
	}
	if rw.hidden.isHidden() {
		rw.flushHidden(true)
	} else if rw.rewrote {
		rw.out.WriteString(rw.source[rw.copyFrom:])
	}
}

func (rw *htmlHiddenRewriter) handleText(start, end int) {
	if start >= end || rw.inHead {
		return
	}
	if rw.hidden.isHidden() {
		rw.hiddenText.write(rw.source[start:end])
	}
}

func (rw *htmlHiddenRewriter) handleAngle(tagStart int) int {
	rest := rw.source[tagStart:]
	if strings.HasPrefix(rest, "<!--") {
		return tagStart + rw.skipCommentLen(rest)
	}
	tag, n := readHTMLTextTag(rest)
	if n == 0 {
		rw.handleText(tagStart, tagStart+1)
		return tagStart + 1
	}
	tagEnd := tagStart + n
	return rw.handleTag(tagStart, tagEnd, tag)
}

func (rw *htmlHiddenRewriter) skipCommentLen(rest string) int {
	if !rw.missingEnd["comment"] {
		if end := strings.Index(rest[4:], "-->"); end >= 0 {
			return end + 7
		}
		rw.missingEnd["comment"] = true
	}
	if end := strings.IndexAny(rest[4:], "<>"); end >= 0 {
		if rest[4+end] == '>' {
			end++
		}
		return 4 + end
	}
	return len(rest)
}

func (rw *htmlHiddenRewriter) skipBlockEnd(tagEnd int, name string) int {
	if !rw.missingEnd[name] {
		if rest, ok := skipHTMLTextBlock(rw.source[tagEnd:], name); ok {
			return len(rw.source) - len(rest)
		}
		rw.missingEnd[name] = true
	}
	return tagEnd
}

func (rw *htmlHiddenRewriter) beginRewrite(upTo int) {
	if !rw.rewrote {
		rw.rewrote = true
		rw.out.Grow(len(rw.source))
	}
	if upTo > rw.copyFrom {
		rw.out.WriteString(rw.source[rw.copyFrom:upTo])
	}
}

func (rw *htmlHiddenRewriter) flushHidden(blockClose bool) {
	marker := ""
	if rw.hiddenText.out.Len() > 0 {
		marker = formatHiddenMarker(rw.hiddenText.out.String())
		rw.hiddenText = htmlPlainText{}
	}
	if marker != "" {
		escaped := html.EscapeString(marker)
		if blockClose && rw.hiddenBlock && !rw.openedBlockDiv {
			rw.out.WriteString("<div> ")
			rw.out.WriteString(escaped)
			rw.out.WriteString(" </div>")
		} else {
			rw.out.WriteByte(' ')
			rw.out.WriteString(escaped)
			rw.out.WriteByte(' ')
		}
	}
	if blockClose && rw.openedBlockDiv {
		rw.out.WriteString("</div>")
		rw.openedBlockDiv = false
	}
	if blockClose {
		rw.hiddenBlock = false
	}
}

func (rw *htmlHiddenRewriter) handleTag(tagStart, tagEnd int, tag htmlTextTag) int {
	switch {
	case tag.name == "":
		return tagEnd
	case tag.name == "head":
		rw.inHead = !tag.closing
		return tagEnd
	case tag.name == "body" && !tag.closing:
		rw.inHead = false
		rw.handleOpenTag(tagStart, tagEnd, tag)
		return tagEnd
	case !tag.closing && (tag.name == "script" || tag.name == "style" || tag.name == "title"):
		return rw.skipBlockEnd(tagEnd, tag.name)
	case rw.inHead && !tag.closing && (tag.name == "p" || tag.name == "div" || tag.name == "table"):
		rw.inHead = false
	case rw.inHead:
		return tagEnd
	}
	if tag.closing {
		rw.handleCloseTag(tagEnd, tag)
		return tagEnd
	}
	if htmlVoidTags[tag.name] || (tag.selfClosing && rw.inlineTagText != nil && rw.inlineTagText(tag.name, tag.attrs) != "") {
		rw.handleVoidTag(tagStart, tagEnd, tag)
		return tagEnd
	}
	rw.handleOpenTag(tagStart, tagEnd, tag)
	return tagEnd
}

func (rw *htmlHiddenRewriter) handleCloseTag(tagEnd int, tag htmlTextTag) {
	wasHidden := rw.hidden.isHidden()
	rw.hidden.pop(tag.name)
	nowHidden := rw.hidden.isHidden()
	switch {
	case wasHidden && !nowHidden:
		rw.flushHidden(true)
		rw.copyFrom = tagEnd
	case !wasHidden && nowHidden:
		rw.beginRewrite(tagEnd)
		rw.copyFrom = tagEnd
	case nowHidden:
		rw.hiddenText.tag(tag)
	}
}

func (rw *htmlHiddenRewriter) handleVoidTag(tagStart, tagEnd int, tag htmlTextTag) {
	if rw.hidden.isHidden() {
		rw.emitHiddenInline(tag)
		rw.hiddenText.tag(tag)
		return
	}
	attrs := parseHTMLAttrs(tag.attrs)
	if !rw.hidden.evalChild(tag, attrs).isHidden() {
		return
	}
	rw.beginRewrite(tagStart)
	text := ""
	if tag.name == "img" {
		text = attrs.alt
	} else if rw.inlineTagText != nil {
		text = rw.inlineTagText(tag.name, tag.attrs)
	}
	if text != "" {
		if marker := formatHiddenMarker(core.UnescapeHTML(text)); marker != "" {
			rw.out.WriteByte(' ')
			rw.out.WriteString(html.EscapeString(marker))
			rw.out.WriteByte(' ')
		}
	}
	rw.copyFrom = tagEnd
}

func (rw *htmlHiddenRewriter) handleOpenTag(tagStart, tagEnd int, tag htmlTextTag) {
	attrs := parseHTMLAttrs(tag.attrs)
	wasHidden := rw.hidden.isHidden()
	rw.hidden.push(tag, attrs)
	nowHidden := rw.hidden.isHidden()
	switch {
	case !wasHidden && nowHidden:
		rw.beginRewrite(tagStart)
		rw.hiddenBlock = htmlBlockTags[tag.name]
		rw.openedBlockDiv = false
		rw.emitHiddenInline(tag)
		rw.copyFrom = tagEnd
	case wasHidden && !nowHidden:
		if rw.hiddenBlock && !rw.openedBlockDiv {
			rw.out.WriteString("<div>")
			rw.openedBlockDiv = true
		}
		rw.flushHidden(false)
		rw.copyFrom = tagStart
	case nowHidden:
		rw.emitHiddenInline(tag)
		rw.hiddenText.tag(tag)
	}
}

func (rw *htmlHiddenRewriter) emitHiddenInline(tag htmlTextTag) {
	if rw.inlineTagText == nil {
		return
	}
	if txt := rw.inlineTagText(tag.name, tag.attrs); txt != "" {
		rw.hiddenText.write(txt)
	}
}
