// Tolerant readers of loosely typed JSON payloads, shared by the adapters whose bridge answers JSON.

// Package wire holds what two connector adapters read the same way from a bridge payload: tolerant JSON fields, a
// strict JSON decoding, plain-text cuts, safe file names, the merge of people, cursor copies and the idempotency key of
// a write. It also normalizes reactions: the names Microsoft 365 used to know and the emoji guardrails, shared by every
// connector. Nothing here knows a provider, makes a call or reads a clock.
package wire

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
)

// FirstField is the first of keys that the object holds with a value: a null and an empty text are skipped.
func FirstField(m map[string]any, keys ...string) any {
	for _, key := range keys {
		v, ok := m[key]
		if !ok || v == nil {
			continue
		}
		if s, isStr := v.(string); isStr && s == "" {
			continue
		}
		return v
	}
	return nil
}

// FirstNonNil is the first value that is not nil.
func FirstNonNil(vals ...any) any {
	for _, v := range vals {
		if v != nil {
			return v
		}
	}
	return nil
}

// MapField is m[key], nil for a nil map.
func MapField(m map[string]any, key string) any {
	if m == nil {
		return nil
	}
	return m[key]
}

// RawString is the text of a value as it is, "" for nil.
func RawString(v any) string {
	if v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	return fmt.Sprint(v)
}

// String is RawString without the spaces around it.
func String(v any) string {
	return strings.TrimSpace(RawString(v))
}

// Bool reads a JSON boolean, a number (non-zero is true) or the texts "true" and "1".
func Bool(v any) bool {
	switch b := v.(type) {
	case bool:
		return b
	case json.Number:
		n, err := b.Int64()
		return err == nil && n != 0
	case float64:
		return b != 0
	case string:
		return strings.EqualFold(strings.TrimSpace(b), "true") || strings.TrimSpace(b) == "1"
	default:
		return false
	}
}

// Int reads a counter; a value outside 32 bits is no usable counter and reads as absent.
func Int(v any) *int {
	n := Int64(v)
	if n == nil {
		return nil
	}
	wide := *n // one plain value, so that the bound check and the conversion are seen to be about the same number
	if wide < math.MinInt32 || wide > math.MaxInt32 {
		return nil
	}
	val := int(wide)
	return &val
}

// Int64 reads an integer field, nil when the value is not one.
func Int64(v any) *int64 {
	switch n := v.(type) {
	case nil, bool:
		return nil
	case json.Number:
		if parsed, err := n.Int64(); err == nil {
			return &parsed
		}
		return nil
	case float64:
		parsed := int64(n)
		return &parsed
	case int64:
		return &n
	case int:
		parsed := int64(n)
		return &parsed
	case string:
		parsed, err := strconv.ParseInt(strings.TrimSpace(n), 10, 64)
		if err != nil {
			return nil
		}
		return &parsed
	default:
		return nil
	}
}

// IsZeroOrEmpty says that a value is absent, empty or a zero.
func IsZeroOrEmpty(v any) bool {
	if v == nil || v == "" {
		return true
	}
	if n := Int64(v); n != nil && *n == 0 {
		return true
	}
	return false
}

// DecodeJSON decodes one JSON value, numbers kept as json.Number. Anything after the value makes it unreadable.
func DecodeJSON(body []byte) (any, bool) {
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	var out any
	if err := dec.Decode(&out); err != nil {
		return nil, false
	}
	var trailing any
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		return nil, false
	}
	return out, true
}

// ToObjects keeps the objects of a decoded list.
func ToObjects(items []any) []map[string]any {
	out := make([]map[string]any, 0, len(items))
	for _, item := range items {
		if m, ok := item.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}
