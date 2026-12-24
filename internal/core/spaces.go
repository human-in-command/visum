// The relational ontology as the pure core sees it (ported from `assistant/noyau/espaces.py`): spaces and
// accounts read from `[espace.<slug>]` and `[compte.<slug>]` of the configuration, fully backward
// compatible with the single-connector shapes (`[connecteur] module`, `[connecteurs] actifs`), the
// collection window, the canonical tool of a channel, the account an item came through, and the CLI
// filters. Pure: a parsed configuration in, named values out.

package core

import (
	"fmt"
	"strconv"
	"strings"
)

// SpaceCategories is the closed list of space categories (`CATEGORIES_ESPACE`).
var SpaceCategories = []string{"perso", "pro", "autre"}

// LegacyConnector is the connector a configuration that names none is read as: Microsoft 365, the first connector
// Visum shipped. Only the legacy readings use it (a section without `provider`, a configuration without `module`), and
// they say so in a warning.
const LegacyConnector = "m365"

// SendModes is the closed list of send modes (`MODES_ENVOI`).
var SendModes = []string{"brouillon", "direct"}

// ToolsByProvider is the canonical tool names a connector answers (`OUTILS_PAR_PROVIDER`), derived from the
// declarations of core.ConnectorCatalog: each connector's tools, mailbox first, without repeats.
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

// Espace is one space of the configuration. HourStart, HourEnd and WeekdaysOnly are the space's own
// window overrides: nil when the space says nothing and the general window holds.
type Espace struct {
	Slug         string
	Name         string
	Category     string
	Active       bool
	HourStart    *int
	HourEnd      *int
	WeekdaysOnly *bool
}

// Compte is one account of the configuration. Identity, CredFolder, Agendas and ChatsNotes are "" when
// the account says nothing (the Python None).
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
	Parts      AccountParts // the levels chosen for its parts, empty when the section says nothing
	PartsError error        // a level key that cannot be read: it stops the writes of this connector alone
}

// SpaceAccounts is the answer of ReadSpaces: the spaces (in file order, then any implicit one) and the
// accounts (in file order).
type SpaceAccounts struct {
	Spaces   []Espace
	Accounts []Compte
}

// intINIOpt reads an optional whole number: nil when the value is absent or blank, an error when it is
// present but unreadable (`_int_ini_opt`).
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

// parseINIInt reads a whole number as the Python `int()` does on a trimmed string.
func parseINIInt(v string) (int, error) {
	n, err := strconv.Atoi(v)
	if err != nil {
		return 0, fmt.Errorf("%q is not a whole number", v)
	}
	return n, nil
}

// CollectionWindow is the general collection window (`fenetre`): the collection section's start and end
// hours and working-days key, the defaults when the file says nothing.
func CollectionWindow(f *INIFile) (start, end int, weekdaysOnly bool, err error) {
	startOpt, err := intINIOpt(f, CollectSection, "heure_debut")
	if err != nil {
		return 0, 0, false, err
	}
	endOpt, err := intINIOpt(f, CollectSection, "heure_fin")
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
	weekdaysOnly = BoolINI(f.Opt(CollectSection, "jours_ouvres_seulement"), true)
	return start, end, weekdaysOnly, nil
}

// ToolFor derives the canonical tool name from a connector and a channel type (`outil_de`): the tool the
// connector's descriptor declares for that kind of channel. A name the catalog does not know is its own tool.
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

