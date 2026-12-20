// The output boundary of the core, ported from `assistant/sortie.py` and the envelope code of
// `assistant/cli.py`: internal names (French keys, enumeration values, command words) become the English
// names of the public surface at the moment the answer is written, in JSON and in text alike. Data is carried
// by Value and OrderedObject, never by an untyped map: key order is deterministic, and numbers keep their
// kind (an int prints `12`, a float prints `12.0`, as Python prints them). Nothing here writes anywhere:
// rendering returns a string, and the entry point prints it.

package core

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// maxInt64 is the largest int64, for refusing a uint64 that does not fit an Int value.
const maxInt64 int64 = 9223372036854775807

// ValueKind is the kind of a Value: the JSON shapes the output can carry, with numbers split by kind.
type ValueKind int

const (
	ValueNull ValueKind = iota
	ValueBool
	ValueString
	ValueInt
	ValueFloat
	ValueList
	ValueObject
)

// String names the kind in English, for diagnostics.
func (kind ValueKind) String() string {
	switch kind {
	case ValueNull:
		return "null"
	case ValueBool:
		return "bool"
	case ValueString:
		return "string"
	case ValueInt:
		return "int"
	case ValueFloat:
		return "float"
	case ValueList:
		return "list"
	case ValueObject:
		return "object"
	default:
		return "unknown"
	}
}

// Value is one output datum, in a named type: a null, a bool, a string, an int, a float, a list or an
// object. The zero value is a null. Only the fields of its kind are read. Use the constructors
// (StringValue, IntValue, ...), which deep-copy list and object arguments.
type Value struct {
	Kind   ValueKind
	Bool   bool
	Text   string
	Int    int64
	Float  float64
	List   []Value
	Object OrderedObject
}

// NullValue is a null datum.
func NullValue() Value { return Value{Kind: ValueNull} }

// BoolValue is a bool datum.
func BoolValue(b bool) Value { return Value{Kind: ValueBool, Bool: b} }

// StringValue is a string datum.
func StringValue(s string) Value { return Value{Kind: ValueString, Text: s} }

// IntValue is an integer datum; it prints as an integer, never as a float.
func IntValue(i int64) Value { return Value{Kind: ValueInt, Int: i} }

// FloatValue is a float datum; it prints as Python prints floats (`12.0`, not `12`).
func FloatValue(f float64) Value { return Value{Kind: ValueFloat, Float: f} }

// ListValue is a list datum; the items are deep-copied.
func ListValue(items []Value) Value {
	out := make([]Value, len(items))
	for i, item := range items {
		out[i] = item.Clone()
	}
	return Value{Kind: ValueList, List: out}
}

// ObjectValue is an object datum; the object is deep-copied.
func ObjectValue(obj OrderedObject) Value {
	return Value{Kind: ValueObject, Object: obj.Clone()}
}

// Clone is a deep copy: changing the copy's lists and objects changes nothing in the original.
func (v Value) Clone() Value {
	switch v.Kind {
	case ValueNull, ValueBool, ValueString, ValueInt, ValueFloat:
		return v
	case ValueList:
		return ListValue(v.List)
	case ValueObject:
		return ObjectValue(v.Object)
	default:
		return v
	}
}

// Equal reports whether two values are the same datum, kind included (`12` is not `12.0`).
func (v Value) Equal(other Value) bool {
	if v.Kind != other.Kind {
		return false
	}
	switch v.Kind {
	case ValueBool:
		return v.Bool == other.Bool
	case ValueString:
		return v.Text == other.Text
	case ValueInt:
		return v.Int == other.Int
	case ValueFloat:
		return v.Float == other.Float
	case ValueList:
		if len(v.List) != len(other.List) {
			return false
		}
		for i := range v.List {
			if !v.List[i].Equal(other.List[i]) {
				return false
			}
		}
		return true
	case ValueObject:
		return v.Object.Equal(other.Object)
	case ValueNull:
		return true
	default:
		return true
	}
}

// ValueOf converts a plain Go datum to a Value: nil, bool, string, the integer and float kinds, []Value,
// []any, []string, []int64 and OrderedObject. A uint64 past the int64 range, and any other type, is refused;
// decoded JSON goes through UnmarshalJSON instead, which keeps key order and number kinds.
func ValueOf(v any) (Value, error) {
	switch x := v.(type) {
	case nil:
		return NullValue(), nil
	case Value:
		return x.Clone(), nil
	case OrderedObject:
		return ObjectValue(x), nil
	case string:
		return StringValue(x), nil
	case bool:
		return BoolValue(x), nil
	case int:
		return IntValue(int64(x)), nil
	case int8:
		return IntValue(int64(x)), nil
	case int16:
		return IntValue(int64(x)), nil
	case int32:
		return IntValue(int64(x)), nil
	case int64:
		return IntValue(x), nil
	case uint:
		return uintToIntValue(uint64(x))
	case uint8:
		return uintToIntValue(uint64(x))
	case uint16:
		return uintToIntValue(uint64(x))
	case uint32:
		return uintToIntValue(uint64(x))
	case uint64:
		return uintToIntValue(x)
	case float32:
		return FloatValue(float64(x)), nil
	case float64:
		return FloatValue(x), nil
	case []Value:
		return ListValue(x), nil
	case []string:
		items := make([]Value, len(x))
		for i, s := range x {
			items[i] = StringValue(s)
		}
		return ListValue(items), nil
	case []int64:
		items := make([]Value, len(x))
		for i, n := range x {
			items[i] = IntValue(n)
		}
		return ListValue(items), nil
	case []any:
		items := make([]Value, len(x))
		for i, item := range x {
			converted, err := ValueOf(item)
			if err != nil {
				return Value{}, err
			}
			items[i] = converted
		}
		return ListValue(items), nil
	default:
		return Value{}, fmt.Errorf("output value: unsupported type %T", v)
	}
}

