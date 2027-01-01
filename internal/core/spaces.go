package core

import (
	"fmt"
	"strconv"
	"strings"
)

var SpaceCategories = []string{"perso", "pro", "autre"}

// The default for a section that names no provider; the legacy readings warn about it.
const LegacyConnector = "m365"

var SendModes = []string{"brouillon", "direct"}

var ToolsByProvider = toolsByProvider()

func toolsByProvider() map[string][]string {
	out := map[string][]string{}
	for _, d := range ConnectorCatalog {
		var tools []string
		for _, tool := range []string{d.Tools.Mail, d.Tools.Other, d.Tools.Agenda} {
			if tool != "" && !containsString(tools, tool) {
				tools = append(tools, tool)
			}
		}
		out[d.Name] = tools
	}
	return out
}

// HourStart, HourEnd and WeekdaysOnly are nil when the space says nothing: the general window holds.
type Espace struct {
	Slug         string
	Name         string
	Category     string
	Active       bool
	HourStart    *int
	HourEnd      *int
	WeekdaysOnly *bool
}

// Identity, CredFolder, Agendas and ChatsNotes are "" when the account says nothing.
type Compte struct {
	Slug       string
	Space      string
	Provider   string
	Identity   string
	SendMode   string
	Active     bool
	CredFolder string
	Agendas    string
	ChatsNotes string
	Parts      AccountParts // empty when the section says nothing
	PartsError error        // a level key that cannot be read: it stops the writes of this connector alone
}

type SpaceAccounts struct {
	Spaces   []Espace
	Accounts []Compte
}

// nil when the value is absent or blank; a present but unreadable value is an error.
func intINIOpt(f *INIFile, section, key string) (*int, error) {
	v := strings.TrimSpace(f.Opt(section, key))
	if v == "" {
		return nil, nil
	}
	n, err := parseINIInt(v)
	if err != nil {
		return nil, fmt.Errorf("[%s] %s: %w", section, key, err)
	}
	return &n, nil
}

func parseINIInt(v string) (int, error) {
	n, err := strconv.Atoi(v)
	if err != nil {
		return 0, fmt.Errorf("%q is not a whole number", v)
	}
	return n, nil
}

func CollectionWindow(f *INIFile) (start, end int, weekdaysOnly bool, err error) {
	startOpt, err := intINIOpt(f, CollectSection, KeyStartHour)
	if err != nil {
		return 0, 0, false, err
	}
	endOpt, err := intINIOpt(f, CollectSection, KeyEndHour)
	if err != nil {
		return 0, 0, false, err
	}
	start, end = 8, 20
	if startOpt != nil {
		start = *startOpt
	}
	if endOpt != nil {
		end = *endOpt
	}
	weekdaysOnly = BoolINI(f.Opt(CollectSection, KeyWorkingDaysOnly), true)
	return start, end, weekdaysOnly, nil
}

func ToolFor(provider, channelType string) string {
	p := strings.ToLower(strings.TrimSpace(provider))
	t := strings.ToLower(strings.TrimSpace(channelType))
	if d, ok := ChatDescriptorOf(p); ok {
		return d.Tools.For(t)
	}
	if p != "" {
		return p
	}
	return "autre"
}

