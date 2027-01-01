// Pure: no file is read here. Interpolation (`%(...)s`) is not applied: a value is read as written.

package core

import (
	"fmt"
	"strconv"
	"strings"
)

type iniSection struct {
	order   []string
	options map[string]string
}

// The zero value holds nothing.
type INIFile struct {
	order    []string
	sections map[string]*iniSection
}

func NewINI() *INIFile {
	return &INIFile{sections: map[string]*iniSection{}}
}

func (f *INIFile) section(name string) *iniSection {
	if f == nil || f.sections == nil {
		return nil
	}
	return f.sections[name]
}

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

func (f *INIFile) Sections() []string {
	if f == nil {
		return nil
	}
	return append([]string(nil), f.order...)
}

func (f *INIFile) HasSection(name string) bool {
	return f.section(name) != nil
}

func (f *INIFile) Value(section, key string) (string, bool) {
	s := f.section(section)
	if s == nil {
		return "", false
	}
	v, ok := s.options[strings.ToLower(key)]
	return v, ok
}

// "" when the section or the option is absent.
func (f *INIFile) Opt(section, key string) string {
	v, _ := f.Value(section, key)
	return v
}

var falseWords = map[string]bool{"0": true, "false": true, "non": true, "no": true, "off": true}

// "" keeps def; everything but the false words is true.
func BoolINI(value string, def bool) bool {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return def
	}
	return !falseWords[strings.ToLower(trimmed)]
}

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

// A copy: changing it changes nothing.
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

func (f *INIFile) Set(section, key, value string) error {
	key = strings.ToLower(key)
	s := f.ensureSection(section)
	if _, exists := s.options[key]; !exists {
		s.order = append(s.order, key)
	}
	s.options[key] = value
	return nil
}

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

func (s *iniSection) setOrdered(key, value string) error {
	if _, exists := s.options[key]; !exists {
		s.order = append(s.order, key)
	}
	s.options[key] = value
	return nil
}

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

type iniParser struct {
	file    *INIFile
	current *iniSection
	lastKey string
}

// A repeated section or option is refused, never merged; an option before any header is an error.
func ParseINI(data []byte) (*INIFile, error) {
	p := iniParser{file: NewINI()}
	for i, raw := range strings.Split(string(data), "\n") {
		if err := p.readLine(i+1, strings.TrimRight(raw, "\r")); err != nil {
			return nil, err
		}
	}
	return p.file, nil
}

func (p *iniParser) readLine(lineNo int, line string) error {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, ";") {
		return nil
	}
	if strings.HasPrefix(trimmed, "[") {
		return p.readSectionHeader(lineNo, trimmed)
	}
	if line[0] == ' ' || line[0] == '\t' {
		return p.readContinuation(lineNo, trimmed)
	}
	return p.readOption(lineNo, trimmed)
}

func (p *iniParser) readSectionHeader(lineNo int, trimmed string) error {
	if !strings.HasSuffix(trimmed, "]") {
		return fmt.Errorf("line %d: unterminated section header %q", lineNo, trimmed)
	}
	name := strings.TrimSpace(trimmed[1 : len(trimmed)-1])
	if name == "" {
		return fmt.Errorf("line %d: empty section name", lineNo)
	}
	if p.file.HasSection(name) {
		return fmt.Errorf("line %d: section %q is declared twice", lineNo, name)
	}
	p.current = p.file.ensureSection(name)
	p.lastKey = ""
	return nil
}

func (p *iniParser) readContinuation(lineNo int, trimmed string) error {
	if p.current == nil || p.lastKey == "" {
		return fmt.Errorf("line %d: continuation outside any option", lineNo)
	}
	prev, _ := p.current.options[p.lastKey]
	_ = p.current.setOrdered(p.lastKey, prev+"\n"+trimmed)
	return nil
}

func (p *iniParser) readOption(lineNo int, trimmed string) error {
	if p.current == nil {
		return fmt.Errorf("line %d: option %q before any section header", lineNo, trimmed)
	}
	// The first `=` or `:` delimits the key: a value may hold the other sign.
	cut := strings.IndexAny(trimmed, "=:")
	if cut < 0 {
		return fmt.Errorf("line %d: %q is neither an option nor a section header", lineNo, trimmed)
	}
	key, value := trimmed[:cut], trimmed[cut+1:]
	key = strings.ToLower(strings.TrimSpace(key))
	if key == "" {
		return fmt.Errorf("line %d: empty option name", lineNo)
	}
	if _, exists := p.current.options[key]; exists {
		return fmt.Errorf("line %d: option %q is declared twice in this section", lineNo, key)
	}
	_ = p.current.setOrdered(key, strings.TrimSpace(value))
	p.lastKey = key
	return nil
}

