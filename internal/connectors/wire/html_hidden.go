package wire

import (
	"strings"
	"unicode"

	"github.com/human-in-command/visum/internal/core"
)

var htmlVoidTags = map[string]bool{
	"area":   true,
	"base":   true,
	"br":     true,
	"col":    true,
	"embed":  true,
	"hr":     true,
	"img":    true,
	"input":  true,
	"link":   true,
	"meta":   true,
	"param":  true,
	"source": true,
	"track":  true,
	"wbr":    true,
}

var htmlBlockTags = map[string]bool{
	"p": true, "div": true, "li": true, "ul": true, "ol": true,
	"table": true, "tr": true, "td": true, "th": true, "blockquote": true,
	"pre": true, "hr": true, "template": true,
	"h1": true, "h2": true, "h3": true, "h4": true, "h5": true, "h6": true,
	"section": true, "article": true, "header": true, "footer": true, "aside": true, "main": true,
}

type htmlTagAttrs struct {
	style     string
	class     string
	id        string
	bgcolor   string
	alt       string
	hasHidden bool
	hasBGAttr bool
}

type htmlBGState uint8

const (
	bgDefault htmlBGState = iota
	bgExplicit
	bgUnknown
)

type htmlVisFrame struct {
	tag              string
	subtreeHidden    bool
	visibilityHidden bool
	fontHidden       bool
	transparentColor bool
	textIndentHidden bool
	hasColor         bool
	color            rgbColor
	bgState          htmlBGState
	bg               rgbColor
}

func (f htmlVisFrame) isHidden() bool {
	if f.subtreeHidden || f.visibilityHidden || f.fontHidden || f.transparentColor || f.textIndentHidden {
		return true
	}
	if !f.hasColor {
		return false
	}
	switch f.bgState {
	case bgDefault:
		return f.color == rgbColor{255, 255, 255}
	case bgExplicit:
		return f.color == f.bg
	case bgUnknown:
		return false
	}
	return false
}

type htmlTagScope struct {
	counts     map[string]int
	tableDepth int
	cellsAt    map[int]int
	rowsAt     map[int]int
}

func newHTMLTagScope() htmlTagScope {
	return htmlTagScope{
		counts:  map[string]int{},
		cellsAt: map[int]int{},
		rowsAt:  map[int]int{},
	}
}

type htmlHiddenStack struct {
	sheet     htmlStyleSheet
	baseFrame htmlVisFrame
	frames    []htmlVisFrame
	scopes    []htmlTagScope
}

func newHTMLHiddenStack(source string) htmlHiddenStack {
	sheet := collectStyleSheet(source)
	var base htmlVisFrame
	for _, rootTag := range []string{"html", "body"} {
		if rules := sheet.tags[rootTag]; len(rules) > 0 {
			decls := map[string]cssDecl{}
			mergeMatchingRules(decls, rules, rootTag)
			applyBackgroundDecls(&base, decls)
		}
	}
	return htmlHiddenStack{
		sheet:     sheet,
		baseFrame: base,
		scopes:    []htmlTagScope{newHTMLTagScope()},
	}
}

func (s *htmlHiddenStack) scope() *htmlTagScope {
	return &s.scopes[len(s.scopes)-1]
}

func (s *htmlHiddenStack) current() htmlVisFrame {
	if len(s.frames) == 0 {
		return s.baseFrame
	}
	return s.frames[len(s.frames)-1]
}

func (s *htmlHiddenStack) isHidden() bool {
	return s.current().isHidden()
}

