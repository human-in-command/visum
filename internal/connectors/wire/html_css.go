package wire

import "strings"

type cssDecl struct {
	value     string
	important bool
}

type cssRule struct {
	tag   string
	decls map[string]cssDecl
}

type htmlStyleSheet struct {
	tags    map[string][]cssRule
	classes map[string][]cssRule
	ids     map[string][]cssRule
}

var allowedStyleTagSelectors = map[string]bool{
	"body":  true,
	"html":  true,
	"table": true,
	"td":    true,
	"th":    true,
	"div":   true,
	"p":     true,
	"span":  true,
	"a":     true,
}

var relevantCSSProps = map[string]bool{
	"display":          true,
	"visibility":       true,
	"opacity":          true,
	"font-size":        true,
	"height":           true,
	"max-height":       true,
	"width":            true,
	"max-width":        true,
	"overflow":         true,
	"overflow-x":       true,
	"overflow-y":       true,
	"clip":             true,
	"clip-path":        true,
	"text-indent":      true,
	"position":         true,
	"left":             true,
	"top":              true,
	"color":            true,
	"background-color": true,
	"background":       true,
	"background-image": true,
}

func (s *htmlStyleSheet) empty() bool {
	return len(s.tags) == 0 && len(s.classes) == 0 && len(s.ids) == 0
}

func collectStyleSheet(source string) htmlStyleSheet {
	var sheet htmlStyleSheet
	if !containsASCIIFold(source, "</style") {
		return sheet
	}
	missing := map[string]bool{}
	for source != "" {
		i := strings.IndexByte(source, '<')
		if i < 0 {
			break
		}
		source = source[i:]
		if strings.HasPrefix(source, "<!--") {
			source = skipCommentLinear(source, missing)
			continue
		}
		tag, n := readHTMLTextTag(source)
		if n == 0 {
			source = source[1:]
			continue
		}
		source = consumeStyleScanTag(source[n:], tag, missing, &sheet)
	}
	return sheet
}

func consumeStyleScanTag(source string, tag htmlTextTag, missing map[string]bool, sheet *htmlStyleSheet) string {
	if tag.closing {
		return source
	}
	switch tag.name {
	case "script", "template", "noscript":
		if missing[tag.name] {
			return source
		}
		if rest, ok := skipHTMLTextBlock(source, tag.name); ok {
			return rest
		}
		missing[tag.name] = true
	case "style":
		if missing["style"] {
			return source
		}
		if body, rest, ok := extractHTMLBlock(source, "style"); ok {
			parseStyleSheet(body, sheet)
			return rest
		}
		missing["style"] = true
	}
	return source
}

func skipCommentLinear(source string, missing map[string]bool) string {
	if !missing["comment"] {
		if end := strings.Index(source[4:], "-->"); end >= 0 {
			return source[end+7:]
		}
		missing["comment"] = true
	}
	return source[4:]
}

func extractHTMLBlock(source, name string) (body, rest string, ok bool) {
	scan := source
	offset := 0
	for scan != "" {
		i := strings.Index(scan, "</")
		if i < 0 {
			return "", "", false
		}
		tag, n := readHTMLTextTag(scan[i:])
		if n > 0 && tag.closing && tag.name == name {
			return source[:offset+i], scan[i+n:], true
		}
		offset += i + 2
		scan = scan[i+2:]
	}
	return "", "", false
}

func containsASCIIFold(s, needle string) bool {
	if len(needle) == 0 {
		return true
	}
	if len(needle) > len(s) {
		return false
	}
	first := needle[0]
	for i := 0; i <= len(s)-len(needle); i++ {
		if asciiLower(s[i]) == first && strings.EqualFold(s[i:i+len(needle)], needle) {
			return true
		}
	}
	return false
}

func asciiLower(c byte) byte {
	if c >= 'A' && c <= 'Z' {
		return c + ('a' - 'A')
	}
	return c
}

func stripCSSComments(s string) string {
	if !strings.Contains(s, "/*") {
		return s
	}
	var out strings.Builder
	out.Grow(len(s))
	for s != "" {
		i := strings.Index(s, "/*")
		if i < 0 {
			out.WriteString(s)
			break
		}
		out.WriteString(s[:i])
		end := strings.Index(s[i+2:], "*/")
		if end < 0 {
			break
		}
		s = s[i+2+end+2:]
	}
	return out.String()
}

