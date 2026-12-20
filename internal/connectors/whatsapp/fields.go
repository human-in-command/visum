// Tolerant readers of the loosely typed JSON fields of a GOWA payload (text, boolean, integer, first present key).

package whatsapp

import (
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
)

func firstField(m map[string]any, keys ...string) any {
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

func firstNonNil(vals ...any) any {
	for _, v := range vals {
		if v != nil {
			return v
		}
	}
	return nil
}

func mapField(m map[string]any, key string) any {
	if m == nil {
		return nil
	}
	return m[key]
}

func rawStringField(v any) string {
	if v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	return fmt.Sprint(v)
}

func stringField(v any) string {
	return strings.TrimSpace(rawStringField(v))
}

func boolField(v any) bool {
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

// intField reads a pagination counter; a value outside 32 bits is no usable counter and reads as absent.
func intField(v any) *int {
	n := int64Field(v)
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

func int64Field(v any) *int64 {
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

func isZeroOrEmpty(v any) bool {
	if v == nil || v == "" {
		return true
	}
	if n := int64Field(v); n != nil && *n == 0 {
		return true
	}
	return false
}
