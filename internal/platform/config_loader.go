// A trial base never reads the workstation's file: its demo configuration is built by the pure core.

package platform

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"

	"github.com/human-in-command/visum/internal/core"
)

// Keeps priority over the system default, as the Python implementation did.
const ConfEnvVar = "ASSISTANT_CONF"

// HomeDir is the current user's home directory ("" when unknown).
func HomeDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return home
}

func ConfigPath() string {
	if p := os.Getenv(ConfEnvVar); p != "" {
		return p
	}
	return DefaultConfigPath()
}

// Ignores ASSISTANT_CONF: a message naming the file to fix uses ConfigPath, the one actually loaded.
func DefaultConfigPath() string {
	return core.ConfigPath(runtimeSystem(), environ(), HomeDir())
}

func runtimeSystem() core.System {
	return core.GoSystem(runtime.GOOS)
}

func environ() map[string]string {
	out := map[string]string{}
	for _, kv := range os.Environ() {
		k, v, _ := cutEnv(kv)
		out[k] = v
	}
	return out
}

func cutEnv(kv string) (string, string, bool) {
	for i := 0; i < len(kv); i++ {
		if kv[i] == '=' {
			return kv[:i], kv[i+1:], true
		}
	}
	return kv, "", false
}

// A missing file is not an error: the defaults alone answer. A retired setting is refused, never ignored.
func LoadConfig() (*core.INIFile, error) {
	return LoadConfigFrom(ConfigPath())
}

func LoadConfigFrom(path string) (*core.INIFile, error) {
	merged := core.DefaultINIWithEnv(runtimeSystem(), environ(), HomeDir())
	if path == "" {
		core.ApplyAccountDefaults(merged)
		return merged, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			core.ApplyAccountDefaults(merged)
			return merged, nil
		}
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	file, err := core.ParseINI(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if retired := core.FindRetiredSettings(file); len(retired) > 0 {
		return nil, fmt.Errorf("%s: retired settings are refused, never read as before: %s",
			path, joinSentences(retired))
	}
	migration, err := core.PlanConfigMigration(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if migration.Pending() {
		return nil, unmigrated(path, migration)
	}
	core.StoredValues(file)
	merged.Overlay(file)
	core.ApplyAccountDefaults(merged)
	return merged, nil
}

func unmigrated(path string, migration core.ConfigMigration) error {
	refusal := &core.ConfigUnmigratedError{Path: path, Migration: migration}
	if len(migration.Output) > 0 {
		if migrated, err := core.ParseINI(migration.Output); err == nil {
			refusal.Language = migrated.Opt("general", core.KeyLanguage)
		}
	}
	return refusal
}

func joinSentences(sentences []string) string {
	out := ""
	for i, s := range sentences {
		if i > 0 {
			out += "; "
		}
		out += s
	}
	return out
}

func ProtectDirectoryTree(dir string) error {
	if dir == "" {
		return nil
	}
	if _, err := Protect(dir); err != nil {
		return err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		if _, err := Protect(filepath.Join(dir, entry.Name())); err != nil {
			return err
		}
	}
	return nil
}