func uintToIntValue(n uint64) (Value, error) {
	if n > uint64(maxInt64) {
		return Value{}, fmt.Errorf("output value: %d does not fit an int", n)
	}
	return IntValue(int64(n)), nil
}

// Field is one key-value pair of an OrderedObject.
type Field struct {
	Key   string
	Value Value
}

// OrderedObject is a JSON object with a deterministic key order: the order of its first insertion, as a
// Python dict keeps. Setting a key that is already there replaces its value in place, as dict assignment
// does. The zero value is an empty object.
type OrderedObject struct {
	fields []Field
}

// NewOrderedObject builds an object from fields, in the given order; a repeated key keeps its first
// position and its last value.
func NewOrderedObject(fields ...Field) OrderedObject {
	obj := OrderedObject{}
	for _, field := range fields {
		obj.Set(field.Key, field.Value)
	}
	return obj
}

// Len is the number of fields.
func (obj OrderedObject) Len() int { return len(obj.fields) }

// Get is the value of a key, and whether it is there.
func (obj OrderedObject) Get(key string) (Value, bool) {
	for _, field := range obj.fields {
		if field.Key == key {
			return field.Value.Clone(), true
		}
	}
	return Value{}, false
}

// Keys are the field keys, in order.
func (obj OrderedObject) Keys() []string {
	keys := make([]string, len(obj.fields))
	for i, field := range obj.fields {
		keys[i] = field.Key
	}
	return keys
}

// Fields are deep copies of the fields, in order.
func (obj OrderedObject) Fields() []Field {
	out := make([]Field, len(obj.fields))
	for i, field := range obj.fields {
		out[i] = Field{Key: field.Key, Value: field.Value.Clone()}
	}
	return out
}

// Set declares a key (appended at the end) or replaces its value in place. The value is deep-copied.
func (obj *OrderedObject) Set(key string, value Value) {
	for i := range obj.fields {
		if obj.fields[i].Key == key {
			obj.fields[i].Value = value.Clone()
			return
		}
	}
	obj.fields = append(obj.fields, Field{Key: key, Value: value.Clone()})
}

// Delete removes a key, as a dict's `pop(key, None)` does.
func (obj *OrderedObject) Delete(key string) {
	for i := range obj.fields {
		if obj.fields[i].Key == key {
			obj.fields = append(obj.fields[:i], obj.fields[i+1:]...)
			return
		}
	}
}

// Clone is a deep copy.
func (obj OrderedObject) Clone() OrderedObject {
	out := OrderedObject{fields: make([]Field, len(obj.fields))}
	for i, field := range obj.fields {
		out.fields[i] = Field{Key: field.Key, Value: field.Value.Clone()}
	}
	return out
}

// Equal reports whether two objects carry the same fields with the same values, in the same order.
func (obj OrderedObject) Equal(other OrderedObject) bool {
	if len(obj.fields) != len(other.fields) {
		return false
	}
	for i := range obj.fields {
		if obj.fields[i].Key != other.fields[i].Key || !obj.fields[i].Value.Equal(other.fields[i].Value) {
			return false
		}
	}
	return true
}