func parseStyleSheet(css string, sheet *htmlStyleSheet) {
	css = stripCSSComments(css)
	i := 0
	for i < len(css) {
		i = skipCSSLeading(css, i)
		if i >= len(css) {
			break
		}
		if css[i] == '@' {
			i = skipCSSAtRule(css, i)
			continue
		}
		selStart := i
		for i < len(css) && css[i] != '{' && css[i] != '}' {
			i = advanceCSSChar(css, i)
		}
		if i >= len(css) {
			break
		}
		if css[i] == '}' {
			i++
			continue
		}
		selectors := css[selStart:i]
		body, next := readCSSBlock(css, i)
		i = next
		addStyleSheetRules(sheet, selectors, body)
	}
}

func skipCSSLeading(css string, i int) int {
	for i < len(css) {
		if htmlTextSpace(css[i]) {
			i++
			continue
		}
		if strings.HasPrefix(css[i:], "<!--") {
			i += 4
			continue
		}
		if strings.HasPrefix(css[i:], "-->") {
			i += 3
			continue
		}
		break
	}
	return i
}

func skipCSSAtRule(css string, i int) int {
	for i < len(css) {
		if css[i] == ';' {
			return i + 1
		}
		if css[i] == '{' {
			_, next := readCSSBlock(css, i)
			return next
		}
		i = advanceCSSChar(css, i)
	}
	return i
}

func readCSSBlock(css string, openBrace int) (string, int) {
	depth := 1
	i := openBrace + 1
	for i < len(css) && depth > 0 {
		switch css[i] {
		case '{':
			depth++
			i++
		case '}':
			depth--
			if depth == 0 {
				return css[openBrace+1 : i], i + 1
			}
			i++
		default:
			i = advanceCSSChar(css, i)
		}
	}
	return css[openBrace+1:], len(css)
}

func advanceCSSChar(css string, i int) int {
	c := css[i]
	if c != '"' && c != '\'' {
		return i + 1
	}
	quote := c
	i++
	for i < len(css) {
		if css[i] == '\\' && i+1 < len(css) {
			i += 2
			continue
		}
		if css[i] == quote {
			return i + 1
		}
		i++
	}
	return i
}

func addStyleSheetRules(sheet *htmlStyleSheet, selectors, body string) {
	decls := map[string]cssDecl{}
	parseCSSDecls(body, decls, true)
	if len(decls) == 0 {
		return
	}
	for _, rawSel := range strings.Split(selectors, ",") {
		kind, tag, name, ok := parseSimpleSelector(rawSel)
		if !ok {
			continue
		}
		rule := cssRule{tag: tag, decls: decls}
		switch kind {
		case 't':
			if sheet.tags == nil {
				sheet.tags = map[string][]cssRule{}
			}
			sheet.tags[name] = append(sheet.tags[name], rule)
		case '.':
			if sheet.classes == nil {
				sheet.classes = map[string][]cssRule{}
			}
			sheet.classes[name] = append(sheet.classes[name], rule)
		default:
			if sheet.ids == nil {
				sheet.ids = map[string][]cssRule{}
			}
			sheet.ids[name] = append(sheet.ids[name], rule)
		}
	}
}

func parseSimpleSelector(raw string) (kind byte, tag, name string, ok bool) {
	s := strings.TrimSpace(raw)
	if s == "" || strings.ContainsAny(s, " \t\r\n\f>+~:[]*()") {
		return 0, "", "", false
	}
	sep := strings.IndexAny(s, ".#")
	if sep < 0 {
		lower := strings.ToLower(s)
		if allowedStyleTagSelectors[lower] {
			return 't', lower, lower, true
		}
		return 0, "", "", false
	}
	kind = s[sep]
	tag = strings.ToLower(s[:sep])
	name = strings.ToLower(s[sep+1:])
	if name == "" || strings.ContainsAny(name, ".#") {
		return 0, "", "", false
	}
	if tag != "" && !validCSSIdent(tag) {
		return 0, "", "", false
	}
	if !validCSSIdent(name) {
		return 0, "", "", false
	}
	return kind, tag, name, true
}

