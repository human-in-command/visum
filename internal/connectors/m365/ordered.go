// A JSON object read and written in its order: the cursors shared with Python say by it what is read first on the next
// pass, and the maps of Go have none.

package m365

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
)

// orderedMap is values by reference, in the order they were set.
type orderedMap[V any] struct {
	refs   []string
	values map[string]V
}

func (o *orderedMap[V]) get(ref string) (V, bool) {
	value, known := o.values[ref]
	return value, known
}

// set keeps the place of a known reference, and puts a new one last.
func (o *orderedMap[V]) set(ref string, value V) {
	if o.values == nil {
		o.values = map[string]V{}
	}
	if _, known := o.values[ref]; !known {
		o.refs = append(o.refs, ref)
	}
	o.values[ref] = value
}

func (o *orderedMap[V]) remove(ref string) {
	left := orderedMap[V]{}
	for _, kept := range o.refs {
		if kept != ref {
			left.set(kept, o.values[kept])
		}
	}
	*o = left
}

func (o *orderedMap[V]) clone() orderedMap[V] {
	out := orderedMap[V]{}
	for _, ref := range o.refs {
		out.set(ref, o.values[ref])
	}
	return out
}

// MarshalJSON writes the object in its order.
func (o *orderedMap[V]) MarshalJSON() ([]byte, error) {
	var out bytes.Buffer
	out.WriteByte('{')
	for i, ref := range o.refs {
		if i > 0 {
			out.WriteByte(',')
		}
		key, keyErr := json.Marshal(ref)
		value, valueErr := json.Marshal(o.values[ref])
		if err := cmp.Or(keyErr, valueErr); err != nil {
			return nil, err
		}
		out.Write(key)
		out.WriteByte(':')
		out.Write(value)
	}
	out.WriteByte('}')
	return out.Bytes(), nil
}

// UnmarshalJSON reads the object in its order. An entry of another shape is left out.
func (o *orderedMap[V]) UnmarshalJSON(data []byte) error {
	*o = orderedMap[V]{}
	decoder := json.NewDecoder(bytes.NewReader(data))
	if start, err := decoder.Token(); err != nil || start != json.Delim('{') {
		return errors.New("the cursor is not an object")
	}
	for decoder.More() {
		key, err := decoder.Token()
		if err != nil {
			return err
		}
		var raw json.RawMessage
		if err := decoder.Decode(&raw); err != nil {
			return err
		}
		var value V
		if ref, isText := key.(string); isText && json.Unmarshal(raw, &value) == nil {
			o.set(ref, value)
		}
	}
	return nil
}

// optional is a text of a cursor, null when it is empty.
func optional(text string) *string {
	if text == "" {
		return nil
	}
	return &text
}
