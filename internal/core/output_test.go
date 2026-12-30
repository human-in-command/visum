package core

import (
	"math"
	"reflect"
	"strings"
	"testing"
	"time"
)

func encodeValue(t *testing.T, v Value, indented bool) string {
	t.Helper()
	out, err := EncodeJSON(v, indented)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	return out
}

func getField(t *testing.T, obj OrderedObject, key string) Value {
	t.Helper()
	value, ok := obj.Get(key)
	if !ok {
		t.Fatalf("object %v has no key %q", obj.Keys(), key)
	}
	return value
}

func TestOrderedObjectOrderAndReplacement(t *testing.T) {
	obj := NewOrderedObject(
		Field{Key: "b", Value: IntValue(1)},
		Field{Key: "a", Value: IntValue(2)},
		Field{Key: "b", Value: IntValue(3)},
	)
	if got := obj.Keys(); !reflect.DeepEqual(got, []string{"b", "a"}) {
		t.Fatalf("keys: got %v, want [b a] (first position kept)", got)
	}
	if got := getField(t, obj, "b"); !got.Equal(IntValue(3)) {
		t.Errorf("a repeated key keeps its last value: got %v", got)
	}
	obj.Set("a", IntValue(9))
	obj.Set("c", IntValue(4))
	if got := obj.Keys(); !reflect.DeepEqual(got, []string{"b", "a", "c"}) {
		t.Errorf("setting an existing key replaces in place, a new one appends: got %v", got)
	}
	if _, ok := obj.Get("missing"); ok {
		t.Error("a missing key answers present")
	}
	if got := encodeValue(t, ObjectValue(obj), false); got != `{"b":3,"a":9,"c":4}` {
		t.Errorf("rendered: got %s", got)
	}
	again := obj.Clone()
	if !again.Equal(obj) {
		t.Error("a clone is not equal to its original")
	}
	if got := encodeValue(t, ObjectValue(again), false); got != `{"b":3,"a":9,"c":4}` {
		t.Errorf("rendered clone: got %s", got)
	}
}

func TestValueCopiesAreDeep(t *testing.T) {
	items := []Value{IntValue(1)}
	list := ListValue(items)
	items[0] = IntValue(9)
	if list.List[0].Int != 1 {
		t.Errorf("ListValue aliases its argument: got %d, want 1", list.List[0].Int)
	}
	obj := NewOrderedObject(Field{Key: "items", Value: list})
	value := ObjectValue(obj)
	obj.Set("items", ListValue([]Value{IntValue(7)}))
	if got := getField(t, value.Object, "items"); got.List[0].Int != 1 {
		t.Errorf("ObjectValue aliases its argument: got %d, want 1", got.List[0].Int)
	}
	clone := value.Clone()
	clone.Object.Set("items", ListValue([]Value{IntValue(5)}))
	if got := getField(t, value.Object, "items"); got.List[0].Int != 1 {
		t.Errorf("a clone shares its lists with the original: got %d, want 1", got.List[0].Int)
	}
}

func TestNumberKindsPrintAsPythonPrintsThem(t *testing.T) {
	for _, c := range []struct {
		value Value
		want  string
	}{
		{IntValue(12), "12"},
		{FloatValue(12), "12.0"},
		{IntValue(-3), "-3"},
		{FloatValue(1.5), "1.5"},
		{FloatValue(1e16), "1e+16"},
		{BoolValue(true), "true"},
		{BoolValue(false), "false"},
		{NullValue(), "null"},
		{Value{}, "null"},
		{StringValue("x"), `"x"`},
		{ListValue([]Value{IntValue(1), FloatValue(12), StringValue("x")}), `[1,12.0,"x"]`},
	} {
		if got := encodeValue(t, c.value, false); got != c.want {
			t.Errorf("kind %s: got %s, want %s", c.value.Kind, got, c.want)
		}
	}
	if IntValue(12).Equal(FloatValue(12)) {
		t.Error("12 and 12.0 are equal: kinds are not exact")
	}
	for _, bad := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
		if _, err := EncodeJSON(FloatValue(bad), false); err == nil {
			t.Errorf("the float %v encodes", bad)
		}
	}
}

