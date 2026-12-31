// Messages are read from the files the root package embeds, so each is written once for both implementations (ADR 0002).
// Nothing here reads the environment, a file or argv: the entry point gives the languages and the program name.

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

const (
	LangEnglish = "en"
	LangFrench  = "fr"

	DefaultLanguage = LangEnglish

	EnvVisumLang     = "VISUM_LANG"
	EnvAssistantLang = "ASSISTANT_LANG"
)

const (
	CategoryCommands = "commands"
	CategoryOptions  = "options"
	CategoryValues   = "values"
	CategoryKeys     = "keys"
	CategoryEnumKeys = "enum_keys"
)

var supportedLanguages = []string{LangEnglish, LangFrench}

// An empty value is "" with no error: it declares nothing.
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

// The first declared value wins; a declared value that does not normalize is refused, never skipped.
func ResolveLanguage(visumLang, assistantLang, configLang string) (string, error) {
	for _, candidate := range []string{visumLang, assistantLang, configLang} {
		if strings.TrimSpace(candidate) == "" {
			continue
		}
		return NormalizeLanguage(candidate)
	}
	return DefaultLanguage, nil
}

func ProgramName(argv0 string) string {
	if name := filepath.Base(argv0); name == "visum" || name == "assistant" {
		return name
	}
	return "visum"
}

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

// The five known categories always exist, empty when the file omits one.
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

var (
	englishMessages = mustLoadMessages(visum.EnJSON)
	frenchMessages  = mustLoadMessages(visum.FrJSON)
	nameTables      = mustLoadNames(visum.NamesJSON)
)

// A zero value answers in English from the embedded catalogues.
type Translator struct {
	Lang string
	Prog string

	english map[string]string
	french  map[string]string
	names   map[string]map[string]string
	named   map[string]bool // the accounts a list may name, nil for every one (i18n_accounts.go)

	keyRefused []string
}

// An empty code is English; an unknown code is refused.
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

// A Lang that does not normalize reads as English.
func (tr *Translator) Language() string {
	if tr == nil {
		return DefaultLanguage
	}
	if lang, err := NormalizeLanguage(tr.Lang); err == nil && lang != "" {
		return lang
	}
	return DefaultLanguage
}

func (tr *Translator) progOrDefault() string {
	if tr != nil && strings.TrimSpace(tr.Prog) != "" {
		return tr.Prog
	}
	return "visum"
}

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

// Empty means the translator's language. A copy: changing it changes nothing.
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

// A template whose field has no value is returned unchanged, not failed.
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

func (tr *Translator) M(key string, params ...Param) string {
	return tr.T(key, params...)
}

func (tr *Translator) CommandHelp(name, fallback string) string {
	text := tr.TOr("cmd."+name, fallback)
	if tr.Language() == LangEnglish {
		return tr.Anglicize(text)
	}
	return text
}

// An empty fallback answers empty; no English fallback is consulted.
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

func (tr *Translator) nameTable(category string) (map[string]string, bool) {
	tables := nameTables
	if tr != nil && tr.names != nil {
		tables = tr.names
	}
	table, ok := tables[category]
	return table, ok
}

func (tr *Translator) nameValue(category, french string) (string, bool) {
	table, ok := tr.nameTable(category)
	if !ok {
		return "", false
	}
	value, present := table[french]
	return value, present
}

// A copy: changing it changes nothing.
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

func (tr *Translator) Name(category, french string) string {
	if value, ok := tr.nameValue(category, french); ok {
		return value
	}
	return french
}

func (tr *Translator) OptionName(flag, command string) string {
	if command != "" {
		if value, ok := tr.nameValue(CategoryOptions, command+"|"+flag); ok {
			return value
		}
	}
	return tr.Name(CategoryOptions, flag)
}

func (tr *Translator) Value(french string) string {
	if tr.Language() == LangEnglish {
		return tr.Name(CategoryValues, french)
	}
	return french
}

func (tr *Translator) ListSeparator() string {
	if tr.Language() == LangFrench {
		return " ; "
	}
	return "; "
}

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
