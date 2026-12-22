// The pure half of the system adapter (ported from `assistant/plateforme.py`): which of the three systems
// a platform name is, the default directories of each, the INI shape of the database path, the POSIX mode
// alert, and the reading of an `icacls` output. Everything is a parameter here: the real system is decided
// by the platform layer, a file's mode and a subprocess output are handed over. No file is read, no
// process is launched.

package core

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// System is one of the three supported platforms.
type System int

// The three systems, as the Python adapter names them (`LINUX`, `MACOS`, `WINDOWS`).
const (
	// SystemLinux is Linux, and the behavior every other POSIX name falls back to.
	SystemLinux System = iota
	// SystemMacOS is macOS.
	SystemMacOS
	// SystemWindows is Windows.
	SystemWindows
)

// ParseSystem recognizes a platform name (`systeme`): one of the three names as written, a `sys.platform`
// value (`darwin`, `win32`, `freebsd13`...), or empty for Linux. Anything unknown falls back to Linux, as
// the Python adapter does: another POSIX name behaves like Linux.
func ParseSystem(name string) System {
	switch {
	case name == "linux", name == "":
		return SystemLinux
	case name == "macos", name == "darwin":
		return SystemMacOS
	case name == "windows", strings.HasPrefix(name, "win"):
		return SystemWindows
	default:
		return SystemLinux
	}
}

// String names the system as the Python adapter does (`linux`, `macos`, `windows`).
func (s System) String() string {
	switch s {
	case SystemLinux:
		return "linux"
	case SystemMacOS:
		return "macos"
	case SystemWindows:
		return "windows"
	default:
		return "linux"
	}
}

// GoSystem recognizes a Go runtime platform name (`runtime.GOOS`): `darwin` is macOS, `windows` is
// Windows, everything else is Linux.
func GoSystem(goos string) System {
	return ParseSystem(goos)
}