func TestJSONLeavesHTMLCharactersAsWritten(t *testing.T) {
	value := ObjectValue(NewOrderedObject(
		Field{Key: "a<b", Value: StringValue("x&y>z \"quoted\"")},
		Field{Key: "accent", Value: StringValue("café")}, //nolint:misspell // French catalogue word in a fixture
	))
	got := encodeValue(t, value, false)
	want := `{"a<b":"x&y>z \"quoted\"","accent":"café"}` //nolint:misspell // French internal catalogue key
	if got != want {
		t.Errorf("got %s, want %s (no HTML escaping, non-ASCII as written)", got, want)
	}
}

func TestJSONIndentationIsOneSpace(t *testing.T) {
	value := ObjectValue(NewOrderedObject(
		Field{Key: "ok", Value: BoolValue(true)},
		Field{Key: "data", Value: ObjectValue(NewOrderedObject(Field{Key: "x", Value: IntValue(1)}))},
		Field{Key: "empty_list", Value: ListValue(nil)},
		Field{Key: "empty_object", Value: ObjectValue(NewOrderedObject())},
	))
	want := "{\n" +
		" \"ok\": true,\n" +
		" \"data\": {\n" +
		"  \"x\": 1\n" +
		" },\n" +
		" \"empty_list\": [],\n" +
		" \"empty_object\": {}\n" +
		"}"
	if got := encodeValue(t, value, true); got != want {
		t.Errorf("indented:\n got %s\nwant %s", got, want)
	}
	if got := encodeValue(t, StringValue("x"), true); got != `"x"` {
		t.Errorf("a scalar with indentation: got %s, want \"x\" with no added newline", got)
	}
}

func TestJSONDecodeKeepsOrderAndNumberKinds(t *testing.T) {
	var value Value
	if err := value.UnmarshalJSON([]byte(`{"b":12,"a":12.0,"c":[1,"x",null,true],"b":99}`)); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if value.Kind != ValueObject {
		t.Fatalf("kind: got %s, want object", value.Kind)
	}
	if got := value.Object.Keys(); !reflect.DeepEqual(got, []string{"b", "a", "c"}) {
		t.Errorf("key order: got %v, want [b a c]", got)
	}
	if got := getField(t, value.Object, "b"); got.Kind != ValueInt || got.Int != 99 {
		t.Errorf("b: got kind %s value %d, want the last int 99 in the first position", got.Kind, got.Int)
	}
	if got := getField(t, value.Object, "a"); got.Kind != ValueFloat || got.Float != 12 {
		t.Errorf("a: got kind %s value %v, want a float 12", got.Kind, got.Float)
	}
	if got := encodeValue(t, value, false); got != `{"b":99,"a":12.0,"c":[1,"x",null,true]}` {
		t.Errorf("round trip: got %s", got)
	}
	var obj OrderedObject
	if err := obj.UnmarshalJSON([]byte(`{"x":1}`)); err != nil || obj.Len() != 1 {
		t.Errorf("object decode: len %d, error %v", obj.Len(), err)
	}
	if err := obj.UnmarshalJSON([]byte(`[1]`)); err == nil {
		t.Error("a list unmarshals as an object")
	}
	for _, bad := range []string{`{} {}`, `{`, `{"x":}`, ``} {
		var v Value
		if err := v.UnmarshalJSON([]byte(bad)); err == nil {
			t.Errorf("document %q decodes", bad)
		}
	}
}

