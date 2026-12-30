// Numbers keep their kind (an int prints 12, a float 12.0), and key order is deterministic.

package core

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
)

const maxInt64 int64 = 9223372036854775807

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

// The zero value is a null.
type Value struct {
	Kind   ValueKind
	Bool   bool
	Text   string
	Int    int64
	Float  float64
	List   []Value
	Object OrderedObject
}

func NullValue() Value { return Value{Kind: ValueNull} }

func BoolValue(b bool) Value { return Value{Kind: ValueBool, Bool: b} }

func StringValue(s string) Value { return Value{Kind: ValueString, Text: s} }

// IntValue is an integer datum; it prints as an integer, never as a float.
func IntValue(i int64) Value { return Value{Kind: ValueInt, Int: i} }

// FloatValue is a float datum; it prints as Python prints floats (`12.0`, not `12`).
func FloatValue(f float64) Value { return Value{Kind: ValueFloat, Float: f} }

func ListValue(items []Value) Value {
	out := make([]Value, len(items))
	for i, item := range items {
		out[i] = item.Clone()
	}
	return Value{Kind: ValueList, List: out}
}

func ObjectValue(obj OrderedObject) Value {
	return Value{Kind: ValueObject, Object: obj.Clone()}
}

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

type Field struct {
	Key   string
	Value Value
}

// The zero value is an empty object.
type OrderedObject struct {
	fields []Field
}

func NewOrderedObject(fields ...Field) OrderedObject {
	obj := OrderedObject{}
	for _, field := range fields {
		obj.Set(field.Key, field.Value)
	}
	return obj
}

func (obj OrderedObject) Len() int { return len(obj.fields) }

func (obj OrderedObject) Get(key string) (Value, bool) {
	for _, field := range obj.fields {
		if field.Key == key {
			return field.Value.Clone(), true
		}
	}
	return Value{}, false
}

func (obj OrderedObject) Keys() []string {
	keys := make([]string, len(obj.fields))
	for i, field := range obj.fields {
		keys[i] = field.Key
	}
	return keys
}

func (obj OrderedObject) Fields() []Field {
	out := make([]Field, len(obj.fields))
	for i, field := range obj.fields {
		out[i] = Field{Key: field.Key, Value: field.Value.Clone()}
	}
	return out
}

func (obj *OrderedObject) Set(key string, value Value) {
	for i := range obj.fields {
		if obj.fields[i].Key == key {
			obj.fields[i].Value = value.Clone()
			return
		}
	}
	obj.fields = append(obj.fields, Field{Key: key, Value: value.Clone()})
}

func (obj *OrderedObject) Delete(key string) {
	for i := range obj.fields {
		if obj.fields[i].Key == key {
			obj.fields = append(obj.fields[:i], obj.fields[i+1:]...)
			return
		}
	}
}

func (obj OrderedObject) Clone() OrderedObject {
	out := OrderedObject{fields: make([]Field, len(obj.fields))}
	for i, field := range obj.fields {
		out.fields[i] = Field{Key: field.Key, Value: field.Value.Clone()}
	}
	return out
}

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

// Keeps <, > and & as written: Go's default HTML escaping would rewrite them, Python does not.
func marshalStringNoEscape(s string) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(s); err != nil {
		return nil, fmt.Errorf("output JSON string: %w", err)
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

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

func (v *Value) UnmarshalJSON(data []byte) error {
	decoded, err := decodeValue(data)
	if err != nil {
		return err
	}
	*v = decoded
	return nil
}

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
			return decodeOrderedObject(dec)
		case '[':
			return decodeJSONArray(dec)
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
		return decodeJSONNumber(t)
	case float64:
		return FloatValue(t), nil
	default:
		return Value{}, fmt.Errorf("output JSON: unexpected token %T", token)
	}
}

func decodeOrderedObject(dec *json.Decoder) (Value, error) {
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
}

func decodeJSONArray(dec *json.Decoder) (Value, error) {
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
}

func decodeJSONNumber(t json.Number) (Value, error) {
	if i, err := t.Int64(); err == nil {
		return IntValue(i), nil
	}
	f, err := t.Float64()
	if err != nil {
		return Value{}, fmt.Errorf("output JSON: number %q: %w", t.String(), err)
	}
	return FloatValue(f), nil
}

// One space per level when indented, as Python's json.dumps(indent=1); no trailing newline.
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