func (s *htmlHiddenStack) evalChild(tag htmlTextTag, attrs htmlTagAttrs) htmlVisFrame {
	frame := s.current()
	frame.tag = tag.name
	if tag.name == "template" || tag.name == "noscript" || attrs.hasHidden {
		frame.subtreeHidden = true
	}
	if attrs.bgcolor != "" {
		if c, ok := parseBGColorAttr(core.UnescapeHTML(attrs.bgcolor)); ok {
			frame.bgState = bgExplicit
			frame.bg = c
		}
	}
	if attrs.hasBGAttr {
		frame.bgState = bgUnknown
	}
	decls := s.resolveDecls(tag.name, attrs)
	if len(decls) > 0 {
		applyDeclsToFrame(&frame, decls)
	}
	if attrs.hasBGAttr && !strings.EqualFold(decls["background-image"].value, "none") {
		frame.bgState = bgUnknown
	}
	return frame
}

func (s *htmlHiddenStack) pushFrame(frame htmlVisFrame) {
	s.frames = append(s.frames, frame)
	if frame.tag == "template" {
		s.scopes = append(s.scopes, newHTMLTagScope())
		return
	}
	sc := s.scope()
	sc.counts[frame.tag]++
	switch frame.tag {
	case "table":
		sc.tableDepth++
	case "td", "th":
		sc.cellsAt[sc.tableDepth]++
	case "tr":
		sc.rowsAt[sc.tableDepth]++
	}
}

func (s *htmlHiddenStack) popTop() htmlVisFrame {
	top := s.frames[len(s.frames)-1]
	s.frames = s.frames[:len(s.frames)-1]
	if top.tag == "template" {
		if len(s.scopes) > 1 {
			s.scopes = s.scopes[:len(s.scopes)-1]
		}
		return top
	}
	sc := s.scope()
	sc.counts[top.tag]--
	switch top.tag {
	case "table":
		sc.tableDepth = max(0, sc.tableDepth-1)
	case "td", "th":
		sc.cellsAt[sc.tableDepth]--
	case "tr":
		sc.rowsAt[sc.tableDepth]--
	}
	return top
}

func (s *htmlHiddenStack) push(tag htmlTextTag, attrs htmlTagAttrs) htmlVisFrame {
	s.closeImplicitSibling(tag.name)
	frame := s.evalChild(tag, attrs)
	s.pushFrame(frame)
	return frame
}

func (s *htmlHiddenStack) pop(name string) {
	if name == "template" {
		if len(s.scopes) <= 1 {
			return
		}
		for len(s.frames) > 0 {
			if s.popTop().tag == "template" {
				return
			}
		}
		return
	}
	if s.scope().counts[name] == 0 {
		return
	}
	for len(s.frames) > 0 {
		if s.frames[len(s.frames)-1].tag == "template" {
			return
		}
		if s.popTop().tag == name {
			return
		}
	}
}

func (s *htmlHiddenStack) closeImplicitSibling(name string) {
	sc := s.scope()
	switch name {
	case "td", "th":
		if sc.cellsAt[sc.tableDepth] > 0 {
			s.popUntilTableCell()
		}
	case "tr":
		if sc.rowsAt[sc.tableDepth] > 0 || sc.cellsAt[sc.tableDepth] > 0 {
			s.popUntilTableRow()
		}
	}
}

func (s *htmlHiddenStack) popUntilTableCell() {
	for len(s.frames) > 0 {
		topTag := s.frames[len(s.frames)-1].tag
		if topTag == "table" || topTag == "template" {
			return
		}
		top := s.popTop()
		if top.tag == "td" || top.tag == "th" {
			return
		}
	}
}

func (s *htmlHiddenStack) popUntilTableRow() {
	for len(s.frames) > 0 {
		topTag := s.frames[len(s.frames)-1].tag
		if topTag == "table" || topTag == "template" {
			return
		}
		top := s.popTop()
		if top.tag == "tr" {
			return
		}
	}
}