func TestValueOfConvertsPlainData(t *testing.T) {
	for _, c := range []struct {
		in   any
		want Value
	}{
		{nil, NullValue()},
		{"x", StringValue("x")},
		{true, BoolValue(true)},
		{3, IntValue(3)},
		{int64(-4), IntValue(-4)},
		{uint32(5), IntValue(5)},
		{1.5, FloatValue(1.5)},
		{float32(2), FloatValue(2)},
		{[]string{"a"}, ListValue([]Value{StringValue("a")})},
		{[]any{1, "x"}, ListValue([]Value{IntValue(1), StringValue("x")})},
	} {
		got, err := ValueOf(c.in)
		if err != nil || !got.Equal(c.want) {
			t.Errorf("ValueOf(%#v): got %v, %v; want %+v", c.in, got, err, c.want)
		}
	}
	if _, err := ValueOf(^uint64(0)); err == nil {
		t.Error("a uint64 past the int64 range converts")
	}
	if _, err := ValueOf(struct{ X int }{X: 1}); err == nil {
		t.Error("a struct converts")
	}
}

func TestTranslateKeysEnumsAndCollisions(t *testing.T) {
	tr := mustTranslator(t, "en")
	input := ObjectValue(NewOrderedObject(
		Field{Key: "etat", Value: StringValue("nouveau")},                                                            //nolint:misspell // French internal catalogue key
		Field{Key: "actif", Value: IntValue(1)},                                                                      //nolint:misspell // French internal catalogue key
		Field{Key: "actifs", Value: IntValue(2)},                                                                     //nolint:misspell // French internal catalogue key
		Field{Key: "champ_libre", Value: StringValue("nouveau")},                                                     //nolint:misspell // French internal catalogue key
		Field{Key: "inner", Value: ObjectValue(NewOrderedObject(Field{Key: "etat", Value: StringValue("nouveau")}))}, //nolint:misspell // French internal catalogue key
		Field{Key: "items", Value: ListValue([]Value{
			ObjectValue(NewOrderedObject(Field{Key: "etat", Value: StringValue("nouveau")})), //nolint:misspell // French internal catalogue key
		})},
	))
	out := Translate(input, tr)
	if out.Kind != ValueObject {
		t.Fatalf("translated kind: got %s", out.Kind)
	}
	wantKeys := []string{"state", "active", "actifs", "champ_libre", "inner", "items"}
	if got := out.Object.Keys(); !reflect.DeepEqual(got, wantKeys) {
		t.Fatalf("translated keys: got %v, want %v", got, wantKeys)
	}
	if got := getField(t, out.Object, "state"); !got.Equal(StringValue("new")) {
		t.Errorf("an enumeration value: got %+v, want new", got)
	}
	if got := getField(t, out.Object, "active"); !got.Equal(IntValue(1)) {
		t.Errorf("the first of two keys taking one English name: got %+v, want 1", got)
	}
	if got := getField(t, out.Object, "actifs"); !got.Equal(IntValue(2)) { //nolint:misspell // French internal catalogue key
		t.Errorf("the colliding second key: got %+v, want 2 under its internal name", got)
	}
	if got := getField(t, out.Object, "champ_libre"); !got.Equal(StringValue("nouveau")) { //nolint:misspell // French internal catalogue key
		t.Errorf("free text under a plain key: got %+v, want it unchanged", got)
	}
	if inner := getField(t, out.Object, "inner").Object; !getField(t, inner, "state").Equal(StringValue("new")) {
		t.Error("a nested object is not translated")
	}
	items := getField(t, out.Object, "items").List
	if len(items) != 1 || !getField(t, items[0].Object, "state").Equal(StringValue("new")) {
		t.Error("an object in a list is not translated")
	}
	if got := getField(t, input.Object, "etat"); !got.Equal(StringValue("nouveau")) { //nolint:misspell // French internal catalogue key
		t.Error("translation changed its input")
	}
}

