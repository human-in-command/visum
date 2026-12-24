// Internationalization of the core, ported from `assistant/i18n.py`: the English catalogue by default and
// the French one, both read as data from the files the root package embeds (`visum.EnJSON`, `visum.FrJSON`,
// `visum.NamesJSON`), so a published message is written once for the two implementations (ADR 0002). Nothing
// here reads the environment, a file or `argv`: the `VISUM_LANG` / `ASSISTANT_LANG` values, the configured
// language and the program name are parameters given by the entry point, and the language in force lives in a
// Translator value, never in a mutable global as in Python.

package core

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/human-in-command/visum"
)

// The supported languages, the default, and the environment variables that choose a language (in the order
// Python consults them: `VISUM_LANG` first, then `ASSISTANT_LANG`).
const (
	LangEnglish = "en"
	LangFrench  = "fr"

	DefaultLanguage = LangEnglish

	EnvVisumLang     = "VISUM_LANG"
	EnvAssistantLang = "ASSISTANT_LANG"
)

// The categories of `names.json`: the tables that turn internal (French) names into the English names of the
// public surface at the output boundary.
const (
	CategoryCommands = "commands"
	CategoryOptions  = "options"
	CategoryValues   = "values"
	CategoryKeys     = "keys"
	CategoryEnumKeys = "enum_keys"
)

// supportedLanguages lists the language codes, for error messages.
var supportedLanguages = []string{LangEnglish, LangFrench}

// NormalizeLanguage reduces a language code to its base (`fr_FR.UTF-8`, `en-US` and `FR` all normalize), as
// Python does. An empty value normalizes to "" with no error: it declares nothing. An unknown base
// is refused, naming the value as Python's `%r` does.
func NormalizeLanguage(value string) (string, error) {
	if strings.TrimSpace(value) == "" {
		return "", nil
	}
	base := strings.ToLower(strings.TrimSpace(value))
	base = strings.ReplaceAll(base, "-", "_")
	if i := strings.Index(base, "."); i >= 0 {
		base = base[:i]
	}
	if i := strings.Index(base, "_"); i >= 0 {
		base = base[:i]
	}
	for _, lang := range supportedLanguages {
		if base == lang {
			return base, nil
		}
	}
	return "", fmt.Errorf("unknown language %s (expected: %s)", PythonRepr(value), strings.Join(supportedLanguages, ", "))
}

// ResolveLanguage decides the active language from its three declarations, in the order of the startup path
// (`config.charger` over `i18n._langue_env`): `VISUM_LANG`, then `ASSISTANT_LANG`, then the configured
// language, then English. The first declared value wins, and a declared value that does not normalize is
// refused rather than skipped: it declares intent the binary cannot honor.
func ResolveLanguage(visumLang, assistantLang, configLang string) (string, error) {
	for _, candidate := range []string{visumLang, assistantLang, configLang} {
		if strings.TrimSpace(candidate) == "" {
			continue
		}
		return NormalizeLanguage(candidate)
	}
	return DefaultLanguage, nil
}

// ProgramName is the name cited in texts as `{prog}` (`i18n.prog`): the basename of argv0 when it is `visum`
// or `assistant`, `visum` otherwise. The caller passes argv0; the core reads no argv.
func ProgramName(argv0 string) string {
	if name := filepath.Base(argv0); name == "visum" || name == "assistant" {
		return name
	}
	return "visum"
}

// loadMessages reads a message catalogue: a JSON object of string to string, nothing after it.
func loadMessages(data []byte) (map[string]string, error) {
	var out map[string]string
	dec := json.NewDecoder(bytes.NewReader(data))
	if err := dec.Decode(&out); err != nil {
		return nil, fmt.Errorf("message catalogue: %w", err)
	}
	if err := dec.Decode(new(json.RawMessage)); err != io.EOF {
		return nil, errors.New("message catalogue: data after the end of the document")
	}
	if out == nil {
		return nil, errors.New("message catalogue: not a JSON object")
	}
	return out, nil
}

// loadNames reads `names.json`: a JSON object of category to a table of string to string. The five known
// categories always exist (empty when the file omits one), as the Python loader initializes them.
func loadNames(data []byte) (map[string]map[string]string, error) {
	var out map[string]map[string]string
	dec := json.NewDecoder(bytes.NewReader(data))
	if err := dec.Decode(&out); err != nil {
		return nil, fmt.Errorf("names catalogue: %w", err)
	}
	if err := dec.Decode(new(json.RawMessage)); err != io.EOF {
		return nil, errors.New("names catalogue: data after the end of the document")
	}
	if out == nil {
		return nil, errors.New("names catalogue: not a JSON object")
	}
	for category, table := range out {
		if table == nil {
			return nil, fmt.Errorf("names catalogue: category %q is not an object", category)
		}
	}
	for _, category := range []string{CategoryCommands, CategoryOptions, CategoryValues, CategoryKeys, CategoryEnumKeys} {
		if _, ok := out[category]; !ok {
			out[category] = map[string]string{}
		}
	}
	return out, nil
}

