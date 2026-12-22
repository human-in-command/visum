// Loading `assistant.ini` from disk (the half of `assistant/config.py` that touches the machine): the
// path — `ASSISTANT_CONF` first, else the default of the running system — the bytes, the parse, the
// retired-setting refusal, and the file laid over the built-in defaults. The demo configuration of a
// trial base is assembled by the pure core; this loader never reads the workstation's file for it.

package platform

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"

	"github.com/human-in-command/visum/internal/core"
)

// ConfEnvVar is the environment variable that overrides the configuration path (it keeps priority over
// the default of the system, as in the Python implementation).
const ConfEnvVar = "ASSISTANT_CONF"

// HomeDir is the current user's home directory ("" when unknown).
func HomeDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return home
}

// ConfigPath resolves the path of `assistant.ini`: the `ASSISTANT_CONF` environment variable first, else
// the default of the running system.
func ConfigPath() string {
	if p := os.Getenv(ConfEnvVar); p != "" {
		return p
	}
	return DefaultConfigPath()
}

// DefaultConfigPath is the default path of `assistant.ini` of the running system, whatever `ASSISTANT_CONF` says.
// A message naming the file to fix uses ConfigPath, the file actually loaded.
func DefaultConfigPath() string {
	return core.ConfigPath(runtimeSystem(), environ(), HomeDir())
}

// runtimeSystem is the system of the running binary.
func runtimeSystem() core.System {
	return core.GoSystem(runtime.GOOS)
}

// environ is the environment as a map, for the pure core's path rules.
func environ() map[string]string {
	out := map[string]string{}
	for _, kv := range os.Environ() {
		k, v, _ := cutEnv(kv)
		out[k] = v
	}
	return out
}

// cutEnv splits one `KEY=VALUE` entry of os.Environ.
func cutEnv(kv string) (string, string, bool) {
	for i := 0; i < len(kv); i++ {
		if kv[i] == '=' {
			return kv[:i], kv[i+1:], true
		}
	}
	return kv, "", false
}

// LoadConfig loads `assistant.ini` from disk: the defaults of the running system, the file laid over
// them, and the refusal of a file that still holds a retired setting — never read as before, never
// ignored. A missing file is not an error: the defaults alone answer, as the Python loader's `read` of
// an absent path.
func LoadConfig() (*core.INIFile, error) {
	return LoadConfigFrom(ConfigPath())
}

// LoadConfigFrom loads a configuration file of an explicit path over the defaults of the running system.
func LoadConfigFrom(path string) (*core.INIFile, error) {
	merged := core.DefaultINI(runtimeSystem())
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
	merged.Overlay(file)
	core.ApplyAccountDefaults(merged)
	return merged, nil
}

// joinSentences joins the refusal sentences of the retired settings.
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

// ProtectDirectoryTree protects a directory and the file it holds (`proteger` on both): the
// configuration directory of the running system, for instance.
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