func (s *htmlHiddenStack) resolveDecls(tagName string, attrs htmlTagAttrs) map[string]cssDecl {
	hasTagRules := len(s.sheet.tags[tagName]) > 0
	hasSheet := !s.sheet.empty() && (hasTagRules || attrs.class != "" || attrs.id != "")
	if !hasSheet && attrs.style == "" {
		return nil
	}
	decls := map[string]cssDecl{}
	if hasTagRules {
		mergeMatchingRules(decls, s.sheet.tags[tagName], tagName)
	}
	if hasSheet && attrs.class != "" {
		for _, cls := range strings.Fields(strings.ToLower(core.UnescapeHTML(attrs.class))) {
			mergeMatchingRules(decls, s.sheet.classes[cls], tagName)
		}
	}
	if hasSheet && attrs.id != "" {
		id := strings.ToLower(strings.TrimSpace(core.UnescapeHTML(attrs.id)))
		mergeMatchingRules(decls, s.sheet.ids[id], tagName)
	}
	if attrs.style != "" {
		parseCSSDecls(core.UnescapeHTML(attrs.style), decls, true)
	}
	return decls
}

func mergeMatchingRules(dst map[string]cssDecl, rules []cssRule, tagName string) {
	for _, rule := range rules {
		if rule.tag != "" && rule.tag != tagName {
			continue
		}
		for prop, decl := range rule.decls {
			if prev, exists := dst[prop]; !exists || !prev.important || decl.important {
				dst[prop] = decl
			}
		}
	}
}

func applyDeclsToFrame(frame *htmlVisFrame, decls map[string]cssDecl) {
	if decl, ok := decls["display"]; ok && strings.EqualFold(decl.value, "none") {
		frame.subtreeHidden = true
	}
	if decl, ok := decls["opacity"]; ok && isCSSZeroOpacity(decl.value) {
		frame.subtreeHidden = true
	}
	if decl, ok := decls["visibility"]; ok {
		switch strings.ToLower(decl.value) {
		case "hidden", "collapse":
			frame.visibilityHidden = true
		case "visible":
			frame.visibilityHidden = false
		}
	}
	if decl, ok := decls["font-size"]; ok {
		if hidden, restores := evalFontSize(decl.value); hidden {
			frame.fontHidden = true
		} else if restores {
			frame.fontHidden = false
		}
	}
	if isZeroBoxHidden(decls) || isClipHidden(decls) || isOffScreenBox(decls) {
		frame.subtreeHidden = true
	}
	if decl, ok := decls["text-indent"]; ok {
		if isOffScreenLength(decl.value) {
			frame.textIndentHidden = true
		} else if _, _, okLen := parseCSSLength(decl.value); okLen {
			frame.textIndentHidden = false
		}
	}
	applyColorDecls(frame, decls)
}

func isZeroBoxHidden(decls map[string]cssDecl) bool {
	zeroHeight := isCSSZero(decls["height"].value) || isCSSZero(decls["max-height"].value)
	zeroWidth := isCSSZero(decls["width"].value)
	zeroMaxWidth := isCSSZero(decls["max-width"].value)
	if hasOverflowHidden(decls) {
		if zeroHeight || zeroWidth || zeroMaxWidth {
			return true
		}
		tinyHeight := isTinyDim(decls["height"].value) || isTinyDim(decls["max-height"].value)
		tinyWidth := isTinyDim(decls["width"].value) || isTinyDim(decls["max-width"].value)
		return tinyHeight && tinyWidth
	}
	return (zeroHeight || zeroWidth) && zeroMaxWidth
}

func hasOverflowHidden(decls map[string]cssDecl) bool {
	for _, prop := range []string{"overflow", "overflow-x", "overflow-y"} {
		for _, tok := range strings.Fields(strings.ToLower(decls[prop].value)) {
			if tok == "hidden" || tok == "clip" {
				return true
			}
		}
	}
	return false
}

func isClipHidden(decls map[string]cssDecl) bool {
	if decl, ok := decls["clip"]; ok && isHiddenClip(decl.value) {
		return true
	}
	if decl, ok := decls["clip-path"]; ok && isHiddenClipPath(decl.value) {
		return true
	}
	return false
}

