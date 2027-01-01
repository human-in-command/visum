package core

import (
	"math"
	"reflect"
	"strings"
	"testing"
)

func mustTranslator(t *testing.T, lang string) *Translator {
	t.Helper()
	tr, err := NewTranslator(lang)
	if err != nil {
		t.Fatalf("translator %q: %v", lang, err)
	}
	return tr
}

func customTranslator(english, french map[string]string, names map[string]map[string]string) *Translator {
	return &Translator{Lang: "en", Prog: "visum", english: english, french: french, names: names}
}

func TestNormalizeLanguage(t *testing.T) {
	for in, want := range map[string]string{
		"en":          "en",
		"fr":          "fr",
		"FR":          "fr",
		"fr_FR.UTF-8": "fr",
		"en-US":       "en",
		" en ":        "en",
		"":            "",
		"  ":          "",
	} {
		got, err := NormalizeLanguage(in)
		if err != nil || got != want {
			t.Errorf("normalize %q: got %q, %v; want %q", in, got, err, want)
		}
	}
	_, err := NormalizeLanguage("de")
	if err == nil || !strings.Contains(err.Error(), "unknown language 'de' (expected: en, fr)") {
		t.Errorf("an unknown language: got error %v, want the Python refusal naming 'de'", err)
	}
}

func TestResolveLanguagePrecedence(t *testing.T) {
	for _, c := range []struct {
		visum, assistant, config, want string
	}{
		{"fr", "en", "en", "fr"},
		{"", "fr_FR.UTF-8", "en", "fr"},
		{"", "", "fr", "fr"},
		{"", "", "", "en"},
		{"  ", "en", "fr", "en"},
		{"fr", "xx", "xx", "fr"},
	} {
		got, err := ResolveLanguage(c.visum, c.assistant, c.config)
		if err != nil || got != c.want {
			t.Errorf("resolve(%q, %q, %q): got %q, %v; want %q", c.visum, c.assistant, c.config, got, err, c.want)
		}
	}
	for _, c := range []struct{ visum, assistant, config string }{
		{"xx", "fr", "en"},
		{"", "xx", "en"},
		{"", "", "xx"},
	} {
		if got, err := ResolveLanguage(c.visum, c.assistant, c.config); err == nil {
			t.Errorf("resolve(%q, %q, %q): got %q with no error, want a refusal", c.visum, c.assistant, c.config, got)
		}
	}
}

func TestProgramName(t *testing.T) {
	for in, want := range map[string]string{
		"visum":                "visum",
		"/usr/local/bin/visum": "visum",
		"assistant":            "assistant",
		"./assistant":          "assistant",
		"python3":              "visum",
		"":                     "visum",
		"/x/other-tool":        "visum",
	} {
		if got := ProgramName(in); got != want {
			t.Errorf("program name of %q: got %q, want %q", in, got, want)
		}
	}
}

func TestLoadersRefuseInvalidCatalogues(t *testing.T) {
	if loaded, err := loadMessages([]byte("{}")); err != nil || loaded == nil || len(loaded) != 0 {
		t.Errorf("an empty catalogue object: got %v, %v; want an empty catalogue", loaded, err)
	}
	for _, bad := range []string{"[]", "null", `{"k":1}`, "{", "{} {}", `{"k":"v"} trailing`} {
		if _, err := loadMessages([]byte(bad)); err == nil {
			t.Errorf("message catalogue %q is accepted", bad)
		}
	}
	if loaded, err := loadNames([]byte("{}")); err != nil {
		t.Fatalf("an empty names object: %v", err)
	} else {
		for _, category := range []string{CategoryCommands, CategoryOptions, CategoryValues, CategoryKeys, CategoryEnumKeys} {
			if table, ok := loaded[category]; !ok || len(table) != 0 {
				t.Errorf("category %q: got table %v, present %t; want an empty table", category, table, ok)
			}
		}
	}
	if _, err := loadNames([]byte(`{"commands":null}`)); err == nil {
		t.Error("a null names category is accepted")
	}
	if _, err := loadNames([]byte(`{"commands":{"a":1}}`)); err == nil {
		t.Error("a non-string names translation is accepted")
	}
	func() {
		defer func() {
			if recover() == nil {
				t.Error("the program went on with an invalid catalogue")
			}
		}()
		mustLoadMessages([]byte("[]"))
	}()
}