func TestTranslateEnumListsAndExoticCollisions(t *testing.T) {
	tr := mustTranslator(t, "en")
	out := Translate(ObjectValue(NewOrderedObject(
		Field{Key: "code", Value: ListValue([]Value{
			StringValue("preflight_expire"), StringValue("unlisted_code"), IntValue(3), //nolint:misspell // French internal catalogue key
		})},
		Field{Key: "etat", Value: IntValue(3)}, //nolint:misspell // French internal catalogue key
	)), tr)
	codes := getField(t, out.Object, "code").List
	want := []Value{StringValue("preflight_expired"), StringValue("unlisted_code"), IntValue(3)}
	if len(codes) != len(want) {
		t.Fatalf("codes: got %d values, want %d", len(codes), len(want))
	}
	for i := range want {
		if !codes[i].Equal(want[i]) {
			t.Errorf("code %d: got %+v, want %+v", i, codes[i], want[i])
		}
	}
	if got := getField(t, out.Object, "state"); !got.Equal(IntValue(3)) {
		t.Errorf("a number under an enumeration key: got %+v, want 3", got)
	}
	exotic := Translate(ObjectValue(NewOrderedObject(
		Field{Key: "actif", Value: IntValue(1)}, //nolint:misspell // French internal catalogue key
		Field{Key: "active", Value: IntValue(2)},
	)), tr)
	if got := exotic.Object.Keys(); !reflect.DeepEqual(got, []string{"active"}) {
		t.Fatalf("the exotic collision: keys %v, want [active]", got)
	}
	if got := getField(t, exotic.Object, "active"); !got.Equal(IntValue(2)) {
		t.Errorf("the exotic collision: got %+v, want the later value 2 in place", got)
	}
	plain := Translate(inputForNilTranslator(), nil)
	if !plain.Equal(inputForNilTranslator()) {
		t.Error("a nil translator changes a value")
	}
	if got := Translate(StringValue("nouveau"), tr); !got.Equal(StringValue("nouveau")) { //nolint:misspell // French internal catalogue key
		t.Errorf("a bare scalar: got %+v, want it unchanged (no enumeration key)", got)
	}
}

func inputForNilTranslator() Value {
	return ObjectValue(NewOrderedObject(Field{Key: "etat", Value: StringValue("nouveau")})) //nolint:misspell // French internal catalogue key
}

func TestCommandName(t *testing.T) {
	tr := mustTranslator(t, "en")
	for in, want := range map[string]string{
		"etat":               "state", //nolint:misspell // French internal catalogue key
		"envoyer":            "send",  //nolint:misspell // French internal catalogue key
		"preflight ouvrir":   "preflight open",
		"  etat   envoyer ":  "state send", //nolint:misspell // French internal catalogue key
		"":                   "",
		"inconnu":            "inconnu", //nolint:misspell // French internal catalogue key
		"cle-client reveil":  "client-key wake",
		"reveil voir":        "wakeup show",
		"cle-client abonner": "client-key subscribe",
	} {
		if got := CommandName(in, tr); got != want {
			t.Errorf("command %q: got %q, want %q", in, got, want)
		}
	}
	if got := CommandName("etat", nil); got != "etat" { //nolint:misspell // French internal catalogue key
		t.Errorf("a nil translator: got %q, want the name as written (whitespace collapsed)", got)
	}
}

func TestSuccessEnvelope(t *testing.T) {
	tr := mustTranslator(t, "en")
	utc, err := LoadLocation("UTC")
	if err != nil {
		t.Fatalf("load UTC: %v", err)
	}
	now := time.Date(2026, time.January, 15, 12, 0, 0, 0, time.UTC)
	data := ObjectValue(NewOrderedObject(Field{Key: "x", Value: IntValue(1)}))
	env := SuccessEnvelope("etat", data, []string{"careful"}, now, utc, tr) //nolint:misspell // French internal catalogue key
	want := `{"ok":true,"command":"state","local_time":"2026-01-15T12:00+00:00","data":{"x":1},"warnings":["careful"]}`
	if got := encodeValue(t, ObjectValue(env), false); got != want {
		t.Errorf("success envelope:\n got %s\nwant %s", got, want)
	}
	paris := parisZone(t)
	env = SuccessEnvelope("etat", NullValue(), nil, now, paris, tr) //nolint:misspell // French internal catalogue key
	if got := getField(t, env, "local_time"); !got.Equal(StringValue("2026-01-15T13:00+01:00")) {
		t.Errorf("local_time in Paris winter: got %+v", got)
	}
	if got := getField(t, env, "warnings"); got.Kind != ValueList || len(got.List) != 0 {
		t.Errorf("no warnings: got %+v, want an empty list", got)
	}
	indented := encodeValue(t, ObjectValue(env), true)
	if !strings.HasPrefix(indented, "{\n \"ok\": true,\n \"command\": \"state\",") {
		t.Errorf("indented success envelope opens:\n%s", indented)
	}
}

