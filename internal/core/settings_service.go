// Runs no SQL: the store layer implements SettingStore (ADR 0002).

package core

import (
	"fmt"
	"sort"
	"strings"
)

// Implementations wrap each write in a transaction.
type SettingStore interface {
	SettingRows() (map[string]string, error)
	PutSetting(key, value, by string) error
	DeleteSetting(key, by string) (bool, error)
}

func SetValues(store SettingStore) (map[SettingSpot]string, error) {
	rows, err := store.SettingRows()
	if err != nil {
		return nil, fmt.Errorf("read the set values: %w", err)
	}
	return SettingsFromKeys(rows), nil
}

func SettingTarget(f *INIFile, name, space string) (*Setting, string, error) {
	s, known := SettingByName(name)
	if !known {
		return nil, "", fmt.Errorf("unknown setting %q (known: %s)", name, settingNames())
	}
	if space != "" {
		if len(s.SpaceKeys) == 0 {
			return nil, "", fmt.Errorf("setting %s cannot be set for one space", s.Name)
		}
		declared := DeclaredSpaces(f)
		if !containsString(declared, space) {
			shown := strings.Join(declared, ", ")
			if shown == "" {
				shown = "-"
			}
			return nil, "", fmt.Errorf("unknown space %q (spaces: %s)", space, shown)
		}
	}
	return s, space, nil
}

func settingNames() string {
	names := make([]string, len(Settings))
	for i := range Settings {
		names[i] = Settings[i].Name
	}
	return strings.Join(names, ", ")
}

func ListSettings(store SettingStore, f *INIFile, name string) ([]SettingLine, error) {
	set, err := SetValues(store)
	if err != nil {
		return nil, err
	}
	lines := SettingLines(f, set)
	if name == "" {
		return lines, nil
	}
	out := []SettingLine{}
	for _, line := range lines {
		if line.Setting.Name == name {
			out = append(out, line)
		}
	}
	return out, nil
}

// An invalid value is refused before any write.
func SetSetting(store SettingStore, f *INIFile, name, value, space, by string) ([]SettingLine, error) {
	s, space, err := SettingTarget(f, name, space)
	if err != nil {
		return nil, err
	}
	parsed, err := AnalyzeSetting(s, value)
	if err != nil {
		return nil, fmt.Errorf("setting %s: %q is not accepted (%s)", s.Name, value, err.Error())
	}
	if err := store.PutSetting(SettingKey(s.Name, space), parsed, by); err != nil {
		return nil, fmt.Errorf("write the value: %w", err)
	}
	return ListSettings(store, f, s.Name)
}

func ResetSetting(store SettingStore, f *INIFile, name, space, by string) error {
	s, space, err := SettingTarget(f, name, space)
	if err != nil {
		return err
	}
	_, err = store.DeleteSetting(SettingKey(s.Name, space), by)
	if err != nil {
		return fmt.Errorf("drop the value: %w", err)
	}
	return nil
}

func SortedSpots(set map[SettingSpot]string) []SettingSpot {
	out := make([]SettingSpot, 0, len(set))
	for spot := range set {
		out = append(out, spot)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].Space < out[j].Space
	})
	return out
}
