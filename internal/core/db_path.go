package core

import (
	"fmt"
	"strings"
)

const (
	posixDefaultBaseSetting  = "~/.local/state/assistant/assistant.db"
	windowsLegacyRelDB       = `AppData\Local\assistant\assistant.db`
	windowsDisableTasksPSCmd = `Get-ScheduledTask -TaskPath '\Assistant\' -ErrorAction SilentlyContinue | Disable-ScheduledTask`
	windowsStopTasksPSCmd    = `Get-ScheduledTask -TaskPath '\Assistant\' -ErrorAction SilentlyContinue | Stop-ScheduledTask`
)

type ResolvedDBPath struct {
	Path      string
	IsDefault bool
}

func defaultPathMissingError(system System, tr *Translator) *AppError {
	if tr == nil {
		tr = &Translator{}
	}
	if system == SystemWindows {
		return &AppError{
			Code:   codeConfigInvalid,
			Reason: tr.T("erreur.base.default_path_windows"),
			Fix:    tr.T("erreur.base.default_path_windows_fix"),
		}
	}
	return &AppError{
		Code:   codeConfigInvalid,
		Reason: tr.T("erreur.base.default_path_posix"),
		Fix:    tr.T("erreur.base.default_path_posix_fix"),
	}
}

func DefaultDatabasePath(system System, env map[string]string, home string, tr *Translator) (string, error) {
	path := DatabasePath(system, env, home)
	if path == "" || !IsAbsolutePath(system, path) {
		return "", defaultPathMissingError(system, tr)
	}
	return path, nil
}

func ResolveDatabasePath(system System, env map[string]string, home string, conf *INIFile,
	flagDB string, expand func(string) string, tr *Translator) (ResolvedDBPath, error) {
	if flagDB != "" {
		return ResolvedDBPath{Path: flagDB, IsDefault: false}, nil
	}
	if fromEnv := envValue(system, env, "ASSISTANT_DB"); fromEnv != "" {
		return ResolvedDBPath{Path: fromEnv, IsDefault: false}, nil
	}
	configured := ""
	if conf != nil {
		configured = strings.TrimSpace(conf.Opt(SectionDatabase, KeyPath))
	}
	defaultPath, defaultErr := DefaultDatabasePath(system, env, home, tr)
	if configured == "" || (system != SystemWindows && configured == posixDefaultBaseSetting) {
		if defaultErr != nil {
			return ResolvedDBPath{}, defaultErr
		}
		return ResolvedDBPath{Path: defaultPath, IsDefault: true}, nil
	}
	expanded := configured
	if expand != nil {
		expanded = expand(configured)
	} else if configured == "~" || strings.HasPrefix(configured, "~/") || strings.HasPrefix(configured, `~\`) {
		h := strings.TrimSpace(home)
		if h == "" {
			h = strings.TrimSpace(envValue(system, env, "HOME"))
		}
		if IsAbsolutePath(system, h) {
			expanded = cleanPath(system, configured, h)
		}
	}
	if strings.HasPrefix(expanded, "~") {
		return ResolvedDBPath{}, defaultPathMissingError(system, tr)
	}
	isDefault := defaultErr == nil && samePath(system, expanded, defaultPath, home)
	return ResolvedDBPath{Path: expanded, IsDefault: isDefault}, nil
}

func normalizeWindowsDriveRoot(drive string) string {
	d := strings.TrimSpace(drive)
	if len(d) == 0 || !isASCIIAlpha(d[0]) {
		return ""
	}
	rest := d[1:]
	if rest != "" && rest != ":" && rest != `:\` && rest != ":/" {
		return ""
	}
	letter := strings.ToUpper(d[:1])
	return letter + `:\`
}

func WindowsLegacyDatabaseCandidates(drives []string, defaultDB string) []string {
	out := make([]string, 0, len(drives))
	seen := map[string]bool{}
	for _, drive := range drives {
		root := normalizeWindowsDriveRoot(drive)
		if root == "" {
			continue
		}
		candidate := root + windowsLegacyRelDB
		if defaultDB != "" && samePath(SystemWindows, candidate, defaultDB, "") {
			continue
		}
		key := strings.ToLower(candidate)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, candidate)
	}
	return out
}

func FindWindowsLegacyDatabases(system System, defaultDB string, drives []string, exists func(string) bool) []string {
	if system != SystemWindows || defaultDB == "" || exists == nil {
		return nil
	}
	if exists(defaultDB) {
		return nil
	}
	var found []string
	for _, candidate := range WindowsLegacyDatabaseCandidates(drives, defaultDB) {
		if exists(candidate) {
			found = append(found, candidate)
		}
	}
	return found
}

func psSingleQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "''") + "'"
}

func WindowsLegacyDatabaseError(defaultDB string, found []string, tr *Translator) *AppError {
	if len(found) == 0 {
		return nil
	}
	if tr == nil {
		tr = &Translator{}
	}
	targetDir := dirOf(SystemWindows, defaultDB)
	if len(found) == 1 {
		sourceDir := dirOf(SystemWindows, found[0])
		moveCmd := fmt.Sprintf("robocopy %s %s /E /MOVE", psSingleQuote(sourceDir), psSingleQuote(targetDir))
		return &AppError{
			Code: "state_conflict",
			Reason: tr.T("erreur.base.windows_legacy_one",
				StringParam("target", defaultDB),
				StringParam("source", found[0])),
			Fix: tr.T("erreur.base.windows_legacy_one_fix",
				StringParam("disable", windowsDisableTasksPSCmd),
				StringParam("stop", windowsStopTasksPSCmd),
				StringParam("move", moveCmd)),
		}
	}
	folders := make([]string, len(found))
	for i, path := range found {
		folders[i] = dirOf(SystemWindows, path)
	}
	moveCmd := fmt.Sprintf("robocopy '<FOLDER>' %s /E /MOVE", psSingleQuote(targetDir))
	return &AppError{
		Code: "state_conflict",
		Reason: tr.T("erreur.base.windows_legacy_many",
			StringParam("target", defaultDB),
			StringParam("sources", strings.Join(found, ", "))),
		Fix: tr.T("erreur.base.windows_legacy_many_fix",
			StringParam("folders", strings.Join(folders, ", ")),
			StringParam("disable", windowsDisableTasksPSCmd),
			StringParam("stop", windowsStopTasksPSCmd),
			StringParam("move", moveCmd)),
	}
}