func isOffScreenBox(decls map[string]cssDecl) bool {
	pos := strings.ToLower(decls["position"].value)
	if pos != "absolute" && pos != "fixed" {
		return false
	}
	return isOffScreenLength(decls["left"].value) || isOffScreenLength(decls["top"].value)
}

func applyBackgroundDecls(frame *htmlVisFrame, decls map[string]cssDecl) {
	if bg, hasBG, clearsBG := resolveBackgroundColor(decls); hasBG {
		frame.bgState = bgExplicit
		frame.bg = bg
	} else if clearsBG {
		frame.bgState = bgUnknown
	}
}

func applyColorDecls(frame *htmlVisFrame, decls map[string]cssDecl) {
	applyBackgroundDecls(frame, decls)
	if decl, ok := decls["color"]; ok {
		if c, transparent, parsed := parseCSSColor(decl.value); parsed {
			if transparent {
				frame.transparentColor = true
				frame.hasColor = false
			} else {
				frame.transparentColor = false
				frame.hasColor = true
				frame.color = c
			}
		}
	}
}

func resolveBackgroundColor(decls map[string]cssDecl) (color rgbColor, hasColor, clearsBG bool) {
	if decl, ok := decls["background-image"]; ok {
		low := strings.ToLower(strings.TrimSpace(decl.value))
		if low != "" && low != "none" {
			return rgbColor{}, false, true
		}
	}
	if decl, ok := decls["background-color"]; ok {
		if c, transparent, parsed := parseCSSColor(decl.value); parsed && !transparent {
			return c, true, false
		}
	}
	return rgbColor{}, false, false
}

func parseHTMLAttrs(attrs string) htmlTagAttrs {
	var out htmlTagAttrs
	for attrs != "" {
		attrs = strings.TrimLeft(attrs, " \t\r\n\f/")
		if attrs == "" {
			break
		}
		end := strings.IndexAny(attrs, " \t\r\n\f=/")
		var name string
		if end < 0 {
			name = attrs
			attrs = ""
		} else {
			name = attrs[:end]
			attrs = attrs[end:]
		}
		attrs = strings.TrimLeft(attrs, " \t\r\n\f")
		if attrs == "" || attrs[0] != '=' {
			if strings.EqualFold(name, "hidden") {
				out.hasHidden = true
			}
			continue
		}
		attrs = strings.TrimLeft(attrs[1:], " \t\r\n\f")
		value, rest := htmlTextAttributeValue(attrs)
		attrs = rest
		assignHTMLAttr(&out, name, value)
	}
	return out
}

func assignHTMLAttr(out *htmlTagAttrs, name, value string) {
	switch strings.ToLower(name) {
	case "style":
		out.style = value
	case "class":
		out.class = value
	case "id":
		out.id = value
	case "bgcolor":
		out.bgcolor = value
	case "background":
		out.hasBGAttr = strings.TrimSpace(value) != ""
	case "alt":
		out.alt = value
	case "hidden":
		out.hasHidden = true
	}
}

func isHiddenFiller(r rune) bool {
	switch r {
	case '\u00ad', '\u034f', '\u061c', '\u180e', '\u200b', '\u200c', '\u200d', '\u200e', '\u200f', '\u2060', '\ufeff':
		return true
	}
	return false
}

func formatHiddenMarker(raw string) string {
	var out strings.Builder
	out.Grow(len(raw))
	pendingSpace := false
	for _, r := range raw {
		if isHiddenFiller(r) {
			continue
		}
		if unicode.IsSpace(r) {
			pendingSpace = true
			continue
		}
		if pendingSpace && out.Len() > 0 {
			out.WriteByte(' ')
		}
		pendingSpace = false
		switch r {
		case '[':
			out.WriteByte('(')
		case ']':
			out.WriteByte(')')
		default:
			out.WriteRune(r)
		}
	}
	if out.Len() == 0 {
		return ""
	}
	return "[hidden in HTML: " + out.String() + "]"
}
