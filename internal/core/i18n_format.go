// Renders messages as Python does. On a failure Python would raise, the template comes back unchanged.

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

type Param struct {
	Key   string
	Value any
}

func StringParam(key, value string) Param { return Param{Key: key, Value: value} }

func IntParam(key string, value int64) Param { return Param{Key: key, Value: value} }

func (tr *Translator) Format(template string, params ...Param) string {
	return formatMessage(template, tr.progOrDefault(), tr.namedParams(params))
}

func formatMessage(template, prog string, params []Param) string {
	if template == "" {
		return ""
	}
	values := messageParamValues(template, prog, params)
	if len(values) == 0 {
		return template
	}
	var b strings.Builder
	b.Grow(len(template))
	for i := 0; i < len(template); {
		switch template[i] {
		case '{':
			next, ok := writeOpenBrace(&b, template, i, values)
			if !ok {
				return template
			}
			i = next
		case '}':
			if i+1 >= len(template) || template[i+1] != '}' {
				return template
			}
			b.WriteByte('}')
			i += 2
		default:
			b.WriteByte(template[i])
			i++
		}
	}
	return b.String()
}

func messageParamValues(template, prog string, params []Param) map[string]any {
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
	return values
}

func writeOpenBrace(b *strings.Builder, template string, i int, values map[string]any) (int, bool) {
	if i+1 < len(template) && template[i+1] == '{' {
		b.WriteByte('{')
		return i + 2, true
	}
	end := strings.IndexByte(template[i+1:], '}')
	if end < 0 {
		return 0, false
	}
	name, conversion, valid := parseField(template[i+1 : i+1+end])
	if !valid || name == "" || strings.ContainsAny(name, ".[") {
		return 0, false
	}
	value, ok := values[name]
	if !ok {
		return 0, false
	}
	if conversion == "r" {
		b.WriteString(PythonRepr(value))
	} else {
		b.WriteString(pythonStr(value))
	}
	return i + end + 2, true
}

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
	sci := strconv.FormatFloat(f, 'e', -1, 64)
	mantissa, expText, _ := strings.Cut(sci, "e")
	exp, err := strconv.Atoi(expText)
	if err != nil {
		return sci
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
