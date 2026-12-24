package main

import (
	"encoding/json"
	"fmt"
	"strconv"

	"github.com/human-in-command/visum/internal/core"
)

// nil gives "".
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

// Zero when absent or not an integer.
func cmdMustInt(row map[string]any, key string) int64 {
	v, _ := row[key].(int64)
	return v
}

func strPtr(s string) *string { return &s }

// "" when absent or not a string.
func cmdRowString(row map[string]any, key string) string {
	v, _ := row[key].(string)
	return v
}

// Anything but a string, a number, a boolean or null falls back to its text.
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
