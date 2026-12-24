package core

import "strings"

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
	return valueStr(v)
}
