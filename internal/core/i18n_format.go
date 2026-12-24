// Message formatting and Python value rendering, the part of `assistant/i18n.py` that fills a template
// (`{key}`, `{key!r}`) and renders a value the Python way (`str` and `repr`). Pure: a template and its
// named params in, a string out; a value the formatter cannot render as Python does is returned as the
// template unchanged, exactly where Python's `format` raises and `_formater` gives up.

package core

import (
	"fmt"
	"math"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

// Param is one named value of a message template, the kwargs of the Python call sites.
type Param struct {
	Key   string
	Value any
}

// StringParam is a string Param.
func StringParam(key, value string) Param { return Param{Key: key, Value: value} }

// IntParam is an integer Param.
func IntParam(key string, value int64) Param { return Param{Key: key, Value: value} }

// Format fills a message template (`i18n._formater`): `{key}` is the plain rendering of the param, `{key!r}`
// its Python `repr`, `{key!s}` the plain rendering again; `{{` and `}}` are literal braces. When the
// template holds `{prog}` and no prog param was given, Prog fills it. On any failure Python can raise
// (missing param, positional or attributed field, format spec, bad conversion, lone brace) the template is
// returned unchanged: the catalogues use only simple `{key}` and `{key!r}` fields, and those are supported.
func (tr *Translator) Format(template string, params ...Param) string {
	return formatMessage(template, tr.progOrDefault(), tr.namedParams(params))
}

func formatMessage(template, prog string, params []Param) string {
	if template == "" {
		return ""
	}
	values := make(map[string]any, len(params)+1)
	for _, p := range params {
		if _, taken := values[p.Key]; !taken {
			values[p.Key] = p.Value
		}
	}
	if strings.Contains(template, "{prog}") {
		if _, taken := values["prog"]; !taken {
			values["prog"] = prog
		}
	}
	if len(values) == 0 {
		return template
	}
	var b strings.Builder
	b.Grow(len(template))
	for i := 0; i < len(template); {
		switch template[i] {
		case '{':
			if i+1 < len(template) && template[i+1] == '{' {
				b.WriteByte('{')
				i += 2
				continue
			}
			end := strings.IndexByte(template[i+1:], '}')
			if end < 0 {
				return template
			}
			field := template[i+1 : i+1+end]
			name, conversion, valid := parseField(field)
			if !valid || name == "" || strings.ContainsAny(name, ".[") {
				return template
			}
			value, ok := values[name]
			if !ok {
				return template
			}
			if conversion == "r" {
				b.WriteString(PythonRepr(value))
			} else {
				b.WriteString(pythonStr(value))
			}
			i += end + 2
		case '}':
			if i+1 < len(template) && template[i+1] == '}' {
				b.WriteByte('}')
				i += 2
				continue
			}
			return template
		default:
			b.WriteByte(template[i])
			i++
		}
	}
	return b.String()
}

// parseField splits a template field into name and conversion ("", "r" or "s"). A format spec, an empty
// conversion after `!`, or any other conversion is invalid here.
func parseField(field string) (name, conversion string, valid bool) {
	bang := strings.Index(field, "!")
	colon := strings.Index(field, ":")
	if colon >= 0 && (bang < 0 || colon < bang) {
		return "", "", false
	}
	if bang < 0 {
		return field, "", true
	}
	conversion = field[bang+1:]
	if conversion != "r" && conversion != "s" {
		return "", "", false
	}
	return field[:bang], conversion, true
}

// pythonStr is the plain rendering of a value in a template (Python `str`): strings as written, `True` /
// `False`, `None`, numbers as Python prints them, an error as its message.
func pythonStr(v any) string {
	switch x := v.(type) {
	case nil:
		return "None"
	case string:
		return x
	case bool:
		if x {
			return "True"
		}
		return "False"
	case Value:
		return valueStr(x)
	case error:
		return x.Error()
	case fmt.Stringer:
		return x.String()
	}
	return reprAny(v, false)
}

// PythonRepr is the Python `repr` of a value: strings quoted (single quotes, or double when the value holds
// a single quote and no double), `True` / `False`, `None`, numbers as Python prints them, lists and objects
// in Python syntax. It is what `{key!r}` renders, and what Python call sites passed as `repr(...)` values
// need to be rendered by a plain `{key}`. A Go value with no Python counterpart renders in Go syntax.
func PythonRepr(v any) string {
	switch x := v.(type) {
	case nil:
		return "None"
	case string:
		return pythonStringRepr(x)
	case bool:
		if x {
			return "True"
		}
		return "False"
	case Value:
		return valueRepr(x)
	case []byte:
		return "b" + pythonStringRepr(string(x))
	case error:
		return pythonStringRepr(x.Error())
	}
	return reprAny(v, true)
}

// reprAny renders the remaining Go values; when quoted is false it is the plain rendering (a list is its
// repr in Python too, maps have no plain form beyond repr). Map keys are sorted by their plain rendering so
// the result is deterministic, where Python keeps insertion order. The dispatch is a tagless switch: every
// other kind (channels, functions, pointers, structs) takes the fallback.
func reprAny(v any, quoted bool) string {
	rv := reflect.ValueOf(v)
	kind := rv.Kind()
	switch kind { //nolint:exhaustive // unhandled reflect kinds use default
	case reflect.String:
		if quoted {
			return pythonStringRepr(rv.String())
		}
		return rv.String()
	case reflect.Bool:
		if rv.Bool() {
			return "True"
		}
		return "False"
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return strconv.FormatInt(rv.Int(), 10)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return strconv.FormatUint(rv.Uint(), 10)
	case reflect.Float32, reflect.Float64:
		return pythonFloatString(rv.Float())
	case reflect.Slice, reflect.Array:
		if rv.Type().Elem().Kind() == reflect.Uint8 {
			octets := make([]byte, rv.Len())
			for i := range octets {
				octets[i] = byte(rv.Index(i).Uint())
			}
			return "b" + pythonStringRepr(string(octets))
		}
		parts := make([]string, rv.Len())
		for i := range parts {
			parts[i] = PythonRepr(rv.Index(i).Interface())
		}
		return "[" + strings.Join(parts, ", ") + "]"
	case reflect.Map:
		keys := rv.MapKeys()
		sort.Slice(keys, func(a, b int) bool {
			return pythonStr(keys[a].Interface()) < pythonStr(keys[b].Interface())
		})
		parts := make([]string, len(keys))
		for i, key := range keys {
			parts[i] = PythonRepr(key.Interface()) + ": " + PythonRepr(rv.MapIndex(key).Interface())
		}
		return "{" + strings.Join(parts, ", ") + "}"
	default:
		if quoted {
			return fmt.Sprintf("%#v", v)
		}
		return fmt.Sprint(v)
	}
}

// valueStr and valueRepr render a core Value as Python renders the matching data.
func valueStr(v Value) string {
	if v.Kind == ValueString {
		return v.Text
	}
	return valueRepr(v)
}

func valueRepr(v Value) string {
	switch v.Kind {
	case ValueNull:
		return "None"
	case ValueBool:
		if v.Bool {
			return "True"
		}
		return "False"
	case ValueString:
		return pythonStringRepr(v.Text)
	case ValueInt:
		return strconv.FormatInt(v.Int, 10)
	case ValueFloat:
		return pythonFloatString(v.Float)
	case ValueList:
		parts := make([]string, len(v.List))
		for i, item := range v.List {
			parts[i] = valueRepr(item)
		}
		return "[" + strings.Join(parts, ", ") + "]"
	case ValueObject:
		parts := make([]string, v.Object.Len())
		for i, field := range v.Object.Fields() {
			parts[i] = pythonStringRepr(field.Key) + ": " + valueRepr(field.Value)
		}
		return "{" + strings.Join(parts, ", ") + "}"
	default:
		return "None"
	}
}

// pythonStringRepr is Python `repr` of a string: the quote is single unless the value holds a single quote
// and no double; backslash, the quote, and line breaks are escaped, non-printable runes are `\x`/`\u`/`\U`.
func pythonStringRepr(s string) string {
	quote := byte('\'')
	if strings.Contains(s, "'") && !strings.Contains(s, "\"") {
		quote = '"'
	}
	var b strings.Builder
	b.Grow(len(s) + 2)
	b.WriteByte(quote)
	for _, r := range s {
		switch {
		case r == '\\':
			b.WriteString(`\\`)
		case byte(r) == quote && r < 128:
			b.WriteString(`\` + string(r))
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\r':
			b.WriteString(`\r`)
		case r == '\t':
			b.WriteString(`\t`)
		case unicode.IsPrint(r):
			b.WriteRune(r)
		case r < 0x100:
			_, _ = fmt.Fprintf(&b, `\x%02x`, r)
		case r < 0x10000:
			_, _ = fmt.Fprintf(&b, `\u%04x`, r)
		default:
			_, _ = fmt.Fprintf(&b, `\U%08x`, r)
		}
	}
	b.WriteByte(quote)
	return b.String()
}

// pythonFloatString is Python `repr` of a float: the shortest digits that round-trip, fixed notation with a
// trailing `.0` for integral values, scientific notation (`1e+16`, `1e-05`) outside [1e-4, 1e16). The digits
// come from Go's shortest scientific form, which names the same digits; the notation choice follows Python.
func pythonFloatString(f float64) string {
	if math.IsNaN(f) {
		return "nan"
	}
	if math.IsInf(f, 1) {
		return "inf"
	}
	if math.IsInf(f, -1) {
		return "-inf"
	}
	if f == 0 {
		if math.Signbit(f) {
			return "-0.0"
		}
		return "0.0"
	}
	sign := ""
	if f < 0 {
		sign = "-"
		f = -f
	}
	sci := strconv.FormatFloat(f, 'e', -1, 64) // d[.ddd]e±XX, shortest digits
	mantissa, expText, _ := strings.Cut(sci, "e")
	exp, err := strconv.Atoi(expText)
	if err != nil {
		return sci // cannot happen: FormatFloat scientific always carries an exponent
	}
	digits := strings.ReplaceAll(mantissa, ".", "")
	if exp < -4 || exp >= 16 {
		out := digits[:1]
		if len(digits) > 1 {
			out += "." + digits[1:]
		}
		expSign := "+"
		if exp < 0 {
			expSign = "-"
			exp = -exp
		}
		return fmt.Sprintf("%s%se%s%02d", sign, out, expSign, exp)
	}
	switch {
	case exp >= len(digits)-1:
		return sign + digits + strings.Repeat("0", exp-(len(digits)-1)) + ".0"
	case exp >= 0:
		return sign + digits[:exp+1] + "." + digits[exp+1:]
	default:
		return sign + "0." + strings.Repeat("0", -exp-1) + digits
	}
}