func TestRefusalEnvelopeTranslatesTheRule(t *testing.T) {
	tr := mustTranslator(t, "en")
	utc, _ := LoadLocation("UTC")
	now := time.Date(2026, time.January, 15, 12, 0, 0, 0, time.UTC)
	refusals := []Refusal{
		{Code: "proposition_non_validee", RuleFirst: true, Rule: "proposition", Reason: "not decided"}, //nolint:misspell // French internal catalogue key
		{Code: CodeApprovalMissing, Rule: "parole", Reason: "no approval"},
		{Code: "mode_jamais", Rule: "a sentence", Reason: "never"}, //nolint:misspell // French internal catalogue key
	}
	env := RefusalEnvelope("envoyer", refusals, now, utc, tr) //nolint:misspell // French internal catalogue key
	want := `{"ok":false,"command":"send","local_time":"2026-01-15T12:00+00:00",` +
		`"refusal":{"code":"proposal_not_validated","rule":"proposal","reason":"not decided"},` +
		`"refusals":[{"code":"proposal_not_validated","rule":"proposal","reason":"not decided"},` +
		`{"code":"approval_missing","reason":"no approval","rule":"approval"},` +
		`{"code":"mode_never","reason":"never","rule":"a sentence"}]}`
	if got := encodeValue(t, ObjectValue(env), false); got != want {
		t.Errorf("refusal envelope:\n got %s\nwant %s", got, want)
	}
}

func TestRefusalEnvelope(t *testing.T) {
	tr := mustTranslator(t, "en")
	utc, _ := LoadLocation("UTC")
	now := time.Date(2026, time.January, 15, 12, 0, 0, 0, time.UTC)
	refusals := []Refusal{
		{Code: "preflight_expire", Reason: "expired", Rule: "pre-flight"}, //nolint:misspell // French internal catalogue key
		{Code: "mode_jamais", Reason: "never"},                            //nolint:misspell // French internal catalogue key
	}
	env := RefusalEnvelope("envoyer", refusals, now, utc, tr) //nolint:misspell // French internal catalogue key
	want := `{"ok":false,"command":"send","local_time":"2026-01-15T12:00+00:00",` +
		`"refusal":{"code":"preflight_expired","reason":"expired","rule":"pre-flight"},` +
		`"refusals":[{"code":"preflight_expired","reason":"expired","rule":"pre-flight"},{"code":"mode_never","reason":"never","rule":null}]}`
	if got := encodeValue(t, ObjectValue(env), false); got != want {
		t.Errorf("refusal envelope:\n got %s\nwant %s", got, want)
	}
	empty := RefusalEnvelope("envoyer", nil, now, utc, tr) //nolint:misspell // French internal catalogue key
	if got := getField(t, empty, "refusal"); got.Kind != ValueNull {
		t.Errorf("no refusal: got kind %s, want null", got.Kind)
	}
	if got := getField(t, empty, "refusals"); got.Kind != ValueList || len(got.List) != 0 {
		t.Errorf("no refusals: got %+v, want an empty list", got)
	}
	approval := RefusalEnvelope("envoyer", []Refusal{{Code: "parole_absente", Reason: "missing", Rule: "parole"}}, now, utc, tr) //nolint:misspell // French internal catalogue keys
	if got := getField(t, getField(t, approval, "refusal").Object, "rule"); !got.Equal(StringValue("approval")) {
		t.Errorf("approval rule: got %+v, want approval", got)
	}
}

