// The configuration file as the pure core sees it (ported from `assistant/config.py`): an INI parser with
// Python configparser semantics (lower-cased keys, `=` or `:` delimiters, `#`/`;` whole-line comments,
// indented continuation lines, duplicates refused), the built-in defaults laid under the file, the retired
// settings a file may no longer hold, and the isolated demo configuration. No file is read here: parsing is
// pure, the platform layer hands the bytes over. Interpolation (`%(...)s`) is not applied: a value is read
// as written.

package core

import (
	"fmt"
	"strconv"
	"strings"
)

// iniSection is one section of an INIFile: options in insertion order (the order the Python implementation
// iterates sections and keys in), with lower-cased keys.
type iniSection struct {
	order   []string
	options map[string]string
}

// INIFile is a parsed configuration: sections in insertion order, each option lower-cased, values as
// written. It implements the Config and MutableConfig ports of the core; the zero value holds nothing.
type INIFile struct {
	order    []string
	sections map[string]*iniSection
}

// NewINI returns an empty configuration.
func NewINI() *INIFile {
	return &INIFile{sections: map[string]*iniSection{}}
}

// section returns the named section, or nil.
func (f *INIFile) section(name string) *iniSection {
	if f == nil || f.sections == nil {
		return nil
	}
	return f.sections[name]
}

// ensureSection returns the named section, created empty at the end if absent.
func (f *INIFile) ensureSection(name string) *iniSection {
	if s := f.section(name); s != nil {
		return s
	}
	if f.sections == nil {
		f.sections = map[string]*iniSection{}
	}
	s := &iniSection{options: map[string]string{}}
	f.order = append(f.order, name)
	f.sections[name] = s
	return s
}

// Sections lists the section names in insertion order.
func (f *INIFile) Sections() []string {
	if f == nil {
		return nil
	}
	return append([]string(nil), f.order...)
}

// HasSection reports whether the section exists.
func (f *INIFile) HasSection(name string) bool {
	return f.section(name) != nil
}

// Value answers the raw value of an option, and whether it is declared (Config port).
func (f *INIFile) Value(section, key string) (string, bool) {
	s := f.section(section)
	if s == nil {
		return "", false
	}
	v, ok := s.options[strings.ToLower(key)]
	return v, ok
}

// Opt answers the value of an option, "" when the section or the option is absent, like the Python
// `conf.get(section, key, fallback="")`.
func (f *INIFile) Opt(section, key string) string {
	v, _ := f.Value(section, key)
	return v
}

// falseWords are the INI spellings of false (`_FAUX` in the Python settings); anything else is true.
var falseWords = map[string]bool{"0": true, "false": true, "non": true, "no": true, "off": true}

// BoolINI reads a value as a yes/no: "" keeps def, the false words are false, everything else is true
// (`_bool_ini`). It answers false when the option is absent.
func BoolINI(value string, def bool) bool {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return def
	}
	return !falseWords[strings.ToLower(trimmed)]
}

// Bool answers the value of an option read as yes/no, and whether it is declared (Config port).
func (f *INIFile) Bool(section, key string) (bool, bool) {
	s := f.section(section)
	if s == nil {
		return false, false
	}
	v, ok := s.options[strings.ToLower(key)]
	if !ok {
		return false, false
	}
	return BoolINI(v, true), true
}

// Int answers the value of an option read as a whole number, and whether it is declared and readable
// (Config port).
func (f *INIFile) Int(section, key string) (int, bool) {
	v, ok := f.Value(section, key)
	if !ok {
		return 0, false
	}
	n, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil {
		return 0, false
	}
	return n, true
}

// Section returns a copy of a whole section (Config port): changing it changes nothing.
func (f *INIFile) Section(name string) map[string]string {
	s := f.section(name)
	if s == nil {
		return nil
	}
	out := make(map[string]string, len(s.options))
	for k, v := range s.options {
		out[k] = v
	}
	return out
}

// Set writes an option (MutableConfig port), creating the section at the end when absent.
func (f *INIFile) Set(section, key, value string) error {
	key = strings.ToLower(key)
	s := f.ensureSection(section)
	if _, exists := s.options[key]; !exists {
		s.order = append(s.order, key)
	}
	s.options[key] = value
	return nil
}

// Delete removes an option and reports whether it was there (MutableConfig port).
func (f *INIFile) Delete(section, key string) bool {
	s := f.section(section)
	if s == nil {
		return false
	}
	key = strings.ToLower(key)
	if _, exists := s.options[key]; !exists {
		return false
	}
	delete(s.options, key)
	for i, k := range s.order {
		if k == key {
			s.order = append(s.order[:i], s.order[i+1:]...)
			break
		}
	}
	return true
}

// Clone returns a deep copy: changing one changes nothing in the other.
func (f *INIFile) Clone() *INIFile {
	out := NewINI()
	if f == nil {
		return out
	}
	for _, name := range f.order {
		src := f.sections[name]
		dst := out.ensureSection(name)
		for _, k := range src.order {
			_ = dst.setOrdered(k, src.options[k])
		}
	}
	return out
}