func TestCataloguesAreInParity(t *testing.T) {
	en, okEn := mustTranslator(t, "en").Catalog("en")
	fr, okFr := mustTranslator(t, "fr").Catalog("fr")
	if !okEn || !okFr || len(en) == 0 || len(fr) == 0 {
		t.Fatalf("catalogues: en found %t (%d keys), fr found %t (%d keys)", okEn, len(en), okFr, len(fr))
	}
	if len(en) != len(fr) {
		t.Errorf("key counts differ: %d in en, %d in fr", len(en), len(fr))
	}
	for key, value := range en {
		other, present := fr[key]
		if !present {
			t.Errorf("key %q is in en but not fr", key)
			continue
		}
		if strings.TrimSpace(value) == "" || strings.TrimSpace(other) == "" {
			t.Errorf("key %q renders empty in a catalogue", key)
		}
		if enPh, frPh := placeholdersOf(value), placeholdersOf(other); !reflect.DeepEqual(enPh, frPh) {
			t.Errorf("key %q: placeholders en %v, fr %v", key, enPh, frPh)
		}
	}
}

func placeholdersOf(text string) map[string]bool {
	out := map[string]bool{}
	for {
		open := strings.Index(text, "{")
		if open < 0 {
			return out
		}
		text = text[open+1:]
		closeIdx := strings.Index(text, "}")
		if closeIdx < 0 {
			return out
		}
		field := text[:closeIdx]
		if i := strings.IndexAny(field, "!:"); i >= 0 {
			field = field[:i]
		}
		out[field] = true
		text = text[closeIdx+1:]
	}
}

func TestCatalogCopiesAndUnknownLanguage(t *testing.T) {
	tr := mustTranslator(t, "en")
	catalogue, ok := tr.Catalog("fr")
	if !ok || len(catalogue) == 0 {
		t.Fatalf("the fr catalogue: found %t, %d keys", ok, len(catalogue))
	}
	catalogue["cli.description"] = "changed"
	if got := mustTranslator(t, "fr").T("cli.description"); strings.Contains(got, "changed") {
		t.Error("changing a returned catalogue changes the translator")
	}
	if _, ok := tr.Catalog("de"); ok {
		t.Error("an unknown language answers a catalogue")
	}
	if got, ok := tr.Catalog(""); !ok || len(got) == 0 {
		t.Errorf("an empty language means the translator's: found %t, %d keys", ok, len(got))
	}
}

func TestTranslateEnglishAndFrench(t *testing.T) {
	if got := mustTranslator(t, "en").T("cli.description"); !strings.Contains(got, "Personal assistant") {
		t.Errorf("en cli.description: got %q", got)
	}
	if got := mustTranslator(t, "fr").T("cli.description"); !strings.Contains(strings.ToLower(got), "assistant personnel") {
		t.Errorf("fr cli.description: got %q", got)
	}
	en := mustTranslator(t, "en")
	if got := en.T("cle.inexistante"); got != "cle.inexistante" { //nolint:misspell // French internal catalogue key
		t.Errorf("a missing key: got %q, want the key itself", got)
	}
	if got := en.TOr("cle.inexistante", "fallback text", StringParam("who", "reader")); got != "fallback text" {
		t.Errorf("a missing key with fallback: got %q", got)
	}
	tr := customTranslator(map[string]string{}, map[string]string{}, nil)
	if got := tr.TOr("absent.key", "hello {who}", StringParam("who", "reader")); got != "hello reader" {
		t.Errorf("the fallback is formatted: got %q", got)
	}
}

func TestTranslateFallsBackToEnglish(t *testing.T) {
	tr := &Translator{
		Lang:    "fr",
		Prog:    "visum",
		english: map[string]string{"only.english": "english {x}"},
		french:  map[string]string{},
		names:   map[string]map[string]string{},
	}
	if got := tr.T("only.english", IntParam("x", 7)); got != "english 7" {
		t.Errorf("a key only in en, read in fr: got %q, want the English text filled", got)
	}
	if got := tr.T("absent.key"); got != "absent.key" {
		t.Errorf("a key in neither catalogue: got %q, want the key itself", got)
	}
}