func TestFailureEnvelopeRefusalOrderAndErrorBlock(t *testing.T) {
	tr := mustTranslator(t, "en")
	utc, _ := LoadLocation("UTC")
	now := time.Date(2026, time.January, 15, 12, 0, 0, 0, time.UTC)
	failure := NewRefusals(
		Refusal{Code: "preflight_expire", Reason: "expired", Rule: "pre-flight", Fix: ptr("do this")}, //nolint:misspell // French internal catalogue key
		Refusal{Code: "mode_jamais", Reason: "never", Rule: "matrix"},                                 //nolint:misspell // French internal catalogue key
	)
	env := FailureEnvelope("envoyer", failure, now, utc, tr) //nolint:misspell // French internal catalogue key
	wantKeys := []string{"ok", "command", "local_time", "error", "refusal", "refusals"}
	if got := env.Keys(); !reflect.DeepEqual(got, wantKeys) {
		t.Fatalf("failure envelope keys: got %v, want %v (error after local_time)", got, wantKeys)
	}
	wantError := `{"code":"preflight_expired","exit":6,"family":"conflict",` +
		`"message":"The pre-flight expired (20 minutes).","reason":"expired","fix":"do this"}`
	if got := encodeValue(t, getField(t, env, "error"), false); got != wantError {
		t.Errorf("error block:\n got %s\nwant %s", got, wantError)
	}
	if got := encodeValue(t, getField(t, env, "refusal"), false); strings.Contains(got, "do this") {
		t.Errorf("the fix leaks into a refusal: %s", got)
	}
}

func TestFailureEnvelopeOtherFailures(t *testing.T) {
	tr := mustTranslator(t, "en")
	utc, _ := LoadLocation("UTC")
	now := time.Date(2026, time.January, 15, 12, 0, 0, 0, time.UTC)
	env := FailureEnvelope("envoyer", &AppError{Code: "preflight_introuvable", Reason: "PF-9 not found"}, now, utc, tr) //nolint:misspell // French internal catalogue key
	want := `{"ok":false,"command":"send","error":{"code":"preflight_not_found","exit":5,"family":"not_found",` +
		`"message":"No such pre-flight.","reason":"PF-9 not found","fix":"` + "`visum preflight list`" + `"}}`
	if got := encodeValue(t, ObjectValue(env), false); got != want {
		t.Errorf("app failure envelope (no local_time):\n got %s\nwant %s", got, want)
	}
	env = FailureEnvelope("envoyer", &AppError{Code: "limite_debit", Reason: "HTTP 429", RetryAfter: ptr(12.0)}, now, utc, tr) //nolint:misspell // French internal catalogue key
	if got := encodeValue(t, ObjectValue(env), false); !strings.Contains(got, `"retry_after":12.0`) {
		t.Errorf("retry_after: got %s, want 12.0", got)
	}
	env = FailureEnvelope("envoyer", &AppError{Code: "contenu_bloque:literal_escape", Reason: "blocked"}, now, utc, tr) //nolint:misspell // French internal catalogue key
	errObj := getField(t, env, "error").Object
	if got := getField(t, errObj, "subcode"); !got.Equal(StringValue("literal_escape")) {
		t.Errorf("subcode: got %+v", got)
	}
	env = FailureEnvelope("envoyer", nil, now, utc, tr) //nolint:misspell // French internal catalogue key
	if got := env.Keys(); !reflect.DeepEqual(got, []string{"ok", "command", "error"}) {
		t.Errorf("nil failure keys: got %v", got)
	}
	if got := getField(t, getField(t, env, "error").Object, "code"); !got.Equal(StringValue("usage")) {
		t.Errorf("nil failure code: got %+v, want usage", got)
	}
}

