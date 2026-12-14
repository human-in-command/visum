// The plain-text rendering of an answer, ported from `rendre_texte` in `assistant/cli.py`: the generic
// screen of a command outside `--json`, keys and lists with no flourish. The separator carries the
// language: `key: value` in English, `key : value` in French. Command-specific screens stay with the
// commands that own them; this is the rendering of data handed to it.

package core

import "strings"

// RenderText renders a value as text lines joined by "\n", with no trailing newline. lang is a language
// code (normalized; anything but French reads as English). Objects print one `key: value` per line,
// nested objects and lists under their key, lists one `- item` per line with a bare `-` over a nested
// block. In an object, null and empty string print `-`; elsewhere Python's plain rendering stands (null
// is `None`, a bool `True`, a number as Python prints it). An empty object or list renders "".
func RenderText(v Value, lang string) string {
	resolved := DefaultLanguage
	if normalized, err := NormalizeLanguage(lang); err == nil && normalized != "" {
		resolved = normalized
	}
	return strings.Join(renderTextLines(v, resolved, 0), "\n")
}

// renderTextLines is the recursive rendering, two spaces of indent per level.
func renderTextLines(v Value, lang string, indent int) []string {
	sep := ":"
	if lang == LangFrench {
		sep = " :"
	}
	pad := strings.Repeat("  ", indent)
	switch v.Kind {
	case ValueObject:
		var lines []string
		for _, field := range v.Object.Fields() {
			value := field.Value
			if isBlockValue(value) {
				lines = append(lines, pad+field.Key+sep)
				lines = append(lines, renderTextLines(value, lang, indent+1)...)
			} else {
				lines = append(lines, pad+field.Key+sep+" "+leafText(value))
			}
		}
		return lines
	case ValueList:
		var lines []string
		for _, item := range v.List {
			if item.Kind == ValueObject || item.Kind == ValueList {
				lines = append(lines, pad+"-")
				lines = append(lines, renderTextLines(item, lang, indent+1)...)
			} else {
				lines = append(lines, pad+"- "+valueStr(item))
			}
		}
		return lines
	case ValueNull, ValueBool, ValueString, ValueInt, ValueFloat:
		return []string{pad + valueStr(v)}
	default:
		return []string{pad + valueStr(v)}
	}
}

// isBlockValue reports whether a value breaks onto following lines under its key: a non-empty object or
// list. An empty one stays on the key line, printing `{}` or `[]` as Python does.
func isBlockValue(v Value) bool {
	switch v.Kind {
	case ValueObject:
		return v.Object.Len() > 0
	case ValueList:
		return len(v.List) > 0
	case ValueNull, ValueBool, ValueString, ValueInt, ValueFloat:
		return false
	default:
		return false
	}
}

// leafText is an object value printed on its key line: `-` for null and empty string, the plain Python
// rendering otherwise (an empty object or list included).
func leafText(v Value) string {
	if v.Kind == ValueNull || (v.Kind == ValueString && v.Text == "") {
		return "-"
	}
	return valueStr(v)
}
