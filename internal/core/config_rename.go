package core

import (
	"fmt"
	"slices"
	"strings"
)

type SectionRename struct{ Old, New string }

type KeyRename struct{ Section, Old, New string }

type ValueRename struct{ Section, Key, Old, New string }

var SectionRenames = []SectionRename{
	{"espace", SectionSpace},
	{"compte", SectionAccount},
	{"collecte", CollectSection}, //nolint:misspell // former French names
	{"recherche", SectionSearch},
	{"apprentissage", SectionLearning},
	{"routage", SectionRouting}, //nolint:misspell // the former French section name
	{"connecteur", SectionConnector},
	{"connecteurs", SectionConnectors},
	{"base", SectionDatabase},
}

var KeyRenames = slices.Concat(
	renamedKeys("general", "fuseau", KeyTimezone, "langue", KeyLanguage, "marque_defaut", KeyDefaultMark),
	renamedKeys("connecteurs", "actifs", KeyActive),
	renamedKeys("notification", "commande_reveil", KeyWakeupCommand, "delai_s", KeyTimeoutS, "plafond_heure", KeyHourlyCap),
	renamedKeys("collecte", "heure_debut", KeyStartHour, "heure_fin", KeyEndHour, //nolint:misspell // former French names
		"jours_ouvres_seulement", KeyWorkingDaysOnly, "jours_agenda", KeyCalendarDays,
		"jours_canaux_equipe", KeyTeamChannelDays, "canaux_equipe_intervalle_min", KeyTeamChannelIntervalMin,
		"conversation_secondes", KeyConversationSeconds, "reactions_par_passe", KeyReactionsPerPass,
		"reactions_intervalle_min", KeyReactionIntervalMin, "reactions_jours", KeyReactionDays,
		"chats_notes", KeyNotesChats),
	renamedKeys("recherche", "actif", KeyActive, "modeles", KeyModelsDir, "modele", KeyModel, "lot", KeyBatch,
		"budget_passe_s", KeyPassBudgetS),
	renamedKeys("preflight", "qualification_a_chaud", KeyJustInTimeQualification),
	renamedKeys("apprentissage", "intervalle_jours", KeyIntervalDays, "fenetre_jours", KeyWindowDays,
		"plafond", KeyCap, "cooldown_jours", KeyCooldownDays),
	renamedKeys("mail", "jamais_ecrire", KeyNeverWrite, "extensions_interdites", KeyForbiddenExtensions),
	renamedKeys("gmail", "agendas", KeyCalendars),
	renamedKeys("base", "chemin", KeyPath),
	renamedKeys("routage", "routeur", KeyRouter, "repli", KeyFallback, "commande", KeyCommand, //nolint:misspell // former French names
		"commande_projets", KeyProjectsCommand, "delai_s", KeyTimeoutS, "dossiers", KeyFolders,
		"poste_principal", KeyMainMachine),
	renamedKeys("espace", "nom", KeyName, "categorie", KeyCategory, "actif", KeyActive, "heure_debut", KeyStartHour,
		"heure_fin", KeyEndHour, "jours_ouvres_seulement", KeyWorkingDaysOnly,
		"qualification_a_chaud", KeyJustInTimeQualification, "chats_notes", KeyNotesChats),
	renamedKeys("compte", "espace", KeySpace, "identifiant", KeyIdentifier, "envoi_mode", KeySendMode,
		"actif", KeyActive, "dossier", KeyFolder, "agendas", KeyCalendars, "chats_notes", KeyNotesChats,
		"heure_debut", KeyStartHour, "heure_fin", KeyEndHour, "jours_ouvres_seulement", KeyWorkingDaysOnly,
		"qualification_a_chaud", KeyJustInTimeQualification),
)

const falseWordFrench, falseWordEnglish = "non", "no"