func TestTranslateEnvelopeCommandValue(t *testing.T) {
	tr := mustTranslator(t, "en")
	out := TranslateEnvelope(ObjectValue(NewOrderedObject(
		Field{Key: "commande", Value: StringValue("etat envoyer")}, //nolint:misspell // French internal catalogue key
	)), tr)
	if got := getField(t, out.Object, "command"); !got.Equal(StringValue("state send")) {
		t.Errorf("translated command value: got %+v", got)
	}
	if _, ok := out.Object.Get("commande"); ok { //nolint:misspell // French internal catalogue key
		t.Error("the internal key survives translation")
	}
	if got := TranslateEnvelope(StringValue("etat"), tr); !got.Equal(StringValue("etat")) { //nolint:misspell // French internal catalogue key
		t.Errorf("a bare value: got %+v", got)
	}
}

func TestRenderTextEnglish(t *testing.T) {
	value := ObjectValue(NewOrderedObject(
		Field{Key: "name", Value: StringValue("visum")},
		Field{Key: "count", Value: IntValue(0)},
		Field{Key: "enabled", Value: BoolValue(true)},
		Field{Key: "missing", Value: NullValue()},
		Field{Key: "empty", Value: StringValue("")},
		Field{Key: "ratio", Value: FloatValue(12)},
		Field{Key: "nested", Value: ObjectValue(NewOrderedObject(
			Field{Key: "inner", Value: StringValue("x")},
			Field{Key: "deep", Value: ObjectValue(NewOrderedObject(Field{Key: "leaf", Value: IntValue(1)}))},
		))},
		Field{Key: "tags", Value: ListValue([]Value{StringValue("a"), IntValue(2)})},
		Field{Key: "items", Value: ListValue([]Value{
			ObjectValue(NewOrderedObject(Field{Key: "a", Value: IntValue(1)})),
			ObjectValue(NewOrderedObject(Field{Key: "b", Value: IntValue(2)})),
		})},
		Field{Key: "empty_list", Value: ListValue(nil)},
		Field{Key: "empty_object", Value: ObjectValue(NewOrderedObject())},
	))
	want := strings.Join([]string{
		"name: visum",
		"count: 0",
		"enabled: True",
		"missing: -",
		"empty: -",
		"ratio: 12.0",
		"nested:",
		"  inner: x",
		"  deep:",
		"    leaf: 1",
		"tags:",
		"  - a",
		"  - 2",
		"items:",
		"  -",
		"    a: 1",
		"  -",
		"    b: 2",
		"empty_list: []",
		"empty_object: {}",
	}, "\n")
	if got := RenderText(value, "en"); got != want {
		t.Errorf("english rendering:\n got:\n%s\nwant:\n%s", got, want)
	}
}

func TestRenderTextFrenchAndEdges(t *testing.T) {
	value := ObjectValue(NewOrderedObject(
		Field{Key: "nom", Value: StringValue("visum")}, //nolint:misspell // French internal catalogue key
		Field{Key: "missing", Value: NullValue()},
		Field{Key: "nested", Value: ObjectValue(NewOrderedObject(Field{Key: "inner", Value: StringValue("x")}))},
	))
	want := "nom : visum\nmissing : -\nnested :\n  inner : x"
	if got := RenderText(value, "fr"); got != want {
		t.Errorf("french rendering:\n got %q\nwant %q", got, want)
	}
	if got := RenderText(value, "fr_FR.UTF-8"); !strings.Contains(got, "nom :") { //nolint:misspell // French internal catalogue key
		t.Errorf("a POSIX fr code: got %q", got)
	}
	if got := RenderText(value, "de"); !strings.Contains(got, "nom:") { //nolint:misspell // French internal catalogue key
		t.Errorf("an unknown code: got %q, want the English separator", got)
	}
	list := ListValue([]Value{NullValue(), StringValue(""), BoolValue(false)})
	if got := RenderText(list, "en"); got != "- None\n- \n- False" {
		t.Errorf("a list of scalars: got %q", got)
	}
	nested := ListValue([]Value{ListValue([]Value{IntValue(1), IntValue(2)})})
	if got := RenderText(nested, "en"); got != "-\n  - 1\n  - 2" {
		t.Errorf("a nested list: got %q", got)
	}
	for _, c := range []struct {
		in   Value
		want string
	}{
		{StringValue("hello"), "hello"},
		{IntValue(3), "3"},
		{NullValue(), "None"},
		{BoolValue(true), "True"},
		{ObjectValue(NewOrderedObject()), ""},
		{ListValue(nil), ""},
	} {
		if got := RenderText(c.in, "en"); got != c.want {
			t.Errorf("rendering %s: got %q, want %q", c.in.Kind, got, c.want)
		}
	}
	withEmpty := ListValue([]Value{ObjectValue(NewOrderedObject()), StringValue("x")})
	if got := RenderText(withEmpty, "en"); got != "-\n- x" {
		t.Errorf("an empty object in a list: got %q", got)
	}
}

