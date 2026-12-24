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

func FirstNonNil(vals ...any) any {
	for _, v := range vals {
		if v != nil {
			return v
		}
	}
	return nil
}

func MapField(m map[string]any, key string) any {
	if m == nil {
		return nil
	}
	return m[key]
}

// "" for nil.
func RawString(v any) string {
	if v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	return fmt.Sprint(v)
}

func String(v any) string {
	return strings.TrimSpace(RawString(v))
}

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

func IsZeroOrEmpty(v any) bool {
	if v == nil || v == "" {
		return true
	}
	if n := Int64(v); n != nil && *n == 0 {
		return true
	}
	return false
}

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

func ToObjects(items []any) []map[string]any {
	out := make([]map[string]any, 0, len(items))
	for _, item := range items {
		if m, ok := item.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}