// capitalize answers the slug with its first rune upper-cased (`str.capitalize`), the shape of an
// implicit space's name.
func capitalize(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// defaultSpace is the implicit space of an account whose space is not declared.
func defaultSpace(slug string) Espace {
	return Espace{Slug: slug, Name: capitalize(slug), Category: "pro", Active: true}
}

// ReadSpaces extracts the spaces and accounts of a configuration (`lire_config`), fully backward
// compatible: `[espace.*]`/`[compte.*]` sections win when any exists; otherwise a `defaut` space (pro)
// holds one account per active provider of `[connecteurs] actifs` (or `[connecteur] module`).
func ReadSpaces(f *INIFile) (SpaceAccounts, error) {
	out := SpaceAccounts{}
	espaces := map[string]int{} // slug -> index in out.Spaces
	addSpace := func(e Espace) {
		if _, seen := espaces[e.Slug]; !seen {
			espaces[e.Slug] = len(out.Spaces)
			out.Spaces = append(out.Spaces, e)
		}
	}

	for _, section := range f.Sections() {
		slug, ok := strings.CutPrefix(section, "espace.")
		slug = strings.TrimSpace(slug)
		if !ok || slug == "" {
			continue
		}
		cat := strings.ToLower(strings.TrimSpace(orDefault(f.Opt(section, "categorie"), "pro")))
		if !containsString(SpaceCategories, cat) {
			return out, fmt.Errorf("space %q: unknown category %q (expected one of %s)",
				slug, cat, strings.Join(SpaceCategories, "|"))
		}
		e := Espace{
			Slug:     slug,
			Name:     orDefault(strings.TrimSpace(f.Opt(section, "nom")), slug),
			Category: cat,
			Active:   BoolINI(f.Opt(section, "actif"), true),
		}
		var err error
		if e.HourStart, err = intINIOpt(f, section, "heure_debut"); err != nil {
			return out, err
		}
		if e.HourEnd, err = intINIOpt(f, section, "heure_fin"); err != nil {
			return out, err
		}
		if jo := strings.TrimSpace(f.Opt(section, "jours_ouvres_seulement")); jo != "" {
			b := BoolINI(jo, true)
			e.WeekdaysOnly = &b
		}
		addSpace(e)
	}

	for _, section := range f.Sections() {
		slug, ok := strings.CutPrefix(section, "compte.")
		slug = strings.TrimSpace(slug)
		if !ok || slug == "" {
			continue
		}
		espSlug := orDefault(strings.TrimSpace(f.Opt(section, "espace")), "defaut")
		if _, seen := espaces[espSlug]; !seen {
			addSpace(defaultSpace(espSlug))
		}
		provider := accountProvider(f, section)
		sendDefault := "brouillon"
		if d, ok := ConnectorDescriptorOf(provider); ok && d.DirectSend {
			sendDefault = "direct"
		}
		sendMode := strings.ToLower(orDefault(strings.TrimSpace(f.Opt(section, "envoi_mode")), sendDefault))
		if !containsString(SendModes, sendMode) {
			return out, fmt.Errorf("account %q: unknown send mode %q (expected one of %s)",
				slug, sendMode, strings.Join(SendModes, "|"))
		}
		parts, perr := readAccountParts(f, section, slug, provider)
		if perr != nil {
			parts = AccountParts{}
		}
		out.Accounts = append(out.Accounts, Compte{
			Parts:      parts,
			PartsError: perr,
			Slug:       slug,
			Space:      espSlug,
			Provider:   provider,
			Identity:   strings.TrimSpace(f.Opt(section, "identifiant")),
			SendMode:   sendMode,
			Active:     BoolINI(f.Opt(section, "actif"), true),
			CredFolder: strings.TrimSpace(f.Opt(section, "dossier")),
			Agendas:    strings.TrimSpace(f.Opt(section, "agendas")),
			ChatsNotes: strings.TrimSpace(f.Opt(section, "chats_notes")),
		})
	}

	if len(out.Accounts) == 0 {
		if _, seen := espaces["defaut"]; !seen {
			addSpace(Espace{Slug: "defaut", Name: "Default", Category: "pro", Active: true})
		}
		actifsCSV := strings.TrimSpace(f.Opt("connecteurs", "actifs"))
		providers := []string{}
		if actifsCSV != "" {
			for _, p := range strings.Split(actifsCSV, ",") {
				if p = strings.TrimSpace(p); p != "" {
					providers = append(providers, p)
				}
			}
		} else {
			providers = append(providers, strings.TrimSpace(orDefault(f.Opt("connecteur", "module"), LegacyConnector)))
		}
		seen := map[string]bool{}
		for _, prov := range providers {
			if seen[prov] {
				continue
			}
			seen[prov] = true
			c := Compte{
				Slug: prov, Space: "defaut", Provider: prov, Active: true,
				SendMode: "brouillon",
			}
			if d, ok := ConnectorDescriptorOf(prov); ok && d.DirectSend {
				c.SendMode = "direct"
			}
			if prov == "gmail" {
				c.Agendas = orDefault(f.Opt("gmail", "agendas"), "*")
			}
			out.Accounts = append(out.Accounts, c)
		}
	}
	return out, nil
}

// accountProvider is the connector of an account section. A section that names no provider is read as
// LegacyConnector, the legacy reading that LegacyProviderWarnings reports.
func accountProvider(f *INIFile, section string) string {
	return orDefault(strings.TrimSpace(f.Opt(section, "provider")), LegacyConnector)
}

// LegacyProviderWarnings words, one per account section, a section that names no provider: it is read as
// LegacyConnector, and the owner is told so once. Pure: a parsed configuration in, sentences out.
func LegacyProviderWarnings(f *INIFile, path string, tr *Translator) []string {
	var out []string
	for _, section := range f.Sections() {
		slug, ok := strings.CutPrefix(section, "compte.")
		slug = strings.TrimSpace(slug)
		if !ok || slug == "" || strings.TrimSpace(f.Opt(section, "provider")) != "" {
			continue
		}
		out = append(out, tr.T("warn.config.provider_absent", StringParam("compte", slug), StringParam("chemin", path)))
	}
	return out
}

// CalendarsOf is the calendar filter of an account's pass: the account's own agendas; else, for a Gmail account
// only, the legacy `[gmail] agendas` setting (legacyGmail); else every calendar ("*"). A Microsoft 365 account never
// inherits the Gmail setting. Pure.
func CalendarsOf(account Compte, legacyGmail string) string {
	if account.Agendas != "" {
		return account.Agendas
	}
	if account.Provider == "gmail" {
		return legacyGmail
	}
	return "*"
}

// orDefault answers v when it is not blank, def otherwise.
func orDefault(v, def string) string {
	if strings.TrimSpace(v) != "" {
		return v
	}
	return def
}

// containsString reports whether the list holds the value.
func containsString(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}

// AccountFor is the configured account an item of this provider came through (`compte_vise`, visum#159):
// the one of this slug, else the only one of the provider; nil when nothing says (no account, or several
// of the provider and no slug).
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

// AccountFilter is the CLI filters of the account selection (`filtrer_comptes`): each empty filter holds
// for every account.
type AccountFilter struct {
	Space     string
	Category  string
	Account   string
	Tool      string
	Connector string
}

// FilterAccounts filters accounts by the CLI options (`filtrer_comptes`): only the active ones by default,
// each non-empty filter must hold. SpacesBySlug is the spaces as ReadSpaces returned them.
func FilterAccounts(accounts []Compte, spacesBySlug map[string]Espace, filter AccountFilter, activeOnly bool) []Compte {
	fSpace := strings.ToLower(strings.TrimSpace(filter.Space))
	fCat := strings.ToLower(strings.TrimSpace(filter.Category))
	fCpt := strings.ToLower(strings.TrimSpace(filter.Account))
	fTool := strings.ToLower(strings.TrimSpace(filter.Tool))
	fCon := strings.ToLower(strings.TrimSpace(filter.Connector))
	out := []Compte{}
	for _, c := range accounts {
		esp, known := spacesBySlug[c.Space]
		if !known {
			esp = Espace{Slug: c.Space, Category: "pro", Active: true}
		}
		if activeOnly && (!c.Active || !esp.Active) {
			continue
		}
		if fSpace != "" && !strings.EqualFold(c.Space, fSpace) && !strings.EqualFold(esp.Name, fSpace) {
			continue
		}
		if fCat != "" && !strings.EqualFold(esp.Category, fCat) {
			continue
		}
		if fCpt != "" && !strings.EqualFold(c.Slug, fCpt) && !strings.EqualFold(c.Identity, fCpt) {
			continue
		}
		if fCon != "" && !strings.EqualFold(c.Provider, fCon) && !strings.EqualFold(c.Slug, fCon) {
			continue
		}
		if fTool != "" {
			tools, known := ToolsByProvider[strings.ToLower(c.Provider)]
			if !known {
				tools = []string{strings.ToLower(c.Provider)}
			}
			if !containsString(tools, fTool) {
				continue
			}
		}
		out = append(out, c)
	}
	return out
}

// SpaceRecord is one stored space row for pure reference resolution.
type SpaceRecord struct {
	ID       int64
	Slug     string
	Name     string
	Category string
	Active   bool
}

// IsAllDigits reports whether text is a non-empty run of ASCII digits.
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

// ResolveSpaceRef resolves a space reference (numeric id, slug, or name) against stored space records.
// Numeric ids match first; otherwise exact slug, case-insensitive slug, then case-insensitive name.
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

// HasActiveSpace reports whether any active configured space matches ref by slug or name (case-insensitive).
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
