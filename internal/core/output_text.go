package core

import (
	"regexp"
	"strings"
	"unicode"
)

var terminalSequence = regexp.MustCompile(`(?:\x1b\[|\x{9b})[0-?]*[ -/]*[@-~]` +
	`|(?:\x1b\]|\x{9d})[^\x07\x1b\x{9c}\n]*(?:\x07|\x1b\\|\x{9c})`)

func DisplayText(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Bidi_Control, r) || unicode.IsControl(r) && r != '\n' && r != '\t' {
			return -1
		}
		return r
	}, terminalSequence.ReplaceAllString(s, ""))
}

// Null and empty string print as `-` inside an object; an empty object or list renders "".
// Anything but French reads as English; no trailing newline.
func RenderText(v Value, lang string) string {
	resolved := DefaultLanguage
	if normalized, err := NormalizeLanguage(lang); err == nil && normalized != "" {
		resolved = normalized
	}
	return strings.Join(renderTextLines(v, resolved, 0), "\n")
}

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
				lines = append(lines, pad+DisplayText(field.Key)+sep)
				lines = append(lines, renderTextLines(value, lang, indent+1)...)
			} else {
				lines = append(lines, pad+DisplayText(field.Key)+sep+" "+leafText(value))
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
				lines = append(lines, pad+"- "+DisplayText(valueStr(item)))
			}
		}
		return lines
	case ValueNull, ValueBool, ValueString, ValueInt, ValueFloat:
		return []string{pad + DisplayText(valueStr(v))}
	default:
		return []string{pad + DisplayText(valueStr(v))}
	}
}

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

func leafText(v Value) string {
	if v.Kind == ValueNull || (v.Kind == ValueString && v.Text == "") {
		return "-"
	}
	return DisplayText(valueStr(v))
}