// mustLoadMessages and mustLoadNames give a catalogue or no program at all: the files are part of the compilation,
// and the tests are the place where they are refused.
func mustLoadMessages(data []byte) map[string]string {
	loaded, err := loadMessages(data)
	if err != nil {
		panic(err)
	}
	return loaded
}

func mustLoadNames(data []byte) map[string]map[string]string {
	loaded, err := loadNames(data)
	if err != nil {
		panic(err)
	}
	return loaded
}

// The shared catalogues, read once from the files the root package embeds.
var (
	englishMessages = mustLoadMessages(visum.EnJSON)
	frenchMessages  = mustLoadMessages(visum.FrJSON)
	nameTables      = mustLoadNames(visum.NamesJSON)
)

// Translator renders messages in one language. Lang is the resolved code ("en" or "fr"); Prog is the program
// name cited as `{prog}` ("visum" by default). Only NewTranslator builds a translator on the embedded
// catalogues; a zero value answers from them in English.
type Translator struct {
	Lang string
	Prog string

	english map[string]string
	french  map[string]string
	names   map[string]map[string]string
	named   map[string]bool // the accounts a list may name, nil for every one (i18n_accounts.go)
}

// NewTranslator builds the translator of a language code (normalized; empty is English). An unknown code is
// refused.
func NewTranslator(lang string) (*Translator, error) {
	normalized, err := NormalizeLanguage(lang)
	if err != nil {
		return nil, err
	}
	if normalized == "" {
		normalized = DefaultLanguage
	}
	return &Translator{
		Lang:    normalized,
		Prog:    "visum",
		english: englishMessages,
		french:  frenchMessages,
		names:   nameTables,
	}, nil
}

// Language is the language in force, normalized. A Lang that does not normalize (a struct assembled by
// hand) reads as English, as `i18n.langue` falls back when nothing was configured.
func (tr *Translator) Language() string {
	if tr == nil {
		return DefaultLanguage
	}
	if lang, err := NormalizeLanguage(tr.Lang); err == nil && lang != "" {
		return lang
	}
	return DefaultLanguage
}

// progOrDefault is the cited program name: the translator's, or "visum".
func (tr *Translator) progOrDefault() string {
	if tr != nil && strings.TrimSpace(tr.Prog) != "" {
		return tr.Prog
	}
	return "visum"
}

// catalogueFor is the catalogue of a language: this translator's own when it carries one, else the shared
// embedded catalogues (which is also what a zero translator answers from).
func (tr *Translator) catalogueFor(lang string) map[string]string {
	english, french := englishMessages, frenchMessages
	if tr != nil {
		if tr.english != nil {
			english = tr.english
		}
		if tr.french != nil {
			french = tr.french
		}
	}
	if lang == LangFrench {
		return french
	}
	return english
}

// Catalog is a copy of the catalogue of a language (empty means the translator's language). The second result
// is false when the code does not normalize to a supported language. A copy: changing it changes nothing.
func (tr *Translator) Catalog(lang string) (map[string]string, bool) {
	resolved := tr.Language()
	if strings.TrimSpace(lang) != "" {
		normalized, err := NormalizeLanguage(lang)
		if err != nil {
			return nil, false
		}
		resolved = normalized
	}
	source := tr.catalogueFor(resolved)
	out := make(map[string]string, len(source))
	for key, value := range source {
		out[key] = value
	}
	return out, true
}

// T translates a key in the translator's language, falling back to English, then to the key itself
// (`i18n.t`). Params fill `{key}` and `{key!r}` fields; a `{prog}` field with no prog param is filled from
// Prog; a template whose field has no value is returned unchanged, as Python's formatter does on failure.
func (tr *Translator) T(key string, params ...Param) string {
	text, ok := tr.catalogueFor(tr.Language())[key]
	if !ok {
		text, ok = tr.catalogueFor(LangEnglish)[key]
		if !ok {
			text = key
		}
	}
	return tr.Format(text, params...)
}

// TOr translates a key, or renders fallback when the key is in neither catalogue (`i18n.t_ou`).
func (tr *Translator) TOr(key, fallback string, params ...Param) string {
	text, ok := tr.catalogueFor(tr.Language())[key]
	if !ok {
		text, ok = tr.catalogueFor(LangEnglish)[key]
		if !ok {
			text = fallback
		}
	}
	return tr.Format(text, params...)
}

// M is T with `{prog}` guaranteed: in the Go port the program name comes from the translator, so M and T
// render alike (`i18n.m`).
func (tr *Translator) M(key string, params ...Param) string {
	return tr.T(key, params...)
}

