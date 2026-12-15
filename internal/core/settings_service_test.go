// Tests of the setting service, ported from the Python tests of `assistant/services_reglages.py`: the
// refusals of an unknown name or space, and the refusal of an invalid value before any write.
package core

import (
	"testing"
)

// memorySettingStore is a fake store: nothing is written to disk, and the writes are counted.
type memorySettingStore struct {
	rows    map[string]string
	puts    int
	deletes int
}

func (s *memorySettingStore) SettingRows() (map[string]string, error) {
	out := map[string]string{}
	for k, v := range s.rows {
		out[k] = v
	}
	return out, nil
}

func (s *memorySettingStore) PutSetting(key, value, by string) error {
	s.puts++
	if s.rows == nil {
		s.rows = map[string]string{}
	}
	s.rows[key] = value
	return nil
}

func (s *memorySettingStore) DeleteSetting(key, by string) (bool, error) {
	s.deletes++
	if _, ok := s.rows[key]; !ok {
		return false, nil
	}
	delete(s.rows, key)
	return true, nil
}

func TestSettingTargetRefusals(t *testing.T) {
	f := mustParseINI(t, "[espace.home]\n")
	for _, c := range []struct{ name, space string }{
		{"phase", ""},
		{"auto_suspendu", ""},
		{"quiet_minutes", "home"},
		{"wake_hours", "nowhere"},
	} {
		if _, _, err := SettingTarget(f, c.name, c.space); err == nil {
			t.Errorf("target %v was accepted", c)
		}
	}
	s, space, err := SettingTarget(f, "wake_hours", "home")
	if err != nil || s.Name != "wake_hours" || space != "home" {
		t.Errorf("valid target: %+v %q %v", s, space, err)
	}
}

func TestSetSettingRefusesAnInvalidValueBeforeAnyWrite(t *testing.T) {
	store := &memorySettingStore{}
	if _, err := SetSetting(store, DefaultINI(SystemLinux), "quiet_minutes", "200", "", "agent"); err == nil {
		t.Fatal("an invalid value was accepted")
	}
	if store.puts != 0 {
		t.Errorf("nothing must be written on a refusal: %d", store.puts)
	}
}

func TestSetListReset(t *testing.T) {
	store := &memorySettingStore{}
	conf := DefaultINI(SystemLinux)
	lines, err := SetSetting(store, conf, "quiet_minutes", "5", "", "owner@example.com")
	if err != nil {
		t.Fatalf("set: %v", err)
	}
	if len(lines) != 1 || lines[0].Value != "5" || lines[0].Origin != OriginSet {
		t.Errorf("set answers the setting's lines: %+v", lines)
	}
	all, err := ListSettings(store, conf, "")
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(all) != len(Settings) {
		t.Errorf("list shows the closed list: %d lines", len(all))
	}
	if err := ResetSetting(store, conf, "quiet_minutes", "", "owner@example.com"); err != nil {
		t.Fatalf("reset: %v", err)
	}
	lines, err = ListSettings(store, conf, "quiet_minutes")
	if err != nil || len(lines) != 1 || lines[0].Origin != OriginDefault {
		t.Errorf("after reset the default holds: %+v %v", lines, err)
	}
	// a space of its own
	spaceINI := mustParseINI(t, "[espace.home]\n")
	if _, err := SetSetting(store, spaceINI, "wake_hours", "9-18", "home", "owner@example.com"); err != nil {
		t.Fatalf("set for a space: %v", err)
	}
	if store.rows[SettingKey("wake_hours", "home")] != "9-18" {
		t.Errorf("the key of a space set value: %v", store.rows)
	}
	if err := ResetSetting(store, spaceINI, "wake_hours", "nowhere", ""); err == nil {
		t.Error("reset of an undeclared space is refused")
	}
}
