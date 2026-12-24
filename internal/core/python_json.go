// The stored contexts are written this way, so a context rewritten here reads as one written by Python.

package core

import (
	"fmt"
	"strings"
)

func PythonJSON(v Value) (string, error) {
	var out strings.Builder
	if err := writePythonJSON(&out, v); err != nil {
		return "", err
	}
	return out.String(), nil
}

func writePythonJSON(out *strings.Builder, v Value) error {
	switch v.Kind {
	case ValueString:
		writePythonString(out, v.Text)
	case ValueList:
		out.WriteByte('[')
		for i, item := range v.List {
			if i > 0 {
				out.WriteString(", ")
			}
			if err := writePythonJSON(out, item); err != nil {
				return err
			}
		}
		out.WriteByte(']')
	case ValueObject:
		out.WriteByte('{')
		for i, field := range v.Object.Fields() {
			if i > 0 {
				out.WriteString(", ")
			}
			writePythonString(out, field.Key)
			out.WriteString(": ")
			if err := writePythonJSON(out, field.Value); err != nil {
				return err
			}
		}
		out.WriteByte('}')
	case ValueNull, ValueBool, ValueInt, ValueFloat:
		raw, err := v.MarshalJSON()
		if err != nil {
			return err
		}
		out.Write(raw)
	default:
		return fmt.Errorf("output value: unknown kind %d", int(v.Kind))
	}
	return nil
}

func writePythonString(out *strings.Builder, text string) {
	out.WriteByte('"')
	for _, r := range text {
		switch {
		case r == '"':
			out.WriteString(`\"`)
		case r == '\\':
			out.WriteString(`\\`)
		case r == '\n':
			out.WriteString(`\n`)
		case r == '\r':
			out.WriteString(`\r`)
		case r == '\t':
			out.WriteString(`\t`)
		case r == '\b':
			out.WriteString(`\b`)
		case r == '\f':
			out.WriteString(`\f`)
		case r < 0x20:
			fmt.Fprintf(out, `\u%04x`, r)
		default:
			out.WriteRune(r)
		}
	}
	out.WriteByte('"')
}