func TestFormatPlainReprAndProg(t *testing.T) {
	en := mustTranslator(t, "en")
	got := en.T("erreur.approval.canal_sans_simulation", StringParam("canal", "plain")) //nolint:misspell // French internal catalogue key
	if !strings.Contains(got, "the approval channel 'plain' cannot") {
		t.Errorf("!r of a plain string: got %q", got)
	}
	got = en.T("erreur.approval.canal_sans_simulation", StringParam("canal", "l'avis")) //nolint:misspell // French internal catalogue key
	if !strings.Contains(got, `the approval channel "l'avis" cannot`) {
		t.Errorf("!r of a string holding a single quote: got %q", got)
	}
	tr := customTranslator(nil, nil, nil)
	cases := []struct {
		name     string
		template string
		params   []Param
		want     string
	}{
		{"plain string and int", "{a} and {b}", []Param{StringParam("a", "x"), IntParam("b", 3)}, "x and 3"},
		{"repr of a list", "{v!r}", []Param{{Key: "v", Value: []any{"a", 1, true, nil}}}, "['a', 1, True, None]"},
		{"s conversion is plain", "{v!s}", []Param{StringParam("v", "txt")}, "txt"},
		{"bool and none plain", "{a} {b}", []Param{{Key: "a", Value: true}, {Key: "b", Value: nil}}, "True None"},
		{"missing param keeps the template", "hi {who}", nil, "hi {who}"},
		{"positional field keeps the template", "hi {}", []Param{StringParam("who", "x")}, "hi {}"},
		{"a format spec keeps the template", "{n:03d}", []Param{IntParam("n", 7)}, "{n:03d}"},
		{"a bad conversion keeps the template", "{v!q}", []Param{StringParam("v", "x")}, "{v!q}"},
		{"an attributed field keeps the template", "{v.x}", []Param{StringParam("v", "x")}, "{v.x}"},
		{"a lone brace keeps the template", "hi {", []Param{StringParam("v", "x")}, "hi {"},
		{"escaped braces", "{{v}} = {v}", []Param{StringParam("v", "x")}, "{v} = x"},
		{"prog is supplied", "run {prog} now", nil, "run visum now"},
		{"a prog param wins", "run {prog} now", []Param{StringParam("prog", "assistant")}, "run assistant now"},
		{"prog repr is not supplied", "{prog!r}", nil, "{prog!r}"},
		{"no fields", "plain", nil, "plain"},
		{"duplicate params: the first wins", "{v}", []Param{StringParam("v", "first"), StringParam("v", "second")}, "first"},
	}
	for _, c := range cases {
		if got := tr.Format(c.template, c.params...); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
	assistant := mustTranslator(t, "en")
	assistant.Prog = "assistant"
	if got := assistant.Format("run {prog}"); got != "run assistant" {
		t.Errorf("a translator prog: got %q", got)
	}
}

func TestPythonRepr(t *testing.T) {
	for _, c := range []struct {
		value any
		want  string
	}{
		{"x", "'x'"},
		{"l'avis", `"l'avis"`},
		{`a"b`, `'a"b'`},
		{`a'b"c`, `'a\'b"c'`},
		{"line\nbreak\ttab\\back", `'line\nbreak\ttab\\back'`},
		{"café", "'café'"}, //nolint:misspell // French word in a fixture
		{"\x01", `'\x01'`},
		{true, "True"},
		{false, "False"},
		{nil, "None"},
		{12, "12"},
		{int64(-3), "-3"},
		{12.0, "12.0"},
		{1.5, "1.5"},
		{0.0, "0.0"},
		{math.Copysign(0, -1), "-0.0"},
		{1e15, "1000000000000000.0"},
		{1e16, "1e+16"},
		{1.5e16, "1.5e+16"},
		{1e-5, "1e-05"},
		{0.0001, "0.0001"},
		{0.000123, "0.000123"},
		{[]any{"a", 1}, "['a', 1]"},
		{[]string{"a", "b"}, "['a', 'b']"},
		{[]any{}, "[]"},
		{map[string]any{"b": 1, "a": 2}, "{'a': 2, 'b': 1}"},
		{[]byte("ab"), "b'ab'"},
	} {
		if got := PythonRepr(c.value); got != c.want {
			t.Errorf("repr of %#v: got %q, want %q", c.value, got, c.want)
		}
	}
}

func TestCommandAndArgumentHelp(t *testing.T) {
	en, fr := mustTranslator(t, "en"), mustTranslator(t, "fr")
	if got := en.CommandHelp("etat", "fallback"); !strings.Contains(got, "application status") { //nolint:misspell // French internal catalogue key
		t.Errorf("en command help: got %q", got)
	}
	if got := fr.CommandHelp("etat", "repli"); !strings.Contains(strings.ToLower(got), "état") && got == "repli" { //nolint:misspell // French internal catalogue key
		t.Errorf("fr command help fell back: got %q", got)
	}
	if got := en.CommandHelp("absente", "use --canal here"); got != "use --channel here" {
		t.Errorf("en command fallback: got %q", got)
	}
	if got := fr.CommandHelp("absente", "utiliser --canal ici"); got != "utiliser --canal ici" { //nolint:misspell // French internal catalogue key
		t.Errorf("fr command fallback: got %q", got)
	}
	if got := en.ArgHelp("", []string{"--message"}, "fallback"); got != "message id" {
		t.Errorf("en argument help: got %q", got)
	}
	if got := fr.ArgHelp("", []string{"--message"}, "repli"); got != "id du message" {
		t.Errorf("fr argument help: got %q", got)
	}
	if got := en.ArgHelp("piece lister", []string{"--id"}, "fallback"); got != "message id" { //nolint:misspell // French internal catalogue key
		t.Errorf("command-specific argument help: got %q", got)
	}
	if got := en.ArgHelp("", []string{"--inconnu"}, "fallback"); got != "fallback" { //nolint:misspell // French internal catalogue key
		t.Errorf("an unknown argument: got %q, want the fallback", got)
	}
	if got := en.ArgHelp("", []string{"--message"}, ""); got != "" {
		t.Errorf("an empty fallback: got %q, want empty", got)
	}
	tr := &Translator{
		Lang:    "en",
		Prog:    "visum",
		english: map[string]string{"arg.message": "generic", "arg.send.message": "specific"},
		french:  map[string]string{},
		names:   map[string]map[string]string{},
	}
	if got := tr.ArgHelp("send", []string{"--message"}, "fallback"); got != "specific" {
		t.Errorf("specific over generic: got %q", got)
	}
	if got := tr.ArgHelp("", []string{"--message"}, "fallback"); got != "generic" {
		t.Errorf("generic with no command: got %q", got)
	}
	if got := tr.ArgHelp("other", []string{"--message"}, "fallback"); got != "generic" {
		t.Errorf("generic with another command: got %q", got)
	}
}

func TestNamesAndAnglicize(t *testing.T) {
	en, fr := mustTranslator(t, "en"), mustTranslator(t, "fr")
	if got := en.Name(CategoryCommands, "etat"); got != "state" { //nolint:misspell // French internal catalogue key
		t.Errorf("a command name: got %q, want state", got)
	}
	if got := en.Name(CategoryCommands, "inconnu"); got != "inconnu" { //nolint:misspell // French internal catalogue key
		t.Errorf("an unknown name: got %q, want it unchanged", got)
	}
	if got := en.OptionName("--dossier", ""); got != "--case" { //nolint:misspell // French internal catalogue key
		t.Errorf("an option alone: got %q, want --case", got)
	}
	if got := en.OptionName("--dossier", "sauvegarder"); got != "--dir" { //nolint:misspell // French internal catalogue key
		t.Errorf("an option settled by command: got %q, want --dir", got)
	}
	if got := en.OptionName("--inconnu", "send"); got != "--inconnu" { //nolint:misspell // French internal catalogue key
		t.Errorf("an unknown option: got %q", got)
	}
	if got := en.Value("nouveau"); got != "new" { //nolint:misspell // French internal catalogue key
		t.Errorf("a value in en: got %q, want new", got)
	}
	if got := fr.Value("nouveau"); got != "nouveau" { //nolint:misspell // French internal catalogue key
		t.Errorf("a value in fr: got %q, want the original", got)
	}
	if en.ListSeparator() != "; " || fr.ListSeparator() != " ; " {
		t.Errorf("list separators: en %q, fr %q", en.ListSeparator(), fr.ListSeparator())
	}
	table, ok := en.NameTable(CategoryOptions)
	if !ok {
		t.Fatal("the options table is missing")
	}
	table["--canal"] = "changed"                                        //nolint:misspell // French internal catalogue key
	if got := en.Name(CategoryOptions, "--canal"); got != "--channel" { //nolint:misspell // French internal catalogue key
		t.Errorf("changing a returned table changes the translator: got %q", got)
	}
	if _, ok := en.NameTable("absente"); ok { //nolint:misspell // French internal catalogue key
		t.Error("an unknown category answers a table")
	}
	for in, want := range map[string]string{
		"use --canal and --dossier here": "use --channel and --case here", //nolint:misspell // French internal catalogue key
		"(--canal)":                      "(--channel)",                   //nolint:misspell // French internal catalogue key
		"x--canal":                       "x--canal",                      //nolint:misspell // French internal catalogue key
		"---canal":                       "---canal",                      //nolint:misspell // French internal catalogue key
		"--Canal":                        "--Canal",
		"--canal-":                       "--canal-", //nolint:misspell // French internal catalogue key
		"no options here":                "no options here",
		"":                               "",
	} {
		if got := en.Anglicize(in); got != want {
			t.Errorf("anglicize %q: got %q, want %q", in, got, want)
		}
	}
}

func TestZeroTranslatorReadsEmbeddedEnglish(t *testing.T) {
	var tr Translator
	if tr.Language() != "en" {
		t.Errorf("zero language: got %q, want en", tr.Language())
	}
	if got := tr.T("cli.description"); !strings.Contains(got, "Personal assistant") {
		t.Errorf("zero translator: got %q", got)
	}
	if got := tr.Name(CategoryCommands, "etat"); got != "state" { //nolint:misspell // French internal catalogue key
		t.Errorf("zero translator name: got %q", got)
	}
}

func TestNewTranslatorRefusesUnknownLanguage(t *testing.T) {
	if _, err := NewTranslator("de"); err == nil {
		t.Error("an unknown language builds a translator")
	}
	tr, err := NewTranslator("")
	if err != nil || tr.Lang != "en" || tr.Prog != "visum" {
		t.Errorf("an empty language: got %+v, %v; want en with prog visum", tr, err)
	}
	tr, err = NewTranslator("fr_FR.UTF-8")
	if err != nil || tr.Lang != "fr" {
		t.Errorf("a POSIX language: got %+v, %v; want fr", tr, err)
	}
}

func TestMultiProviderMessagesDoNotNameGraph(t *testing.T) {
	keys := []string{
		"msg.services_agenda.window_read",
		"msg.services_etat.no_graph_id",
		"msg.services_etat.not_found_in_graph",
		"msg.services_etat.attachment_no_graph_id",
		"msg.services_mail.account_address_not_read",
		"msg.services_mail.not_read_from_graph",
		"msg.services_mail.original_attachments_not_read_check",
		"msg.services_mail.original_attachments_not_read_no_forward",
		"msg.services_mail.no_id_for_found_mail",
		"msg.services_mail.stale_id_no_internet_id",
		"msg.services_mail.dedupe_applied",
		"msg.collecte.graph_id_updated",
	}
	for _, lang := range []string{"en", "fr"} {
		t.Run(lang, func(t *testing.T) {
			catalog, ok := mustTranslator(t, lang).Catalog(lang)
			if !ok {
				t.Fatalf("no %s catalogue", lang)
			}
			for _, key := range keys {
				text, ok := catalog[key]
				if !ok {
					t.Errorf("%s: missing from the %s catalogue", key, lang)
					continue
				}
				if strings.Contains(text, "Graph") {
					t.Errorf("%s (%s) still names Graph: %q", key, lang, text)
				}
			}
		})
	}
}

func TestThePresumedAgentIsNamedInEnglish(t *testing.T) {
	tr := testTranslator(t)

	counts := NewOrderedObject()
	counts.Set(SenderPresumedAgent, IntValue(1))
	data := NewOrderedObject()
	data.Set("emetteur", StringValue(SenderPresumedAgent))
	data.Set("comptes", ObjectValue(counts))
	out := Translate(ObjectValue(data), tr)

	sender, _ := out.Object.Get("sender")
	byName, _ := out.Object.Get("accounts")
	if _, found := byName.Object.Get("assistant_presumed"); !found || sender.Text != "assistant_presumed" {
		t.Fatalf("translated sender %q and counts %v", sender.Text, byName.Object.Fields())
	}
	if word := StateWord(SenderPresumedAgent); word != "assistant_presumed" {
		t.Fatalf("state word %q", word)
	}
}