func TestRenderTextDropsTerminalControls(t *testing.T) {
	for name, c := range map[string]struct{ in, want string }{
		"colours":          {"\x1b[1;31mred\x1b[0m", "red"},
		"screen erase":     {"a\x1b[2J\x1b[Hb", "ab"},
		"osc link":         {"\x1b]8;;https://example.com\x1b\\shown\x1b]8;;\x07", "shown"},
		"unterminated osc": {"\x1b]0;kept", "]0;kept"},
		"carriage return":  {"real\rfake", "realfake"},
		"c1 sequence":      {"a\u009b2Jb", "ab"},
		"c0 and delete":    {"a\x00\x08\x0b\x1f\x7f\u0085b", "ab"},
		"bidi controls":    {"a\u061c\u200e\u200f\u202a\u202b\u202c\u202d\u202e\u2066\u2067\u2068\u2069b", "ab"},
		"tab":              {"a\tb", "a\tb"},
	} {
		value := ObjectValue(NewOrderedObject(Field{Key: "k\x1b[2J", Value: StringValue(c.in)}))
		if got := RenderText(value, "en"); got != "k: "+c.want {
			t.Errorf("%s: %q", name, got)
		}
	}
	if got := RenderText(ListValue([]Value{StringValue("\x1b[31mx\r")}), "en"); got != "- x" {
		t.Errorf("list item: %q", got)
	}
}

func TestRenderTextLeavesJSONIntact(t *testing.T) {
	value := StringValue("\x1b[31mx\r\u009b")
	before := encodeValue(t, value, false)
	RenderText(value, "en")
	if after := encodeValue(t, value, false); after != before || !strings.Contains(after, `\u001b[31mx\r`) {
		t.Errorf("json changed: %q then %q", before, after)
	}
}

func TestDecodeFromDecoderNestedAndEdges(t *testing.T) {
	var v Value
	raw := `{"z":{"second":1,"first":2.5},"a":[[1,true],[false,null]],"big":9223372036854775808}`
	if err := v.UnmarshalJSON([]byte(raw)); err != nil {
		t.Fatalf("decode nested: %v", err)
	}
	if got := v.Object.Keys(); !reflect.DeepEqual(got, []string{"z", "a", "big"}) {
		t.Fatalf("top key order: %v", got)
	}
	inner := getField(t, v.Object, "z").Object
	if got := inner.Keys(); !reflect.DeepEqual(got, []string{"second", "first"}) {
		t.Fatalf("nested key order: %v", got)
	}
	if f := getField(t, inner, "first"); f.Kind != ValueFloat || f.Float != 2.5 {
		t.Fatalf("nested float: %+v", f)
	}
	if b := getField(t, v.Object, "big"); b.Kind != ValueFloat {
		t.Fatalf("overflow int should decode as float, got %s", b.Kind)
	}
	arr := getField(t, v.Object, "a").List
	if len(arr) != 2 || len(arr[0].List) != 2 || !arr[1].List[1].Equal(NullValue()) {
		t.Fatalf("unexpected nested array: %+v", arr)
	}
	for _, bad := range []string{`}`, `]`, `[1,`, `{"k":1`, `{1:2}`} {
		var badVal Value
		if err := badVal.UnmarshalJSON([]byte(bad)); err == nil {
			t.Errorf("expected error for malformed JSON %q", bad)
		}
	}
}