// setOrdered writes an already lower-cased key, keeping first-insertion order on replace.
func (s *iniSection) setOrdered(key, value string) error {
	if _, exists := s.options[key]; !exists {
		s.order = append(s.order, key)
	}
	s.options[key] = value
	return nil
}

// Overlay lays another file over this one (the way `read_dict` then `read` lay the file over the defaults
// in the Python loader): every section and option of other replaces or appends here.
func (f *INIFile) Overlay(other *INIFile) {
	if other == nil {
		return
	}
	for _, name := range other.order {
		src := other.sections[name]
		dst := f.ensureSection(name)
		for _, k := range src.order {
			_ = dst.setOrdered(k, src.options[k])
		}
	}
}

// ParseINI parses configuration bytes. A line is a `[section]` header, an option (`key = value` or
// `key : value`, key lower-cased), a continuation of the previous value (indented), a whole-line comment
// (`#` or `;`) or blank; anything else is refused, as the Python parser refuses it. A repeated section or
// option is refused, never silently merged. No default section: an option before any header is an error.
func ParseINI(data []byte) (*INIFile, error) {
	f := NewINI()
	current := (*iniSection)(nil)
	lastKey := ""
	for i, raw := range strings.Split(string(data), "\n") {
		lineNo := i + 1
		line := strings.TrimRight(raw, "\r")
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, ";") {
			continue
		}
		if strings.HasPrefix(trimmed, "[") {
			if !strings.HasSuffix(trimmed, "]") {
				return nil, fmt.Errorf("line %d: unterminated section header %q", lineNo, trimmed)
			}
			name := strings.TrimSpace(trimmed[1 : len(trimmed)-1])
			if name == "" {
				return nil, fmt.Errorf("line %d: empty section name", lineNo)
			}
			if f.HasSection(name) {
				return nil, fmt.Errorf("line %d: section %q is declared twice", lineNo, name)
			}
			current = f.ensureSection(name)
			lastKey = ""
			continue
		}
		if line[0] == ' ' || line[0] == '\t' { // a continuation of the previous value
			if current == nil || lastKey == "" {
				return nil, fmt.Errorf("line %d: continuation outside any option", lineNo)
			}
			prev, _ := current.options[lastKey]
			_ = current.setOrdered(lastKey, prev+"\n"+trimmed)
			continue
		}
		if current == nil {
			return nil, fmt.Errorf("line %d: option %q before any section header", lineNo, trimmed)
		}
		// The first `=` or `:` of the line delimits the key, as the Python parser does: a value may hold
		// the other sign (`url: https://example.com/?a=b`).
		cut := strings.IndexAny(trimmed, "=:")
		if cut < 0 {
			return nil, fmt.Errorf("line %d: %q is neither an option nor a section header", lineNo, trimmed)
		}
		key, value := trimmed[:cut], trimmed[cut+1:]
		key = strings.ToLower(strings.TrimSpace(key))
		if key == "" {
			return nil, fmt.Errorf("line %d: empty option name", lineNo)
		}
		if _, exists := current.options[key]; exists {
			return nil, fmt.Errorf("line %d: option %q is declared twice in this section", lineNo, key)
		}
		_ = current.setOrdered(key, strings.TrimSpace(value))
		lastKey = key
	}
	return f, nil
}

// RetiredSetting is a setting removed before 1.0 (visum#123): a file that still holds one is refused with
// this sentence, never read as before and never ignored.
type RetiredSetting struct {
	Section     string
	Option      string
	Value       string // the refused value; "" refuses the option itself
	Replacement string // what to use instead, as shown to the owner
}

// RetiredSettings is the closed list of the removed settings (`REGLAGES_RETIRES`).
var RetiredSettings = []RetiredSetting{
	{Section: "general", Option: "lang", Replacement: "[general] langue"},
	{Section: "notification", Option: "bridge_cmd", Replacement: "[bridge] cmd"},
	{Section: "notification", Option: "mode", Value: "commande", Replacement: "[notification] mode = command"},
}

// FindRetiredSettings lists what a configuration file still holds of RetiredSettings, one sentence each,
// in the order of the closed list (`reglages_retires`). Pure: a file in, sentences out.
func FindRetiredSettings(f *INIFile) []string {
	out := []string{}
	for _, r := range RetiredSettings {
		v, ok := f.Value(r.Section, r.Option)
		if !ok {
			continue
		}
		if r.Value == "" {
			out = append(out, fmt.Sprintf("[%s] %s -> %s", r.Section, r.Option, r.Replacement))
			continue
		}
		if strings.EqualFold(strings.TrimSpace(v), r.Value) {
			out = append(out, fmt.Sprintf("[%s] %s = %s -> %s", r.Section, r.Option, r.Value, r.Replacement))
		}
	}
	return out
}