func validCSSIdent(s string) bool {
	for i := 0; i < len(s); i++ {
		if !htmlTextNameChar(s[i]) {
			return false
		}
	}
	return len(s) > 0
}

func parseCSSDecls(raw string, dst map[string]cssDecl, filterRelevant bool) {
	raw = stripCSSComments(raw)
	for _, entry := range splitCSSDecls(raw) {
		colon := strings.IndexByte(entry, ':')
		if colon < 0 {
			continue
		}
		prop := strings.ToLower(strings.TrimSpace(entry[:colon]))
		if prop == "" || (filterRelevant && !relevantCSSProps[prop]) {
			continue
		}
		val, important := stripCSSImportant(strings.TrimSpace(entry[colon+1:]))
		if val == "" {
			continue
		}
		if prop == "background" {
			expandBackgroundShorthand(dst, val, important)
			continue
		}
		setCSSDecl(dst, prop, val, important)
	}
}

func setCSSDecl(dst map[string]cssDecl, prop, val string, important bool) {
	if prev, exists := dst[prop]; !exists || !prev.important || important {
		dst[prop] = cssDecl{value: val, important: important}
	}
}

func expandBackgroundShorthand(dst map[string]cssDecl, val string, important bool) {
	hasImage, hasNoneOrTransparent := false, false
	colorToken := ""
	for _, tok := range splitCSSValueTokens(val) {
		low := strings.ToLower(tok)
		if strings.Contains(low, "url(") || strings.Contains(low, "gradient(") {
			hasImage = true
			continue
		}
		if low == "none" || low == "transparent" {
			hasNoneOrTransparent = true
			continue
		}
		if _, transparent, parsed := parseCSSColor(low); parsed && !transparent {
			colorToken = low
		}
	}
	switch {
	case hasImage:
		setCSSDecl(dst, "background-image", "image", important)
		if colorToken != "" {
			setCSSDecl(dst, "background-color", colorToken, important)
		} else {
			setCSSDecl(dst, "background-color", "transparent", important)
		}
	case colorToken != "":
		setCSSDecl(dst, "background-image", "none", important)
		setCSSDecl(dst, "background-color", colorToken, important)
	case hasNoneOrTransparent:
		setCSSDecl(dst, "background-image", "none", important)
		setCSSDecl(dst, "background-color", "transparent", important)
	}
}

func splitCSSValueTokens(s string) []string {
	var tokens []string
	start := -1
	paren := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '(' {
			if start < 0 {
				start = i
			}
			paren++
		} else if c == ')' {
			if paren > 0 {
				paren--
			}
		} else if htmlTextSpace(c) && paren == 0 {
			if start >= 0 {
				tokens = append(tokens, s[start:i])
				start = -1
			}
		} else if start < 0 {
			start = i
		}
	}
	if start >= 0 {
		tokens = append(tokens, s[start:])
	}
	return tokens
}

func splitCSSDecls(s string) []string {
	var parts []string
	start := 0
	paren := 0
	for i := 0; i < len(s); {
		switch s[i] {
		case '"', '\'':
			i = advanceCSSChar(s, i)
		case '(':
			paren++
			i++
		case ')':
			if paren > 0 {
				paren--
			}
			i++
		case ';':
			if paren == 0 {
				parts = append(parts, s[start:i])
				start = i + 1
			}
			i++
		default:
			i++
		}
	}
	if start < len(s) {
		parts = append(parts, s[start:])
	}
	return parts
}

func stripCSSImportant(val string) (string, bool) {
	trimmed := strings.TrimRight(val, " \t\r\n\f")
	if len(trimmed) < 10 || !strings.EqualFold(trimmed[len(trimmed)-9:], "important") {
		return trimmed, false
	}
	before := strings.TrimRight(trimmed[:len(trimmed)-9], " \t\r\n\f")
	if !strings.HasSuffix(before, "!") {
		return trimmed, false
	}
	return strings.TrimSpace(before[:len(before)-1]), true
}