var ValueRenames = slices.Concat(
	[]ValueRename{
		{"general", "marque_defaut", MarkMarquee, "marked"},
		{"espace", "categorie", "perso", "personal"},
		{"espace", "categorie", "pro", "work"},
		{"espace", "categorie", "autre", "other"},
		{"compte", "envoi_mode", "brouillon", "draft"},
		{"routage", "routeur", "commande", KeyCommand}, //nolint:misspell // former French names
		{"routage", "repli", "commande", KeyCommand},   //nolint:misspell // former French names
	},
	renamedBooleans("espace", "actif", "jours_ouvres_seulement", "qualification_a_chaud"),
	renamedBooleans("compte", "actif", "jours_ouvres_seulement", "qualification_a_chaud"),
	renamedBooleans("collecte", "jours_ouvres_seulement"), //nolint:misspell // former French names
	renamedBooleans("recherche", "actif"),
	renamedBooleans("preflight", "qualification_a_chaud"),
)

func renamedKeys(section string, pairs ...string) []KeyRename {
	out := make([]KeyRename, 0, len(pairs)/2)
	for i := 0; i+1 < len(pairs); i += 2 {
		out = append(out, KeyRename{Section: section, Old: pairs[i], New: pairs[i+1]})
	}
	return out
}

func renamedBooleans(section string, keys ...string) []ValueRename {
	out := make([]ValueRename, len(keys))
	for i, key := range keys {
		out[i] = ValueRename{Section: section, Key: key, Old: falseWordFrench, New: falseWordEnglish}
	}
	return out
}

type ConfigChangeKind string

const (
	ConfigSectionChange ConfigChangeKind = "section"
	ConfigKeyChange     ConfigChangeKind = "key"
	ConfigValueChange   ConfigChangeKind = "value"
)

type ConfigChange struct {
	Line     int
	Kind     ConfigChangeKind
	Section  string
	Key      string
	Old, New string
}

type ConfigConflict struct {
	Section, Old, New string
}

type ConfigMigration struct {
	Changes   []ConfigChange
	Conflicts []ConfigConflict
	Output    []byte
}

func (m ConfigMigration) Pending() bool { return len(m.Changes) > 0 || len(m.Conflicts) > 0 }

type configRewrite struct {
	out                            ConfigMigration
	written, oldNature, newSection string
	sections                       map[string]string
	keys                           map[string]string
}

func PlanConfigMigration(data []byte) (ConfigMigration, error) {
	if _, err := ParseINI(data); err != nil {
		return ConfigMigration{}, err
	}
	r := configRewrite{sections: map[string]string{}, keys: map[string]string{}}
	lines := strings.Split(string(data), "\n")
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		switch {
		case trimmed == "" || trimmed[0] == '#' || trimmed[0] == ';':
		case trimmed[0] == '[':
			lines[i] = r.header(i+1, line, strings.TrimSpace(trimmed[1:len(trimmed)-1]))
		case line[0] != ' ' && line[0] != '\t':
			lines[i] = r.option(i+1, line)
		}
	}
	if len(r.out.Conflicts) == 0 {
		r.out.Output = []byte(strings.Join(lines, "\n"))
	}
	return r.out, nil
}

func (r *configRewrite) header(lineNo int, line, name string) string {
	nature, slug, dotted := strings.Cut(name, ".")
	oldNature, newNature := nature, nature
	for _, s := range SectionRenames {
		dynamic := s.Old == "espace" || s.Old == "compte"
		if (nature == s.Old || nature == s.New) && dynamic == (dotted && strings.TrimSpace(slug) != "") {
			oldNature, newNature = s.Old, s.New
		}
	}
	r.written, r.oldNature, r.newSection = name, oldNature, newNature
	if dotted {
		r.newSection = newNature + "." + slug
	}
	if other, seen := r.sections[r.newSection]; seen {
		r.out.Conflicts = append(r.out.Conflicts, ConfigConflict{Old: "[" + other + "]", New: "[" + name + "]"})
	}
	r.sections[r.newSection] = name
	if nature == newNature {
		return line
	}
	r.out.Changes = append(r.out.Changes, ConfigChange{Line: lineNo, Kind: ConfigSectionChange, Section: name,
		Old: "[" + name + "]", New: "[" + r.newSection + "]"})
	return strings.Replace(line, nature, newNature, 1)
}