// A setting removed before 1.0 (visum#123): a file that still holds it is refused, never read or ignored.
type RetiredSetting struct {
	Section     string
	Option      string
	Value       string // the refused value; "" refuses the option itself
	Replacement string
}

var RetiredSettings = []RetiredSetting{
	{Section: "general", Option: "lang", Replacement: "[general] language"},
	{Section: "notification", Option: "bridge_cmd", Replacement: "[bridge] cmd"},
	{Section: "notification", Option: "mode", Value: "commande", Replacement: "[notification] mode = command"},
}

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

// Section name kept as stored in assistant.ini: data, never prose.
const CollectSection = "collect"

type defaultEntries struct {
	section string
	options []struct{ key, value string }
}

// No secret here: the defaults hold nothing an owner is forced to guess.
var defaultSections = []defaultEntries{
	{"general", []struct{ key, value string }{
		{KeyTimezone, ""},
		{KeyLanguage, "en"},
		{KeyDefaultMark, "marquee"},
		{"default_country_code", ""},
	}},
	{SectionConnector, []struct{ key, value string }{{"module", "m365"}}},
	{SectionConnectors, []struct{ key, value string }{{KeyActive, ""}}},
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
		{KeyWakeupCommand, ""},
		{KeyTimeoutS, "30"},
		{KeyHourlyCap, "20"},
	}},
	{CollectSection, []struct{ key, value string }{
		{KeyStartHour, "8"}, {KeyEndHour, "20"}, {KeyWorkingDaysOnly, "1"},
		{"top_mails", "25"}, {KeyCalendarDays, "14"},
		{KeyTeamChannelDays, "14"}, {KeyTeamChannelIntervalMin, "5"},
		{KeyConversationSeconds, "15"}, {"conversation_minutes", "15"},
		{KeyReactionsPerPass, "2"}, {KeyReactionIntervalMin, "10"}, {KeyReactionDays, "14"},
	}},
	{SectionSearch, []struct{ key, value string }{
		{KeyActive, "1"},
		{"runtime", "~/.local/share/assistant/onnxruntime"},
		{KeyModelsDir, "~/.local/share/assistant/modeles"},
		{KeyModel, "multilingual-e5-small"},
		{"threads", "2"}, {"nice", "15"},
		{KeyBatch, "8"}, {"pause_ms", "100"},
		{KeyPassBudgetS, "20"},
		{"timeout_s", "120"},
	}},
	{"preflight", []struct{ key, value string }{
		{KeyJustInTimeQualification, "0"},
		{"collection_freshness_min", "60"},
	}},
	{SectionLearning, []struct{ key, value string }{
		{KeyIntervalDays, "3"},
		{KeyWindowDays, "30"},
		{KeyCap, "5"},
		{KeyCooldownDays, "14"},
	}},
	{"mail", []struct{ key, value string }{
		{KeyNeverWrite, ""},
		{KeyForbiddenExtensions, "exe,bat,cmd,com,scr,msi,ps1,vbs,jar,dll,lnk,apk"},
	}},
	{"gmail", []struct{ key, value string }{{KeyCalendars, "*"}}},
}

// Under Windows the semantic search is cut: it runs a child process only on Linux and macOS.
func DefaultINI(system System) *INIFile {
	return DefaultINIWithEnv(system, nil, "")
}

func DefaultINIWithEnv(system System, env map[string]string, home string) *INIFile {
	f := NewINI()
	for _, d := range defaultSections {
		s := f.ensureSection(d.section)
		for _, opt := range d.options {
			_ = s.setOrdered(opt.key, opt.value)
		}
	}
	base := f.ensureSection(SectionDatabase)
	chemin := "~/.local/state/assistant/assistant.db"
	if system == SystemWindows {
		chemin = DatabasePath(system, env, home)
	}
	_ = base.setOrdered(KeyPath, chemin)
	if system == SystemWindows {
		recherche := f.section(SectionSearch)
		_ = recherche.setOrdered(KeyActive, "0")
	}
	return f
}

// Nothing of the workstation is carried over: a real configuration cannot make a real account join the trial base.
// Only the language and the zone stay.
func DemoINI(lang, timezone string) *INIFile {
	f := DefaultINI(SystemLinux)
	_ = f.Set("general", KeyLanguage, lang)
	_ = f.Set("general", KeyTimezone, timezone)
	_ = f.Set(SectionConnector, "module", "demo")
	_ = f.Set(SectionConnectors, KeyActive, "")
	_ = f.Set(SectionSearch, KeyActive, "0")
	return f
}
