// Small conversions between decoded JSON values, database row maps and output values, shared by
// the native style write commands (issue #445).
package main

import (
	"encoding/json"
	"fmt"
	"strconv"

	"github.com/human-in-command/visum/internal/core"
)

// anyString converts a JSON-decoded any value to a string, the way pythonStr does: strings as-is,
// numbers as their text, booleans as "true"/"false", nil as "".
func anyString(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case json.Number:
		return x.String()
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case int:
		return strconv.Itoa(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case bool:
		if x {
			return "true"
		}
		return "false"
	case nil:
		return ""
	default:
		return fmt.Sprintf("%v", x)
	}
}

// cmdMustInt reads an int64 column from a row map, zero when absent or not an integer.
func cmdMustInt(row map[string]any, key string) int64 {
	v, _ := row[key].(int64)
	return v
}

// strPtr returns a pointer to s.
func strPtr(s string) *string { return &s }

// cmdRowString reads a text column from a row map, empty when absent or not a string.
func cmdRowString(row map[string]any, key string) string {
	v, _ := row[key].(string)
	return v
}

// jsonValueOf renders a decoded JSON value as an output value: strings, numbers, booleans and null;
// anything else falls back to its text.
func jsonValueOf(v any) core.Value {
	switch x := v.(type) {
	case nil:
		return core.NullValue()
	case string:
		return core.StringValue(x)
	case bool:
		return core.BoolValue(x)
	case float64:
		if x == float64(int64(x)) {
			return core.IntValue(int64(x))
		}
		return core.FloatValue(x)
	default:
		return core.StringValue(anyString(v))
	}
}