func (r *configRewrite) option(lineNo int, line string) string {
	cut := strings.IndexAny(line, "=:")
	head, tail := line[:cut], line[cut+1:]
	written := strings.TrimSpace(head)
	key := strings.ToLower(written)
	oldKey, newKey := key, key
	for _, k := range KeyRenames {
		if k.Section == r.oldNature && (key == k.Old || key == k.New) {
			oldKey, newKey = k.Old, k.New
		}
	}
	seenKey := r.newSection + "\x00" + newKey
	if other, seen := r.keys[seenKey]; seen {
		r.out.Conflicts = append(r.out.Conflicts, ConfigConflict{Section: r.written, Old: other, New: written})
	}
	r.keys[seenKey] = written
	if key != newKey {
		r.out.Changes = append(r.out.Changes, ConfigChange{Line: lineNo, Kind: ConfigKeyChange,
			Section: r.written, Old: written, New: newKey})
		head = strings.Replace(head, written, newKey, 1)
	}
	value := strings.TrimSpace(tail)
	for _, v := range ValueRenames {
		if v.Section == r.oldNature && v.Key == oldKey && strings.EqualFold(value, v.Old) {
			r.out.Changes = append(r.out.Changes, ConfigChange{Line: lineNo, Kind: ConfigValueChange,
				Section: r.written, Key: newKey, Old: v.Old, New: v.New})
			tail = strings.Replace(tail, value, v.New, 1)
			break
		}
	}
	return head + line[cut:cut+1] + tail
}

func fileWords(section, key string, stored ...string) string {
	words := make([]string, len(stored))
	for i, word := range stored {
		words[i] = word
		for _, v := range ValueRenames {
			if v.Section == section && v.Key == key && v.Old == word {
				words[i] = v.New
			}
		}
	}
	return strings.Join(words, "|")
}

func StoredValues(f *INIFile) {
	for _, section := range f.Sections() {
		nature, _, _ := strings.Cut(section, ".")
		for _, s := range SectionRenames {
			if s.New == nature {
				nature = s.Old
			}
		}
		for _, v := range ValueRenames {
			if v.Section != nature || v.Old == falseWordFrench {
				continue
			}
			key := v.Key
			for _, k := range KeyRenames {
				if k.Section == nature && k.Old == v.Key {
					key = k.New
				}
			}
			if value, ok := f.Value(section, key); ok && strings.EqualFold(strings.TrimSpace(value), v.New) {
				_ = f.Set(section, key, v.Old)
			}
		}
	}
}

type ConfigUnmigratedError struct {
	Path      string
	Migration ConfigMigration
	Language  string
}

func (e *ConfigUnmigratedError) Error() string {
	return fmt.Sprintf("%s: %s", e.Path, strings.Join(e.Names(), "; "))
}

func (e *ConfigUnmigratedError) Names() []string {
	var out []string
	for _, c := range e.Migration.Conflicts {
		out = append(out, c.Line())
	}
	for _, c := range e.Migration.Changes {
		out = append(out, c.Describe())
	}
	return out
}

func (c ConfigChange) Describe() string {
	switch c.Kind {
	case ConfigSectionChange:
		return c.Old + " -> " + c.New
	case ConfigKeyChange:
		return "[" + c.Section + "] " + c.Old + " -> " + c.New
	case ConfigValueChange:
		fallthrough
	default:
		return "[" + c.Section + "] " + c.Key + ": " + c.Old + " -> " + c.New
	}
}

func (c ConfigConflict) Line() string {
	if c.Section == "" {
		return c.Old + " / " + c.New
	}
	return "[" + c.Section + "] " + c.Old + " / " + c.New
}
