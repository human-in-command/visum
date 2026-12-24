// Warns only, never refuses: the loader ignores an unknown section or key silently.

package core

import (
	"sort"
	"strings"
)

type UnknownSetting struct {
	Section string
	Key     string
	// "" when none is close.
	Suggestion string
}

var extraKnownKeys = map[string][]string{
	"general": {SettingAccessMode},
	// No built-in default: they follow the accounts (notification_mode.go).
	"notification": {"mode", SettingWakeDetach},
	CollectSection: {"chats_notes"},
	"base":         {"chemin"},
	"routage":      {"routeur", "repli", "commande", "commande_projets", "delai_s", "dossiers", "poste_principal"}, //nolint:misspell // existing assistant.ini names
	"welcome":      {"extra_file"},
}

var dynamicSections = map[string][]string{
	"espace": {"nom", "categorie", "actif", "heure_debut", "heure_fin", "jours_ouvres_seulement",
		"qualification_a_chaud", "chats_notes"},
	"compte": {"espace", "provider", "identifiant", "envoi_mode", "actif", "dossier", "agendas", "chats_notes",
		"heure_debut", "heure_fin", "jours_ouvres_seulement", "qualification_a_chaud",
		string(PartMail), string(PartCalendar), string(PartChat)},
}

var keyAliases = map[string]map[string]string{
	"notification": {
		"command": "commande_reveil", "wake_command": "commande_reveil", "wake_cmd": "commande_reveil",
		"wakeup_command": "commande_reveil", "commande": "commande_reveil", "cmd": "commande_reveil",
		"timeout": "delai_s", "timeout_s": "delai_s", "delay_s": "delai_s",
		"hourly_cap": "plafond_heure", "max_per_hour": "plafond_heure",
	},
	"bridge": {
		"command": "cmd", "commande": "cmd", "timeout": "timeout_s",
		"owner_thread": "owner_channel", "owner_chat": "owner_channel", "owner": "owner_author",
		"author": "owner_author", "thread": "owner_channel",
	},
	"general": {"language": "langue", "lang": "langue", "timezone": "fuseau", "tz": "fuseau"},
}

var sectionAliases = map[string]string{
	"notifications": "notification", "notify": "notification", "wakeup": "notification",
	"language": "general", "settings": "general",
	"space": "espace", "spaces": "espace", "account": "compte", "accounts": "compte",
	"collect": CollectSection, "collection": CollectSection,
	"search": "recherche", "learning": "apprentissage", "connector": "connecteur", "connectors": "connecteurs",
	"checkpoint": "checkpoints", "routing": "routage", //nolint:misspell // existing assistant.ini section name
}

func knownSettings() map[string]map[string]bool {
	out := map[string]map[string]bool{}
	add := func(section string, keys ...string) {
		if out[section] == nil {
			out[section] = map[string]bool{}
		}
		for _, key := range keys {
			out[section][key] = true
		}
	}
	for _, d := range defaultSections {
		add(d.section)
		for _, opt := range d.options {
			add(d.section, opt.key)
		}
	}
	for section, keys := range extraKnownKeys {
		add(section, keys...)
	}
	return out
}

func UnknownSettings(f *INIFile) []UnknownSetting {
	known := knownSettings()
	out := []UnknownSetting{}
	for _, section := range f.Sections() {
		if keys, fixed := known[section]; fixed {
			out = append(out, unknownFixedKeys(f, section, keys)...)
			continue
		}
		if found, dynamic := unknownDynamicKeys(f, section); dynamic {
			out = append(out, found...)
			continue
		}
		out = append(out, UnknownSetting{Section: section, Suggestion: suggestSection(section, known)})
	}
	return out
}

func unknownFixedKeys(f *INIFile, section string, keys map[string]bool) []UnknownSetting {
	out := []UnknownSetting{}
	for _, key := range sortedOptionKeys(f, section) {
		if !keys[key] {
			out = append(out, UnknownSetting{Section: section, Key: key, Suggestion: suggestKey(section, key, keys)})
		}
	}
	return out
}

// false when the section is not a space or an account with a slug.
func unknownDynamicKeys(f *INIFile, section string) ([]UnknownSetting, bool) {
	nature, slug, dotted := strings.Cut(section, ".")
	keys, dynamic := dynamicSections[nature]
	if !dotted || strings.TrimSpace(slug) == "" || !dynamic {
		return nil, false
	}
	out := []UnknownSetting{}
	for _, key := range sortedOptionKeys(f, section) {
		if !strings.HasPrefix(key, CheckpointPrefix) && !containsString(keys, key) {
			out = append(out, UnknownSetting{Section: section, Key: key, Suggestion: suggestDynamicKey(section, key, keys)})
		}
	}
	return out, true
}

func sortedOptionKeys(f *INIFile, section string) []string {
	s := f.section(section)
	if s == nil {
		return nil
	}
	return append([]string(nil), s.order...)
}

func suggestKey(section, key string, keys map[string]bool) string {
	if alias, ok := keyAliases[section][key]; ok && keys[alias] {
		return "[" + section + "] " + alias
	}
	names := make([]string, 0, len(keys))
	for name := range keys {
		names = append(names, name)
	}
	sort.Strings(names)
	if near := closest(key, names); near != "" {
		return "[" + section + "] " + near
	}
	return ""
}

func suggestDynamicKey(section, key string, keys []string) string {
	if near := closest(key, keys); near != "" {
		return "[" + section + "] " + near
	}
	return ""
}

func suggestSection(section string, known map[string]map[string]bool) string {
	name, slug, dotted := strings.Cut(section, ".")
	lowered := strings.ToLower(name)
	if alias, ok := sectionAliases[lowered]; ok {
		if dotted {
			return "[" + alias + "." + slug + "]"
		}
		return "[" + alias + "]"
	}
	names := []string{}
	for fixed := range known {
		names = append(names, fixed)
	}
	if dotted {
		names = []string{"espace", "compte"}
	}
	sort.Strings(names)
	if near := closest(lowered, names); near != "" {
		if dotted {
			return "[" + near + "." + slug + "]"
		}
		return "[" + near + "]"
	}
	return ""
}

// "" when none is close.
func closest(name string, candidates []string) string {
	limit := 2
	if len([]rune(name)) <= 4 {
		limit = 1
	}
	best, bestDistance := "", limit+1
	for _, candidate := range candidates {
		if d := editDistance(name, candidate); d < bestDistance {
			best, bestDistance = candidate, d
		}
	}
	return best
}

func editDistance(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	prev := make([]int, len(rb)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(ra); i++ {
		cur := make([]int, len(rb)+1)
		cur[0] = i
		for j := 1; j <= len(rb); j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev = cur
	}
	return prev[len(rb)]
}

func UnknownSettingWarnings(found []UnknownSetting, path string, tr *Translator) []string {
	out := make([]string, 0, len(found))
	for _, u := range found {
		params := []Param{StringParam("section", u.Section), StringParam("cle", u.Key),
			StringParam("chemin", path), StringParam("proche", u.Suggestion)}
		key := "warn.config.cle_inconnue"
		if u.Key == "" {
			key = "warn.config.section_inconnue"
		}
		if u.Suggestion != "" {
			key += "_proche"
		}
		out = append(out, tr.T(key, params...))
	}
	return out
}
