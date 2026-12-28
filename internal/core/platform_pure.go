package core

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
)

type System int

const (
	// Also the fallback for any other POSIX name, as the Python adapter does.
	SystemLinux System = iota
	SystemMacOS
	SystemWindows
)

// Anything unknown falls back to Linux, as the Python adapter does.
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

func GoSystem(goos string) System {
	return ParseSystem(goos)
}

func joinPath(system System, parts ...string) string {
	if system == SystemWindows {
		return strings.Join(parts, `\`)
	}
	return strings.Join(parts, "/")
}

type Directories struct {
	Conf     string
	Etat     string
	ConfM365 string
	EtatM365 string
}

func envValue(system System, env map[string]string, key string) string {
	if len(env) == 0 {
		return ""
	}
	if v := env[key]; v != "" {
		return v
	}
	if system != SystemWindows {
		return ""
	}
	var keys []string
	for k := range env {
		if strings.EqualFold(k, key) {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	for _, k := range keys {
		if v := env[k]; v != "" {
			return v
		}
	}
	return ""
}

func isASCIIAlpha(b byte) bool {
	return (b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z')
}

func IsAbsolutePath(system System, p string) bool {
	p = strings.TrimSpace(p)
	if p == "" {
		return false
	}
	if system == SystemWindows {
		if len(p) >= 3 && isASCIIAlpha(p[0]) && p[1] == ':' && (p[2] == '\\' || p[2] == '/') {
			return true
		}
		return len(p) >= 3 && ((p[0] == '\\' && p[1] == '\\' && p[2] != '\\') || (p[0] == '/' && p[1] == '/' && p[2] != '/'))
	}
	return strings.HasPrefix(p, "/")
}

func normalizeDirBase(system System, p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	if system == SystemWindows {
		p = strings.ReplaceAll(p, "/", `\`)
		for len(p) > 3 && p[len(p)-1] == '\\' {
			p = p[:len(p)-1]
		}
		return p
	}
	for len(p) > 1 && p[len(p)-1] == '/' {
		p = p[:len(p)-1]
	}
	return p
}

func Dirs(system System, env map[string]string, home string) Directories {
	var d Directories
	if system == SystemWindows {
		h := normalizeDirBase(system, home)
		if h == "" {
			h = normalizeDirBase(system, envValue(system, env, "USERPROFILE"))
		}
		roaming := normalizeDirBase(system, envValue(system, env, "APPDATA"))
		if roaming == "" && h != "" {
			roaming = joinPath(system, h, "AppData", "Roaming")
		}
		local := normalizeDirBase(system, envValue(system, env, "LOCALAPPDATA"))
		if local == "" && h != "" {
			local = joinPath(system, h, "AppData", "Local")
		}
		if IsAbsolutePath(system, roaming) {
			d.Conf, d.ConfM365 = joinPath(system, roaming, "assistant"), joinPath(system, roaming, "m365")
		}
		if IsAbsolutePath(system, local) {
			d.Etat, d.EtatM365 = joinPath(system, local, "assistant"), joinPath(system, local, "m365")
		}
	} else {
		h := normalizeDirBase(system, home)
		if h == "" {
			h = normalizeDirBase(system, envValue(system, env, "HOME"))
		}
		if IsAbsolutePath(system, h) {
			d.Conf = joinPath(system, h, ".config", "assistant")
			d.Etat = joinPath(system, h, ".local", "state", "assistant")
			d.ConfM365 = joinPath(system, h, ".config", "m365")
			d.EtatM365 = joinPath(system, h, ".local", "state", "m365")
		}
	}
	return d
}

// The path of assistant.ini, which holds no secret.
func ConfigPath(system System, env map[string]string, home string) string {
	dir := Dirs(system, env, home).Conf
	if dir == "" {
		return ""
	}
	return joinPath(system, dir, "assistant.ini")
}

func DatabasePath(system System, env map[string]string, home string) string {
	dir := Dirs(system, env, home).Etat
	if dir == "" {
		return ""
	}
	return joinPath(system, dir, "assistant.db")
}

// Holds app.env and token.json (secrets), kept only for the takeover into the database.
func OldM365ConfDir(system System, env map[string]string, home string) string {
	return Dirs(system, env, home).ConfM365
}

func WritesLogPath(system System, env map[string]string, home string) string {
	dir := Dirs(system, env, home).EtatM365
	if dir == "" {
		return ""
	}
	return joinPath(system, dir, "ecritures.log")
}

func AttachmentsDir(system System, env map[string]string, home string) string {
	dir := Dirs(system, env, home).Etat
	if dir == "" {
		return ""
	}
	return joinPath(system, dir, "pieces")
}

// Under Windows the path has its % doubled: configparser reads a bare % as interpolation.
func BaseINIDefault(system System, env map[string]string, home string) string {
	if system != SystemWindows {
		return "~/.local/state/assistant/assistant.db"
	}
	db := DatabasePath(system, env, home)
	if db == "" {
		return ""
	}
	return strings.ReplaceAll(db, "%", "%%")
}

// Alert when group or other bits are set; "" when only the owner holds rights. Expected: 700 dir, 600 file.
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

var acePattern = regexp.MustCompile(`^(?P<qui>.+?):(?P<droits>(?:\([^()]*\))+)$`)

// An empty list means restricted to the user. For folders only: files inside inherit (I).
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

func samePath(system System, a, b, home string) bool {
	x, y := cleanPath(system, a, home), cleanPath(system, b, home)
	if system == SystemWindows {
		return strings.EqualFold(x, y)
	}
	return x == y
}

func dirOf(system System, p string) string {
	last := strings.LastIndexAny(p, `/\\`)
	if last < 0 {
		return "."
	}
	return p[:last]
}

func ResolveJournalPath(system System, env map[string]string, home string, dbPath string) string {
	if v := envValue(system, env, "ASSISTANT_ECRITURES_LOG"); v != "" {
		return v
	}
	defaultDb := DatabasePath(system, env, home)
	if defaultDb != "" && samePath(system, dbPath, defaultDb, home) {
		return WritesLogPath(system, env, home)
	}
	cleaned := cleanPath(system, dbPath, home)
	return joinPath(system, dirOf(system, cleaned), "ecritures.log")
}