// marshalStringNoEscape encodes a JSON string leaving `<`, `>` and `&` as written, as Python's
// `ensure_ascii=False` leaves them (Go's default HTML escaping would rewrite them).
func marshalStringNoEscape(s string) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(s); err != nil {
		return nil, fmt.Errorf("output JSON string: %w", err)
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

// MarshalJSON is the object as compact JSON, keys in order.
func (obj OrderedObject) MarshalJSON() ([]byte, error) {
	var buf bytes.Buffer
	buf.WriteByte('{')
	for i, field := range obj.fields {
		if i > 0 {
			buf.WriteByte(',')
		}
		key, err := marshalStringNoEscape(field.Key)
		if err != nil {
			return nil, err
		}
		buf.Write(key)
		buf.WriteByte(':')
		raw, err := field.Value.MarshalJSON()
		if err != nil {
			return nil, err
		}
		buf.Write(raw)
	}
	buf.WriteByte('}')
	return buf.Bytes(), nil
}

// UnmarshalJSON reads a JSON object, keeping the key order of the document. A repeated key keeps its
// first position and its last value.
func (obj *OrderedObject) UnmarshalJSON(data []byte) error {
	value, err := decodeValue(data)
	if err != nil {
		return err
	}
	if value.Kind != ValueObject {
		return fmt.Errorf("output object: a %s is not an object", value.Kind)
	}
	*obj = value.Object.Clone()
	return nil
}

// MarshalJSON is the value as compact JSON. Floats print as Python prints them, ints as ints; a NaN or
// infinite float is refused, as encoding/json refuses it.
func (v Value) MarshalJSON() ([]byte, error) {
	switch v.Kind {
	case ValueNull:
		return []byte("null"), nil
	case ValueBool:
		return strconv.AppendBool(nil, v.Bool), nil
	case ValueString:
		return marshalStringNoEscape(v.Text)
	case ValueInt:
		return strconv.AppendInt(nil, v.Int, 10), nil
	case ValueFloat:
		text := pythonFloatString(v.Float)
		if text == "nan" || text == "inf" || text == "-inf" {
			return nil, fmt.Errorf("output JSON: unsupported float value %s", text)
		}
		return []byte(text), nil
	case ValueList:
		var buf bytes.Buffer
		buf.WriteByte('[')
		for i, item := range v.List {
			if i > 0 {
				buf.WriteByte(',')
			}
			raw, err := item.MarshalJSON()
			if err != nil {
				return nil, err
			}
			buf.Write(raw)
		}
		buf.WriteByte(']')
		return buf.Bytes(), nil
	case ValueObject:
		return v.Object.MarshalJSON()
	default:
		return nil, fmt.Errorf("output value: unknown kind %d", int(v.Kind))
	}
}

// UnmarshalJSON reads any JSON value, keeping object key order and number kinds: a JSON integer is an Int,
// a JSON fraction a Float.
func (v *Value) UnmarshalJSON(data []byte) error {
	decoded, err := decodeValue(data)
	if err != nil {
		return err
	}
	*v = decoded
	return nil
}

// decodeValue reads one whole JSON document to a Value, refusing anything after it.
func decodeValue(data []byte) (Value, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	value, err := decodeFromDecoder(dec)
	if err != nil {
		return Value{}, err
	}
	if _, err := dec.Token(); err != io.EOF {
		if err == nil {
			return Value{}, fmt.Errorf("output JSON: data after the end of the document")
		}
		return Value{}, fmt.Errorf("output JSON: %w", err)
	}
	return value, nil
}

func decodeFromDecoder(dec *json.Decoder) (Value, error) {
	token, err := dec.Token()
	if err != nil {
		return Value{}, fmt.Errorf("output JSON: %w", err)
	}
	switch t := token.(type) {
	case json.Delim:
		switch t {
		case '{':
			obj := NewOrderedObject()
			for dec.More() {
				keyToken, err := dec.Token()
				if err != nil {
					return Value{}, fmt.Errorf("output JSON: %w", err)
				}
				key, ok := keyToken.(string)
				if !ok {
					return Value{}, fmt.Errorf("output JSON: object key %v is not a string", keyToken)
				}
				fieldValue, err := decodeFromDecoder(dec)
				if err != nil {
					return Value{}, err
				}
				obj.Set(key, fieldValue)
			}
			if _, err := dec.Token(); err != nil {
				return Value{}, fmt.Errorf("output JSON: %w", err)
			}
			return ObjectValue(obj), nil
		case '[':
			var items []Value
			for dec.More() {
				item, err := decodeFromDecoder(dec)
				if err != nil {
					return Value{}, err
				}
				items = append(items, item)
			}
			if _, err := dec.Token(); err != nil {
				return Value{}, fmt.Errorf("output JSON: %w", err)
			}
			return ListValue(items), nil
		case '}', ']':
			fallthrough
		default:
			return Value{}, fmt.Errorf("output JSON: unexpected delimiter %q", string(t))
		}
	case string:
		return StringValue(t), nil
	case bool:
		return BoolValue(t), nil
	case nil:
		return NullValue(), nil
	case json.Number:
		if i, err := t.Int64(); err == nil {
			return IntValue(i), nil
		}
		f, err := t.Float64()
		if err != nil {
			return Value{}, fmt.Errorf("output JSON: number %q: %w", t.String(), err)
		}
		return FloatValue(f), nil
	case float64:
		return FloatValue(t), nil
	default:
		return Value{}, fmt.Errorf("output JSON: unexpected token %T", token)
	}
}

// EncodeJSON renders a value as JSON: HTML characters left as written (SetEscapeHTML(false)), non-ASCII as
// written, and when indented, one space per level, as Python's `json.dumps(..., indent=1)` does. No
// trailing newline.
func EncodeJSON(v Value, indented bool) (string, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if indented {
		enc.SetIndent("", " ")
	}
	if err := enc.Encode(v); err != nil {
		return "", fmt.Errorf("output JSON: %w", err)
	}
	return strings.TrimSuffix(buf.String(), "\n"), nil
}
