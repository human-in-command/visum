package core

import (
	"errors"
	"math"
	"strings"
	"testing"
)

type testStringer struct{ text string }

func (s testStringer) String() string { return s.text }

type testFallbackStruct struct{ N int }

func TestFormatMessageEdgeCases(t *testing.T) {
	cases := []struct {
		name     string
		template string
		prog     string
		params   []Param
		want     string
	}{
		{"empty template", "", "visum", []Param{StringParam("a", "1")}, ""},
		{"no params and no prog", "plain text", "visum", nil, "plain text"},
		{"escaped braces with prog", "{{prog}} {prog}", "visum", nil, "{prog} visum"},
		{"prog override", "run {prog}", "visum", []Param{StringParam("prog", "assistant")}, "run assistant"},
		{"duplicate key first wins", "{k} {k}", "visum", []Param{StringParam("k", "first"), StringParam("k", "second")}, "first first"},
		{"repr conversion", "{k!r}", "visum", []Param{StringParam("k", "a\tb")}, `'a\tb'`},
		{"str conversion", "{k!s}", "visum", []Param{StringParam("k", "a\tb")}, "a\tb"},
		{"unclosed brace", "hello {name", "visum", []Param{StringParam("name", "x")}, "hello {name"},
		{"lone closing brace", "hello }world", "visum", []Param{StringParam("name", "x")}, "hello }world"},
		{"escaped closing brace", "a}}b {x}", "visum", []Param{StringParam("x", "1")}, "a}b 1"},
		{"missing key", "hello {missing}", "visum", []Param{StringParam("x", "1")}, "hello {missing}"},
		{"empty field name", "hello {}", "visum", []Param{StringParam("x", "1")}, "hello {}"},
		{"dotted field name", "hello {a.b}", "visum", []Param{StringParam("a", "1")}, "hello {a.b}"},
		{"indexed field name", "hello {a[0]}", "visum", []Param{StringParam("a", "1")}, "hello {a[0]}"},
		{"format specifier rejected", "hello {x:03d}", "visum", []Param{IntParam("x", 3)}, "hello {x:03d}"},
	}
	for _, tc := range cases {
		if got := formatMessage(tc.template, tc.prog, tc.params); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestParseFieldVariants(t *testing.T) {
	cases := []struct {
		field    string
		wantName string
		wantConv string
		wantOK   bool
	}{
		{"item", "item", "", true},
		{"item!r", "item", "r", true},
		{"item!s", "item", "s", true},
		{"item!a", "", "", false},
		{"item:10s", "", "", false},
		{"item:d!r", "", "", false},
		{"item!r:10", "", "", false},
	}
	for _, tc := range cases {
		name, conv, ok := parseField(tc.field)
		if name != tc.wantName || conv != tc.wantConv || ok != tc.wantOK {
			t.Errorf("parseField(%q) = (%q, %q, %t), want (%q, %q, %t)",
				tc.field, name, conv, ok, tc.wantName, tc.wantConv, tc.wantOK)
		}
	}
}

func TestPythonStrTypes(t *testing.T) {
	cases := []struct {
		name string
		val  any
		want string
	}{
		{"nil", nil, "None"},
		{"string", "abc", "abc"},
		{"true", true, "True"},
		{"false", false, "False"},
		{"value string", StringValue("hi"), "hi"},
		{"error", errors.New("boom"), "boom"},
		{"stringer", testStringer{text: "str-val"}, "str-val"},
		{"int", 42, "42"},
	}
	for _, tc := range cases {
		if got := pythonStr(tc.val); got != tc.want {
			t.Errorf("%s: pythonStr(%v) = %q, want %q", tc.name, tc.val, got, tc.want)
		}
	}
}

func TestValueStrAndValueReprAllKinds(t *testing.T) {
	obj := NewOrderedObject(
		Field{Key: "z", Value: IntValue(1)},
		Field{Key: "a", Value: StringValue("ok")},
	)
	cases := []struct {
		name     string
		val      Value
		wantStr  string
		wantRepr string
	}{
		{"null", NullValue(), "None", "None"},
		{"bool true", BoolValue(true), "True", "True"},
		{"bool false", BoolValue(false), "False", "False"},
		{"string", StringValue("hello"), "hello", "'hello'"},
		{"int", IntValue(-7), "-7", "-7"},
		{"float", FloatValue(1.5), "1.5", "1.5"},
		{"list", ListValue([]Value{IntValue(1), StringValue("x")}), "[1, 'x']", "[1, 'x']"},
		{"object ordered", ObjectValue(obj), "{'z': 1, 'a': 'ok'}", "{'z': 1, 'a': 'ok'}"},
		{"unknown kind", Value{Kind: ValueKind(99)}, "None", "None"},
	}
	for _, tc := range cases {
		if got := valueStr(tc.val); got != tc.wantStr {
			t.Errorf("%s: valueStr = %q, want %q", tc.name, got, tc.wantStr)
		}
		if got := valueRepr(tc.val); got != tc.wantRepr {
			t.Errorf("%s: valueRepr = %q, want %q", tc.name, got, tc.wantRepr)
		}
	}
}

func TestReprAnyExtraKinds(t *testing.T) {
	if got := reprAny(uint16(12), true); got != "12" {
		t.Errorf("uint16: got %q, want 12", got)
	}
	if got := reprAny([2]byte{'a', 'b'}, true); got != "b'ab'" {
		t.Errorf("byte array: got %q, want b'ab'", got)
	}
	if got := reprAny(map[string]int{"b": 2, "a": 1}, true); got != "{'a': 1, 'b': 2}" {
		t.Errorf("sorted map: got %q, want {'a': 1, 'b': 2}", got)
	}
	if got := reprAny(testFallbackStruct{N: 3}, true); !strings.Contains(got, "testFallbackStruct{N:3}") {
		t.Errorf("struct quoted: got %q", got)
	}
	if got := reprAny(testFallbackStruct{N: 3}, false); got != "{3}" {
		t.Errorf("struct unquoted: got %q, want {3}", got)
	}
}

func TestPythonStringReprEscapes(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"a\\b\nc\rd\te", `'a\\b\nc\rd\te'`},
		{"\x01", `'\x01'`},
		{"\u0085", `'\x85'`},
		{"\u2028", `'\u2028'`},
		{"\U000e0001", `'\U000e0001'`},
		{"it's \"both\"", `'it\'s "both"'`},
		{"it's", `"it's"`},
	}
	for _, tc := range cases {
		if got := pythonStringRepr(tc.in); got != tc.want {
			t.Errorf("pythonStringRepr(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestPythonFloatStringSpecialAndSci(t *testing.T) {
	cases := []struct {
		in   float64
		want string
	}{
		{math.NaN(), "nan"},
		{math.Inf(1), "inf"},
		{math.Inf(-1), "-inf"},
		{0, "0.0"},
		{math.Copysign(0, -1), "-0.0"},
		{1e-5, "1e-05"},
		{-2.5e16, "-2.5e+16"},
		{42, "42.0"},
		{0.001, "0.001"},
	}
	for _, tc := range cases {
		if got := pythonFloatString(tc.in); got != tc.want {
			t.Errorf("pythonFloatString(%v) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
