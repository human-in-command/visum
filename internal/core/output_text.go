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
		if unicode.In(r, unicode.Bidi_Control, unicode.Zl, unicode.Zp) || unicode.IsControl(r) && r != '\n' && r != '\t' {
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
		return renderObjectLines(v.Object, lang, sep, indent)
	case ValueList:
		return renderListLines(v.List, lang, indent)
	case ValueNull, ValueBool, ValueString, ValueInt, ValueFloat:
		return renderScalarLines(v, pad)
	default:
		return renderScalarLines(v, pad)
	}
}

func renderObjectLines(object OrderedObject, lang, sep string, indent int) []string {
	pad := strings.Repeat("  ", indent)
	var lines []string
	for _, field := range object.Fields() {
		header := pad + keyText(field.Key) + sep
		value := field.Value
		if isBlockValue(value) {
			lines = append(lines, header)
			lines = append(lines, renderTextLines(value, lang, indent+1)...)
		} else if text := leafText(value); strings.Contains(text, "\n") {
			lines = append(lines, header)
			lines = append(lines, barredLines(pad+"  ", text)...)
		} else {
			lines = append(lines, header+" "+text)
		}
	}
	return lines
}

func renderListLines(items []Value, lang string, indent int) []string {
	pad := strings.Repeat("  ", indent)
	var lines []string
	for _, item := range items {
		if item.Kind == ValueObject || item.Kind == ValueList {
			lines = append(lines, pad+"-")
			lines = append(lines, renderTextLines(item, lang, indent+1)...)
		} else if text := DisplayText(valueStr(item)); strings.Contains(text, "\n") {
			block := barredLines(pad+"  ", text)
			block[0] = pad + "- " + strings.TrimPrefix(block[0], pad+"  ")
			lines = append(lines, block...)
		} else {
			lines = append(lines, pad+"- "+text)
		}
	}
	return lines
}

func renderScalarLines(v Value, pad string) []string {
	return []string{pad + strings.ReplaceAll(DisplayText(valueStr(v)), "\n", "\n"+pad)}
}

func barredLines(pad, text string) []string {
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		if line == "" {
			lines[i] = pad + "|"
		} else {
			lines[i] = pad + "| " + line
		}
	}
	return lines
}

func keyText(key string) string {
	return strings.NewReplacer("\n", "", "\t", "").Replace(DisplayText(key))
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
