// The check of an `assistant.ini` against what Visum reads: a section or a key that nothing reads is ignored
// silently by the loader, so a wrong guess gets no answer. This file names them, with the known key the owner
// probably meant when one is close. It only warns, never refuses. Pure: a file in, findings out.

package core

import (
	"sort"
	"strings"
)

// UnknownSetting is a section (Key empty) or a key of a section that Visum reads nowhere.
type UnknownSetting struct {
	Section string
	Key     string
	// Suggestion is the known section or key probably meant, spelled as the file spells it ("" when none is close):
	// `[bridge]`, or `[notification] commande_reveil`.
	Suggestion string
}

// extraKnownKeys are the keys some code reads that the built-in defaults do not hold.
var extraKnownKeys = map[string][]string{
	"general": {SettingAccessMode},
	// `mode` and `chats_notes` have no built-in default any more: they follow the accounts (notification_mode.go).
	"notification": {"mode", SettingWakeDetach},
	CollectSection: {"chats_notes"},
	"base":         {"chemin"},
	"routage":      {"routeur", "repli", "commande", "commande_projets", "delai_s", "dossiers", "poste_principal"}, //nolint:misspell // existing assistant.ini names
	"welcome":      {"extra_file"},
}

// dynamicSections are the sections whose name carries a slug (`[espace.perso]`, `[compte.mail-perso]`) and the keys
// they may hold: those of a space or an account, the per-space values of the settings, and the `checkpoint_*`
// overrides.
var dynamicSections = map[string][]string{
	"espace": {"nom", "categorie", "actif", "heure_debut", "heure_fin", "jours_ouvres_seulement",
		"qualification_a_chaud", "chats_notes"},
	"compte": {"espace", "provider", "identifiant", "envoi_mode", "actif", "dossier", "agendas", "chats_notes",
		"heure_debut", "heure_fin", "jours_ouvres_seulement", "qualification_a_chaud",
		string(PartMail), string(PartCalendar), string(PartChat)},
}

// keyAliases are the guesses an English reader makes, by section: the key the file really uses.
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

// sectionAliases are the guesses of a section name: the section the file really uses.
var sectionAliases = map[string]string{
	"notifications": "notification", "notify": "notification", "wakeup": "notification",
	"language": "general", "settings": "general",
	"space": "espace", "spaces": "espace", "account": "compte", "accounts": "compte",
	"collect": CollectSection, "collection": CollectSection,
	"search": "recherche", "learning": "apprentissage", "connector": "connecteur", "connectors": "connecteurs",
	"checkpoint": "checkpoints", "routing": "routage", //nolint:misspell // existing assistant.ini section name
}

// knownSettings is every section with a fixed name and the keys it may hold.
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

// UnknownSettings lists what a configuration holds that Visum reads nowhere, sections first as the file orders them.
// Known are the built-in defaults, the few keys read without a default, and the keys of the dynamic sections
// (`espace.<slug>`, `compte.<slug>`), whose slug is free.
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

// unknownFixedKeys lists the keys of a fixed section that nothing reads.
func unknownFixedKeys(f *INIFile, section string, keys map[string]bool) []UnknownSetting {
	out := []UnknownSetting{}
	for _, key := range sortedOptionKeys(f, section) {
		if !keys[key] {
			out = append(out, UnknownSetting{Section: section, Key: key, Suggestion: suggestKey(section, key, keys)})
		}
	}
	return out
}

// unknownDynamicKeys lists the keys of a space or an account section that nothing reads; false when the section is
// not one of them (its nature is not `espace` or `compte`, or it has no slug).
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

// sortedOptionKeys lists the keys of a section in file order.
func sortedOptionKeys(f *INIFile, section string) []string {
	s := f.section(section)
	if s == nil {
		return nil
	}
	return append([]string(nil), s.order...)
}

// suggestKey is the key of a fixed section the owner probably meant: a known guess, else a close spelling.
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

// suggestDynamicKey is suggestKey for the keys of a space or an account.
func suggestDynamicKey(section, key string, keys []string) string {
	if near := closest(key, keys); near != "" {
		return "[" + section + "] " + near
	}
	return ""
}

// suggestSection is the section the owner probably meant: a known guess, a close spelling, or a space or an account
// whose nature is misspelled (`[space.perso]`).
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

// closest is the candidate within two edits of name (one for a short name), the nearest first; "" when none is close.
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

// editDistance is the Levenshtein distance between two texts, in runes.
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

// UnknownSettingWarnings words the findings for the owner, one sentence each, in the language of the translator.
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