func capitalize(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

func defaultSpace(slug string) Espace {
	return Espace{Slug: slug, Name: capitalize(slug), Category: "pro", Active: true}
}

// The [space.*] and [account.*] sections win over the legacy keys whenever any exists.
func ReadSpaces(f *INIFile) (SpaceAccounts, error) {
	out := SpaceAccounts{}
	espaces := map[string]int{}
	addSpace := func(e Espace) {
		if _, seen := espaces[e.Slug]; !seen {
			espaces[e.Slug] = len(out.Spaces)
			out.Spaces = append(out.Spaces, e)
		}
	}

	if err := readSpaceSections(f, addSpace); err != nil {
		return out, err
	}
	accounts, err := readAccountSections(f, espaces, addSpace)
	if err != nil {
		return out, err
	}
	out.Accounts = accounts

	if len(out.Accounts) == 0 {
		out.Accounts = readLegacyAccounts(f, espaces, addSpace)
	}
	return out, nil
}

func readSpaceSections(f *INIFile, addSpace func(Espace)) error {
	for _, section := range f.Sections() {
		slug, ok := strings.CutPrefix(section, SectionSpace+".")
		slug = strings.TrimSpace(slug)
		if !ok || slug == "" {
			continue
		}
		e, err := parseSpaceSection(f, section, slug)
		if err != nil {
			return err
		}
		addSpace(e)
	}
	return nil
}

func parseSpaceSection(f *INIFile, section, slug string) (Espace, error) {
	cat := strings.ToLower(strings.TrimSpace(orDefault(f.Opt(section, KeyCategory), "pro")))
	if !containsString(SpaceCategories, cat) {
		return Espace{}, fmt.Errorf("space %q: unknown category %q (expected one of %s)",
			slug, cat, fileWords("espace", "categorie", SpaceCategories...))
	}
	e := Espace{
		Slug:     slug,
		Name:     orDefault(strings.TrimSpace(f.Opt(section, KeyName)), slug),
		Category: cat,
		Active:   BoolINI(f.Opt(section, KeyActive), true),
	}
	var err error
	if e.HourStart, err = intINIOpt(f, section, KeyStartHour); err != nil {
		return Espace{}, err
	}
	if e.HourEnd, err = intINIOpt(f, section, KeyEndHour); err != nil {
		return Espace{}, err
	}
	if jo := strings.TrimSpace(f.Opt(section, KeyWorkingDaysOnly)); jo != "" {
		b := BoolINI(jo, true)
		e.WeekdaysOnly = &b
	}
	return e, nil
}

func readAccountSections(f *INIFile, espaces map[string]int, addSpace func(Espace)) ([]Compte, error) {
	var accounts []Compte
	for _, section := range f.Sections() {
		slug, ok := strings.CutPrefix(section, SectionAccount+".")
		slug = strings.TrimSpace(slug)
		if !ok || slug == "" {
			continue
		}
		c, err := parseAccountSection(f, section, slug, espaces, addSpace)
		if err != nil {
			return nil, err
		}
		accounts = append(accounts, c)
	}
	return accounts, nil
}

func parseAccountSection(f *INIFile, section, slug string, espaces map[string]int, addSpace func(Espace)) (Compte, error) {
	espSlug := orDefault(strings.TrimSpace(f.Opt(section, KeySpace)), "defaut")
	if _, seen := espaces[espSlug]; !seen {
		addSpace(defaultSpace(espSlug))
	}
	provider := accountProvider(f, section)
	sendMode := strings.ToLower(orDefault(strings.TrimSpace(f.Opt(section, KeySendMode)), defaultSendMode(provider)))
	if !containsString(SendModes, sendMode) {
		return Compte{}, fmt.Errorf("account %q: unknown send mode %q (expected one of %s)",
			slug, sendMode, fileWords("compte", "envoi_mode", SendModes...))
	}
	parts, perr := readAccountParts(f, section, slug, provider)
	if perr != nil {
		parts = AccountParts{}
	}
	return Compte{
		Parts:      parts,
		PartsError: perr,
		Slug:       slug,
		Space:      espSlug,
		Provider:   provider,
		Identity:   strings.TrimSpace(f.Opt(section, KeyIdentifier)),
		SendMode:   sendMode,
		Active:     BoolINI(f.Opt(section, KeyActive), true),
		CredFolder: strings.TrimSpace(f.Opt(section, KeyFolder)),
		Agendas:    strings.TrimSpace(f.Opt(section, KeyCalendars)),
		ChatsNotes: strings.TrimSpace(f.Opt(section, KeyNotesChats)),
	}, nil
}

func defaultSendMode(provider string) string {
	if d, ok := ConnectorDescriptorOf(provider); ok && d.DirectSend {
		return "direct"
	}
	return "brouillon"
}

func readLegacyAccounts(f *INIFile, espaces map[string]int, addSpace func(Espace)) []Compte {
	if _, seen := espaces["defaut"]; !seen {
		addSpace(Espace{Slug: "defaut", Name: "Default", Category: "pro", Active: true})
	}
	var accounts []Compte
	seen := map[string]bool{}
	for _, prov := range legacyProviders(f) {
		if seen[prov] {
			continue
		}
		seen[prov] = true
		c := Compte{
			Slug:     prov,
			Space:    "defaut",
			Provider: prov,
			Active:   true,
			SendMode: defaultSendMode(prov),
		}
		if prov == "gmail" {
			c.Agendas = orDefault(f.Opt("gmail", KeyCalendars), "*")
		}
		accounts = append(accounts, c)
	}
	return accounts
}

func legacyProviders(f *INIFile) []string {
	actifsCSV := strings.TrimSpace(f.Opt(SectionConnectors, KeyActive))
	if actifsCSV == "" {
		return []string{strings.TrimSpace(orDefault(f.Opt(SectionConnector, "module"), LegacyConnector))}
	}
	var providers []string
	for _, p := range strings.Split(actifsCSV, ",") {
		if p = strings.TrimSpace(p); p != "" {
			providers = append(providers, p)
		}
	}
	return providers
}

func accountProvider(f *INIFile, section string) string {
	return orDefault(strings.TrimSpace(f.Opt(section, "provider")), LegacyConnector)
}

func LegacyProviderWarnings(f *INIFile, path string, tr *Translator) []string {
	var out []string
	for _, section := range f.Sections() {
		slug, ok := strings.CutPrefix(section, SectionAccount+".")
		slug = strings.TrimSpace(slug)
		if !ok || slug == "" || strings.TrimSpace(f.Opt(section, "provider")) != "" {
			continue
		}
		out = append(out, tr.T("warn.config.provider_absent", StringParam("compte", slug), StringParam("chemin", path)))
	}
	return out
}

// "*" means every calendar; a Microsoft 365 account never inherits the Gmail setting.
func CalendarsOf(account Compte, legacyGmail string) string {
	if account.Agendas != "" {
		return account.Agendas
	}
	if account.Provider == "gmail" {
		return legacyGmail
	}
	return "*"
}

func orDefault(v, def string) string {
	if strings.TrimSpace(v) != "" {
		return v
	}
	return def
}

func containsString(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}

// nil when nothing says: no account, or several of the provider and no slug. (visum#159)
func AccountFor(accounts []Compte, provider, slug string) *Compte {
	var ofProvider []*Compte
	for i := range accounts {
		if accounts[i].Provider == provider {
			ofProvider = append(ofProvider, &accounts[i])
		}
	}
	for _, c := range ofProvider {
		if c.Slug == slug {
			return c
		}
	}
	if len(ofProvider) == 1 {
		return ofProvider[0]
	}
	return nil
}

// An empty filter holds for every account.
type AccountFilter struct {
	Space     string
	Category  string
	Account   string
	Tool      string
	Connector string
}

func FilterAccounts(accounts []Compte, spacesBySlug map[string]Espace, filter AccountFilter, activeOnly bool) []Compte {
	wanted := filter.normalized()
	out := []Compte{}
	for _, c := range accounts {
		esp, known := spacesBySlug[c.Space]
		if !known {
			esp = Espace{Slug: c.Space, Category: "pro", Active: true}
		}
		if activeOnly && (!c.Active || !esp.Active) {
			continue
		}
		if wanted.holds(c, esp) {
			out = append(out, c)
		}
	}
	return out
}

func (f AccountFilter) normalized() AccountFilter {
	fold := func(value string) string { return strings.ToLower(strings.TrimSpace(value)) }
	return AccountFilter{Space: fold(f.Space), Category: fold(f.Category), Account: fold(f.Account),
		Tool: fold(f.Tool), Connector: fold(f.Connector)}
}

func (f AccountFilter) holds(c Compte, esp Espace) bool {
	if f.Space != "" && !strings.EqualFold(c.Space, f.Space) && !strings.EqualFold(esp.Name, f.Space) {
		return false
	}
	if f.Category != "" && !strings.EqualFold(esp.Category, f.Category) {
		return false
	}
	if f.Account != "" && !strings.EqualFold(c.Slug, f.Account) && !strings.EqualFold(c.Identity, f.Account) {
		return false
	}
	if f.Connector != "" && !strings.EqualFold(c.Provider, f.Connector) && !strings.EqualFold(c.Slug, f.Connector) {
		return false
	}
	return f.Tool == "" || providerHasTool(c.Provider, f.Tool)
}

func providerHasTool(provider, tool string) bool {
	tools, known := ToolsByProvider[strings.ToLower(provider)]
	if !known {
		tools = []string{strings.ToLower(provider)}
	}
	return containsString(tools, tool)
}

type SpaceRecord struct {
	ID       int64
	Slug     string
	Name     string
	Category string
	Active   bool
}

func IsAllDigits(text string) bool {
	if text == "" {
		return false
	}
	for i := 0; i < len(text); i++ {
		if text[i] < '0' || text[i] > '9' {
			return false
		}
	}
	return true
}

func ResolveSpaceRef(spaces []SpaceRecord, ref string) []SpaceRecord {
	trimmed := strings.TrimSpace(ref)
	if trimmed == "" {
		return nil
	}
	if IsAllDigits(trimmed) {
		if id, err := strconv.ParseInt(trimmed, 10, 64); err == nil {
			for _, s := range spaces {
				if s.ID == id {
					return []SpaceRecord{s}
				}
			}
		}
	}
	var exact, foldSlug, foldName []SpaceRecord
	for _, s := range spaces {
		if s.Slug == trimmed {
			exact = append(exact, s)
		}
		if strings.EqualFold(s.Slug, trimmed) {
			foldSlug = append(foldSlug, s)
		}
		if strings.EqualFold(s.Name, trimmed) {
			foldName = append(foldName, s)
		}
	}
	switch {
	case len(exact) > 0:
		return exact
	case len(foldSlug) > 0:
		return foldSlug
	case len(foldName) > 0:
		return foldName
	default:
		return nil
	}
}

func HasActiveSpace(spaces []Espace, ref string) bool {
	trimmed := strings.TrimSpace(ref)
	if trimmed == "" {
		return false
	}
	for _, s := range spaces {
		if !s.Active {
			continue
		}
		if strings.EqualFold(s.Slug, trimmed) || strings.EqualFold(s.Name, trimmed) {
			return true
		}
	}
	return false
}