// CollectSection is the INI section of the collection window, as the Python implementation writes it
// (a French word the file has kept: the section name is data, never prose).
const CollectSection = "collecte" //nolint:misspell // existing assistant.ini section name

// defaultEntries is one section of the built-in defaults, in the order the Python loader declares them.
type defaultEntries struct {
	section string
	options []struct{ key, value string }
}

// defaultSections is `_DEFAUTS_COMMUNS`: no secret, nothing an owner is forced to guess. The `base` and
// Windows `recherche` entries are added by DefaultINI, which knows the system.
var defaultSections = []defaultEntries{
	{"general", []struct{ key, value string }{
		{"fuseau", ""},
		{"langue", "en"},
		{"marque_defaut", "marquee"},
		{"default_country_code", ""},
	}},
	{"connecteur", []struct{ key, value string }{{"module", "m365"}}},
	{"connecteurs", []struct{ key, value string }{{"actifs", ""}}},
	{"bridge", []struct{ key, value string }{
		{"cmd", ""},
		{"channel", ""},
		{"owner_channel", ""},
		{"owner_author", ""},
		{"timeout_s", "60"},
	}},
	{"approval", []struct{ key, value string }{{"verify", "none"}}},
	{"checkpoints", []struct{ key, value string }{
		{"times", DefaultCheckpointText["times"]},
		{"days", DefaultCheckpointText["days"]},
		{"weekly_report", DefaultCheckpointText["weekly_report"]},
		{"weekly_review", DefaultCheckpointText["weekly_review"]},
	}},
	{"case", []struct{ key, value string }{{"waiting_owner_days", "5"}}},
	{"notification", []struct{ key, value string }{
		{"mode", "notes"},
		{"commande_reveil", ""},
		{"delai_s", "30"},
		{"plafond_heure", "20"},
	}},
	{CollectSection, []struct{ key, value string }{
		{"heure_debut", "8"}, {"heure_fin", "20"}, {"jours_ouvres_seulement", "1"},
		{"top_mails", "25"}, {"jours_agenda", "14"},
		{"jours_canaux_equipe", "14"}, {"canaux_equipe_intervalle_min", "5"},
		{"conversation_secondes", "15"}, {"conversation_minutes", "15"},
		{"chats_notes", "48:notes"}, {"notes_hors_creneau", "1"},
		{"reactions_par_passe", "2"}, {"reactions_intervalle_min", "10"}, {"reactions_jours", "14"},
	}},
	{"recherche", []struct{ key, value string }{
		{"actif", "1"},
		{"runtime", "~/.local/share/assistant/onnxruntime"},
		{"modeles", "~/.local/share/assistant/modeles"},
		{"modele", "multilingual-e5-small"},
		{"threads", "2"}, {"nice", "15"},
		{"lot", "8"}, {"pause_ms", "100"},
		{"budget_passe_s", "20"},
		{"timeout_s", "120"},
	}},
	{"preflight", []struct{ key, value string }{
		{"qualification_a_chaud", "0"},
		{"collection_freshness_min", "60"},
	}},
	{"apprentissage", []struct{ key, value string }{
		{"intervalle_jours", "3"},
		{"fenetre_jours", "30"},
		{"plafond", "5"},
		{"cooldown_jours", "14"},
	}},
	{"mail", []struct{ key, value string }{
		{"jamais_ecrire", ""},
		{"extensions_interdites", "exe,bat,cmd,com,scr,msi,ps1,vbs,jar,dll,lnk,apk"},
	}},
	{"gmail", []struct{ key, value string }{{"agendas", "*"}}},
}

// DefaultINI is the built-in configuration of a system (`defauts`): the common sections, then `[base]`
// chemin`, and under Windows the semantic search cut (`[recherche] actif = 0`): it runs a child process
// only on Linux and macOS.
func DefaultINI(system System) *INIFile {
	f := NewINI()
	for _, d := range defaultSections {
		s := f.ensureSection(d.section)
		for _, opt := range d.options {
			_ = s.setOrdered(opt.key, opt.value)
		}
	}
	base := f.ensureSection("base")
	_ = base.setOrdered("chemin", BaseINIDefault(system, nil, ""))
	if system == SystemWindows {
		recherche := f.section("recherche")
		_ = recherche.setOrdered("actif", "0")
	}
	return f
}

// DemoINI is the configuration of a trial base (`visum demo`, `charger_demo`): the defaults alone,
// connector `demo`, semantic search cut. Nothing of the workstation is carried over (no account, no
// connector, no bridge): a real configuration present cannot make a real account join the trial base.
// Only the language and the zone already chosen stay, as parameters.
func DemoINI(lang, timezone string) *INIFile {
	f := DefaultINI(SystemLinux)
	_ = f.Set("general", "langue", lang)
	_ = f.Set("general", "fuseau", timezone)
	_ = f.Set("connecteur", "module", "demo")
	_ = f.Set("connecteurs", "actifs", "")
	_ = f.Set("recherche", "actif", "0")
	return f
}