// joinPath joins with the separator of the system: `\` under Windows, `/` elsewhere.
func joinPath(system System, parts ...string) string {
	if system == SystemWindows {
		return strings.Join(parts, `\`)
	}
	return strings.Join(parts, "/")
}

// Directories are the four working directories of a system (`dossiers`): the configuration and the state
// of the application, and the old Microsoft configuration and state (kept only for the takeover into the
// database). Env holds the environment variables the paths may read; home is the owner's directory.
type Directories struct {
	Conf     string
	Etat     string
	ConfM365 string
	EtatM365 string
}

// Dirs is the four directories of a system. Under Windows the configuration lives under `%APPDATA%`, the
// state under `%LOCALAPPDATA%`; Linux and macOS keep the historical paths.
func Dirs(system System, env map[string]string, home string) Directories {
	var d Directories
	if system == SystemWindows {
		h := home
		if h == "" {
			h = env["USERPROFILE"]
		}
		roaming := env["APPDATA"]
		if roaming == "" {
			roaming = joinPath(system, h, "AppData", "Roaming")
		}
		local := env["LOCALAPPDATA"]
		if local == "" {
			local = joinPath(system, h, "AppData", "Local")
		}
		d.Conf, d.Etat = joinPath(system, roaming, "assistant"), joinPath(system, local, "assistant")
		d.ConfM365, d.EtatM365 = joinPath(system, roaming, "m365"), joinPath(system, local, "m365")
	} else {
		d.Conf = joinPath(system, home, ".config", "assistant")
		d.Etat = joinPath(system, home, ".local", "state", "assistant")
		d.ConfM365 = joinPath(system, home, ".config", "m365")
		d.EtatM365 = joinPath(system, home, ".local", "state", "m365")
	}
	return d
}

// ConfigPath is the path of `assistant.ini` (no secret) of a system (`chemin_config`).
func ConfigPath(system System, env map[string]string, home string) string {
	return joinPath(system, Dirs(system, env, home).Conf, "assistant.ini")
}

// DatabasePath is the path of the local SQLite database of a system (`chemin_base`).
func DatabasePath(system System, env map[string]string, home string) string {
	return joinPath(system, Dirs(system, env, home).Etat, "assistant.db")
}

// OldM365ConfDir is the old Microsoft 365 configuration directory (`dossier_m365`): app.env, token.json —
// kept only for the takeover into the database.
func OldM365ConfDir(system System, env map[string]string, home string) string {
	return Dirs(system, env, home).ConfM365
}

// WritesLogPath is the journal of the M365 writes, shared with the old `m365.py` (`chemin_ecritures_log`).
func WritesLogPath(system System, env map[string]string, home string) string {
	return joinPath(system, Dirs(system, env, home).EtatM365, "ecritures.log")
}

// AttachmentsDir is the attachments directory of a system (`dossier_pieces`).
func AttachmentsDir(system System, env map[string]string, home string) string {
	return joinPath(system, Dirs(system, env, home).Etat, "pieces")
}

// BaseINIDefault is the default value of `[base] chemin` (`base_ini_defaut`): under POSIX the historical
// string as written (`~` expanded by the CLI); under Windows the absolute path with `%` doubled, because
// the Python configparser would read a bare `%` as interpolation.
func BaseINIDefault(system System, env map[string]string, home string) string {
	if system != SystemWindows {
		return "~/.local/state/assistant/assistant.db"
	}
	return strings.ReplaceAll(DatabasePath(system, env, home), "%", "%%")
}

// POSIXPermissionAlert is the alert of a POSIX mode when anyone but the owner holds a right (group or
// other bits), "" when the mode is restricted to the owner (`alerte_permissions_posix`). The mode is the
// permission bits; expected is `700` for a directory and `600` for a file.
func POSIXPermissionAlert(mode uint32, dir bool) string {
	if mode&0o077 != 0 {
		expected := "600"
		if dir {
			expected = "700"
		}
		return fmt.Sprintf("permissions %03o, expected %s", mode&0o777, expected)
	}
	return ""
}

// acePattern is one entry of an `icacls` output: a principal, then one or more parenthesized rights.
var acePattern = regexp.MustCompile(`^(?P<qui>.+?):(?P<droits>(?:\([^()]*\))+)$`)

// ParseICACLS reads the problems of a FOLDER's ACL from the output of `icacls <path>`
// (`analyser_icacls`): an empty list means the folder is restricted to the user. Expected (installer.ps1):
// inheritance removed, one entry, the current user. A file inside the folder inherits normally (`(I)`):
// this reading is for folders, not for their files. No message localization: the English sentences are
// the Go surface, the Python adapter localizes them for the owner.
func ParseICACLS(text, path, user string) []string {
	entries := [][2]string{}
	first := true
	for _, line := range strings.Split(text, "\n") {
		s := strings.TrimSpace(line)
		if s == "" {
			continue
		}
		if first {
			first = false
			if path != "" && len(s) >= len(path) && strings.EqualFold(s[:len(path)], path) {
				s = strings.TrimSpace(s[len(path):])
			}
		}
		if m := acePattern.FindStringSubmatch(s); m != nil {
			entries = append(entries, [2]string{strings.TrimSpace(m[1]), m[2]})
		}
	}
	if len(entries) == 0 {
		return []string{"unreadable ACL (unexpected icacls output)"}
	}
	u := strings.ToLower(user)
	isUser := func(who string) bool {
		q := strings.ToLower(who)
		return u != "" && (q == u || strings.HasSuffix(q, `\`+u))
	}
	problems := []string{}
	others := map[string]bool{}
	for _, e := range entries {
		if !isUser(e[0]) {
			others[e[0]] = true
		}
	}
	if len(others) > 0 {
		names := make([]string, 0, len(others))
		for name := range others {
			names = append(names, name)
		}
		sort.Strings(names)
		problems = append(problems, "other accounts allowed: "+strings.Join(names, ", "))
	}
	for _, e := range entries {
		if strings.Contains(e[1], "(I)") {
			problems = append(problems, "inheritance not removed")
			break
		}
	}
	return problems
}

// cleanPath cleans a path for comparison: a leading `~` or `~/` is expanded with the given home
// directory, trailing separators are removed, and under Windows `/` is treated as a separator
// (the comparison normalizes both to `\\`).
func cleanPath(system System, p, home string) string {
	if p == "~" {
		return home
	}
	if strings.HasPrefix(p, "~/") || strings.HasPrefix(p, "~\\") {
		rest := p[1:]
		if len(rest) > 0 && (rest[0] == '/' || rest[0] == '\\') {
			rest = rest[1:]
		}
		p = home + "/" + rest
	}
	if system == SystemWindows {
		for len(p) > 0 && (p[len(p)-1] == '/' || p[len(p)-1] == '\\') {
			p = p[:len(p)-1]
		}
		return strings.ReplaceAll(p, "/", "\\")
	}
	for len(p) > 0 && p[len(p)-1] == '/' {
		p = p[:len(p)-1]
	}
	return p
}

// samePath compares two paths for equality: cleaned first (`~` expanded with home), and under
// Windows the comparison is case-insensitive.
func samePath(system System, a, b, home string) bool {
	x, y := cleanPath(system, a, home), cleanPath(system, b, home)
	if system == SystemWindows {
		return strings.EqualFold(x, y)
	}
	return x == y
}

// dirOf is the folder of a path: the part before the last separator (any kind).
func dirOf(system System, p string) string {
	last := strings.LastIndexAny(p, `/\\`)
	if last < 0 {
		return "."
	}
	return p[:last]
}

// ResolveJournalPath resolves the journal location for one call:
//  1. If the environment variable ASSISTANT_ECRITURES_LOG is set (in env), that value wins.
//  2. Otherwise, if the resolved database path is the system's default database path
//     (DatabasePath of the system), keep the historical default journal (WritesLogPath).
//  3. Otherwise, place the journal in the folder of that database:
//     <dir_of_resolved_db>/ecritures.log.
func ResolveJournalPath(system System, env map[string]string, home string, dbPath string) string {
	if v := env["ASSISTANT_ECRITURES_LOG"]; v != "" {
		return v
	}
	defaultDb := DatabasePath(system, env, home)
	if samePath(system, dbPath, defaultDb, home) {
		return WritesLogPath(system, env, home)
	}
	cleaned := cleanPath(system, dbPath, home)
	return joinPath(system, dirOf(system, cleaned), "ecritures.log")
}