// CommandHelp is the translated help of a CLI command (`cmd.<name>`), falling back to fallback; in English,
// option names cited in the text are anglicized (`i18n.t_cmd`).
func (tr *Translator) CommandHelp(name, fallback string) string {
	text := tr.TOr("cmd."+name, fallback)
	if tr.Language() == LangEnglish {
		return tr.Anglicize(text)
	}
	return text
}

// ArgHelp is the translated help of a CLI argument (`arg.<command>.<flag>`, then `arg.<flag>`), falling back
// to fallback; an empty fallback answers empty, as in Python (`i18n.t_arg`). Only the translator's catalogue
// is consulted, with no English fallback, exactly as `_t_arg` does.
func (tr *Translator) ArgHelp(command string, flags []string, fallback string) string {
	if fallback == "" {
		return ""
	}
	if text, ok := tr.argText(command, flags); ok {
		return tr.maybeAnglicize(text)
	}
	return tr.maybeAnglicize(fallback)
}

func (tr *Translator) argText(command string, flags []string) (string, bool) {
	cat := tr.catalogueFor(tr.Language())
	for _, flag := range flags {
		name := strings.TrimLeft(flag, "-")
		if command != "" {
			if text, ok := cat["arg."+command+"."+name]; ok {
				return text, true
			}
		}
		if text, ok := cat["arg."+name]; ok {
			return text, true
		}
	}
	return "", false
}

func (tr *Translator) maybeAnglicize(text string) string {
	if tr.Language() == LangEnglish {
		return tr.Anglicize(text)
	}
	return text
}

// nameTable is a category table, this translator's or the shared one.
func (tr *Translator) nameTable(category string) (map[string]string, bool) {
	tables := nameTables
	if tr != nil && tr.names != nil {
		tables = tr.names
	}
	table, ok := tables[category]
	return table, ok
}

// nameValue is the translation of a name in a category, and whether the category holds it at all.
func (tr *Translator) nameValue(category, french string) (string, bool) {
	table, ok := tr.nameTable(category)
	if !ok {
		return "", false
	}
	value, present := table[french]
	return value, present
}

// NameTable is a copy of a category table. The second result is false when the category is unknown. A copy:
// changing it changes nothing.
func (tr *Translator) NameTable(category string) (map[string]string, bool) {
	table, ok := tr.nameTable(category)
	if !ok {
		return nil, false
	}
	out := make(map[string]string, len(table))
	for key, value := range table {
		out[key] = value
	}
	return out, true
}

// Name is the English name of an internal name in a category, unchanged when it has none (`i18n.nom_en`).
func (tr *Translator) Name(category, french string) string {
	if value, ok := tr.nameValue(category, french); ok {
		return value
	}
	return french
}

// OptionName is the English name of a CLI option; a word with two senses is settled by command
// (`sauvegarder|--dossier` is `--dir`, `--dossier` alone is `--case`) (`i18n.nom_option_en`).
func (tr *Translator) OptionName(flag, command string) string {
	if command != "" {
		if value, ok := tr.nameValue(CategoryOptions, command+"|"+flag); ok {
			return value
		}
	}
	return tr.Name(CategoryOptions, flag)
}

// Value is an enumeration value cited in a sentence (`i18n.valeur`): its English name in English, the
// original name in French, unchanged when it has no translation either way.
func (tr *Translator) Value(french string) string {
	if tr.Language() == LangEnglish {
		return tr.Name(CategoryValues, french)
	}
	return french
}

// ListSeparator separates items in a sentence (`i18n.sep_liste`): `" ; "` in French, `"; "` in English.
func (tr *Translator) ListSeparator() string {
	if tr.Language() == LangFrench {
		return " ; "
	}
	return "; "
}

// Anglicize replaces the French option names cited in an English text by their English names
// (`--canal` becomes `--channel`) (`i18n.angliciser`). A token is `--` at a word boundary followed by a
// lower-case letter and lower-case letters, digits or hyphens; anything else is left as written.
func (tr *Translator) Anglicize(text string) string {
	if text == "" || !strings.Contains(text, "--") {
		return text
	}
	runes := []rune(text)
	var b strings.Builder
	b.Grow(len(text))
	for i := 0; i < len(runes); {
		if runes[i] == '-' && i+2 < len(runes) && runes[i+1] == '-' &&
			runes[i+2] >= 'a' && runes[i+2] <= 'z' && (i == 0 || !isWordRune(runes[i-1])) {
			j := i + 2
			for j < len(runes) && ((runes[j] >= 'a' && runes[j] <= 'z') ||
				(runes[j] >= '0' && runes[j] <= '9') || runes[j] == '-') {
				j++
			}
			b.WriteString(tr.Name(CategoryOptions, string(runes[i:j])))
			i = j
			continue
		}
		b.WriteRune(runes[i])
		i++
	}
	return b.String()
}

func isWordRune(r rune) bool {
	return r == '_' || r == '-' || unicode.IsLetter(r) || unicode.IsDigit(r)
}
