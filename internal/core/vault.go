// Pure: no file, database, network or clock access.

package core

import (
	"errors"
	"io"
	"slices"
	"sort"
	"strings"
)

var VaultProviders = connectorNames(func(d ConnectorDescriptor) bool { return d.InVault }, false)

var VaultNatures = []string{"jeton", "app"} //nolint:misspell // stored nature name, shared with Python

var BuiltInConnectors = connectorNames(func(ConnectorDescriptor) bool { return true }, true)

func IsKnownVaultProvider(provider string) bool {
	return slices.Contains(VaultProviders, provider)
}

func IsKnownVaultNature(nature string) bool {
	return slices.Contains(VaultNatures, nature)
}

func IsBuiltInConnector(provider string) bool {
	return slices.Contains(BuiltInConnectors, provider)
}

// nil when the provider has no storable app settings.
func AllowedAppKeys(provider string) []string {
	descriptor, ok := ConnectorDescriptorOf(provider)
	if !ok || !descriptor.InVault {
		return nil
	}
	return slices.Clone(descriptor.AppKeys)
}

func ReadEnvText(text string, upper bool) map[string]string {
	env := map[string]string{}
	normalized := strings.ReplaceAll(text, "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\r", "\n")
	for _, line := range strings.Split(normalized, "\n") {
		s := strings.TrimSpace(line)
		if s == "" || strings.HasPrefix(s, "#") || !strings.Contains(s, "=") {
			continue
		}
		parts := strings.SplitN(s, "=", 2)
		key := strings.TrimSpace(parts[0])
		if upper {
			key = strings.ToUpper(key)
		}
		if key == "" {
			continue
		}
		value := strings.TrimSpace(parts[1])
		value = strings.Trim(value, `"`)
		value = strings.Trim(value, `'`)
		env[key] = value
	}
	return env
}

const (
	storedSendSetting = "ENVOI"
	publicSendSetting = "SEND_MODE"
)

func PublicSettingNames(stored []string) []string {
	out := slices.Clone(stored)
	if i := slices.Index(out, storedSendSetting); i >= 0 {
		out[i] = publicSendSetting
	}
	return out
}

func storeSendSetting(values map[string]string, tr *Translator) error {
	value, typed := values[publicSendSetting]
	if !typed {
		return nil
	}
	stored := ""
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "":
	case "draft":
		stored = "brouillon" //nolint:misspell // stored setting value
	case "direct":
		stored = "direct"
	default:
		return &AppError{Code: "usage", Reason: tr.T("msg.coffre.send_mode_value",
			StringParam("key", publicSendSetting))}
	}
	delete(values, publicSendSetting)
	values[storedSendSetting] = stored
	return nil
}

// Refusals name only key names, never a value: settings are secrets.
func ValidateAppSettings(provider, text string, tr *Translator) (map[string]string, error) {
	allowed := AllowedAppKeys(provider)
	if len(allowed) == 0 {
		return nil, &AppError{
			Code: "usage",
			Reason: tr.T("msg.coffre.no_settings_for_connector",
				StringParam("connecteur", provider)), //nolint:misspell // locale parameter name
		}
	}
	values := ReadEnvText(text, true)
	if len(values) == 0 {
		return nil, &AppError{Code: "usage", Reason: tr.T("msg.coffre.settings_empty")}
	}
	if _, typed := values[storedSendSetting]; typed && slices.Contains(allowed, storedSendSetting) {
		return nil, &AppError{Code: "usage", Reason: tr.T("msg.coffre.setting_renamed",
			StringParam("old", storedSendSetting), StringParam("new", publicSendSetting))}
	}
	allowed = PublicSettingNames(allowed)
	unknown := []string{}
	for key := range values {
		if !slices.Contains(allowed, key) {
			unknown = append(unknown, key)
		}
	}
	if len(unknown) > 0 {
		sort.Strings(unknown)
		return nil, &AppError{
			Code: "usage",
			Reason: tr.T("msg.coffre.settings_unknown",
				StringParam("cles", strings.Join(unknown, ", ")),   //nolint:misspell // locale parameter name
				StringParam("admis", strings.Join(allowed, ", "))), //nolint:misspell // locale parameter name
		}
	}
	if err := storeSendSetting(values, tr); err != nil {
		return nil, err
	}
	return values, nil
}

// On a terminal, one hidden line at a time until a blank line: values are never echoed.
func ReadSettingsLines(r io.Reader, isTTY bool, prompt string, stderr io.Writer,
	readHiddenLine func() (string, error)) (string, error) {
	if !isTTY {
		data, err := io.ReadAll(r)
		if err != nil {
			return "", err
		}
		return string(data), nil
	}
	if stderr != nil {
		if _, err := io.WriteString(stderr, prompt+"\n"); err != nil {
			return "", err
		}
	}
	lines := []string{}
	for {
		line, err := readHiddenLine()
		if err != nil {
			if errors.Is(err, io.EOF) {
				if strings.TrimSpace(line) != "" {
					lines = append(lines, line)
				}
				break
			}
			return "", err
		}
		if strings.TrimSpace(line) == "" {
			break
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n"), nil
}

type ConnectionTarget struct {
	Provider  string
	Account   *Compte
	HasFilter bool
}

func readSpacesBySlug(conf *INIFile) (SpaceAccounts, map[string]Espace, error) {
	bySlug := map[string]Espace{}
	if conf == nil {
		return SpaceAccounts{}, bySlug, nil
	}
	spaces, err := ReadSpaces(conf)
	if err != nil {
		return SpaceAccounts{}, nil, &AppError{Code: "config_invalide", Reason: err.Error()}
	}
	for _, space := range spaces.Spaces {
		bySlug[space.Slug] = space
	}
	return spaces, bySlug, nil
}

func resolveAskedTarget(asked string, conf *INIFile, spaces SpaceAccounts, bySlug map[string]Espace,
	filter AccountFilter, hasFilter bool, tr *Translator) (ConnectionTarget, error) {
	if conf != nil {
		matched := FilterAccounts(spaces.Accounts, bySlug, filter, false)
		if len(matched) == 1 {
			acct := matched[0]
			return ConnectionTarget{Provider: acct.Provider, Account: &acct, HasFilter: hasFilter}, nil
		}
		if len(matched) > 1 {
			slugs := make([]string, len(matched))
			for i, c := range matched {
				slugs[i] = c.Slug
			}
			return ConnectionTarget{}, &AppError{
				Code:   "reference_ambigue", //nolint:misspell // internal error code
				Reason: tr.T("msg.connecteurs.several_accounts_match", StringParam("accounts", strings.Join(slugs, ", "))),
			}
		}
	}
	return ConnectionTarget{Provider: asked, Account: nil, HasFilter: hasFilter}, nil
}

func NoActiveAccountError(spaces SpaceAccounts, filter AccountFilter, tr *Translator) error {
	if space := strings.TrimSpace(filter.Space); space != "" && !HasActiveSpace(spaces.Spaces, space) {
		return &AppError{
			Code:   "introuvable",
			Reason: tr.T("msg.services_regles.space_not_found", StringParam("ref", space)),
		}
	}
	return &AppError{
		Code:   "introuvable",
		Reason: tr.T("msg.connecteurs.no_active_account_matches"),
	}
}

func resolveDefaultTarget(conf *INIFile, spaces SpaceAccounts, bySlug map[string]Espace,
	filter AccountFilter, hasFilter bool, tr *Translator) (ConnectionTarget, error) {
	if conf == nil {
		return ConnectionTarget{Provider: LegacyConnector, Account: nil, HasFilter: hasFilter}, nil
	}
	if filter.Space != "" || filter.Category != "" || filter.Tool != "" {
		matched := FilterAccounts(spaces.Accounts, bySlug, filter, true)
		if len(matched) == 0 {
			return ConnectionTarget{}, NoActiveAccountError(spaces, filter, tr)
		}
		acct := matched[0]
		return ConnectionTarget{Provider: acct.Provider, Account: &acct, HasFilter: hasFilter}, nil
	}
	if active := FilterAccounts(spaces.Accounts, bySlug, AccountFilter{}, true); len(active) > 0 {
		acct := active[0]
		return ConnectionTarget{Provider: acct.Provider, Account: &acct, HasFilter: hasFilter}, nil
	}
	if mod := strings.TrimSpace(conf.Opt(SectionConnector, "module")); mod != "" {
		return ConnectionTarget{Provider: mod, Account: nil, HasFilter: hasFilter}, nil
	}
	return ConnectionTarget{Provider: LegacyConnector, Account: nil, HasFilter: hasFilter}, nil
}

func ResolveConnectionTarget(conf *INIFile, filter AccountFilter, tr *Translator) (ConnectionTarget, error) {
	hasFilter := filter.Account != "" || filter.Connector != "" ||
		filter.Space != "" || filter.Category != "" || filter.Tool != ""
	spaces, bySlug, err := readSpacesBySlug(conf)
	if err != nil {
		return ConnectionTarget{}, err
	}
	asked := strings.TrimSpace(filter.Account)
	if asked == "" {
		asked = strings.TrimSpace(filter.Connector)
	}
	if asked != "" {
		return resolveAskedTarget(asked, conf, spaces, bySlug, filter, hasFilter, tr)
	}
	return resolveDefaultTarget(conf, spaces, bySlug, filter, hasFilter, tr)
}

func ConnectionSignsIn(targetNamed, tokenValid bool) bool {
	return targetNamed || !tokenValid
}

// "" when it is not a Gmail account with its own credential folder.
func VaultAccountSlug(account *Compte) string {
	if account != nil && account.CredFolder != "" && account.Provider == "gmail" {
		return account.Slug
	}
	return ""
}

type LegacyFileSpec struct {
	Provider string
	Account  string
	Nature   string
	Path     string
	Upper    bool
}

func parentDir(system System, path string) string {
	sep := "/"
	if system == SystemWindows {
		sep = `\`
	}
	idx := strings.LastIndex(path, sep)
	if idx < 0 {
		return "."
	}
	if idx == 0 {
		return sep
	}
	return path[:idx]
}

func LegacyCredentialFiles(system System, env map[string]string, home string, conf *INIFile,
	expandUser func(string) string) []LegacyFileSpec {
	d := Dirs(system, env, home)
	m365 := d.ConfM365
	gmail := env["ASSISTANT_GMAIL_DIR"]
	if gmail == "" {
		gmail = joinPath(system, d.Conf, "gmail")
	}
	imap := env["VISUM_IMAP_ENV"]
	if imap == "" {
		imap = env["IMAP_ENV"]
	}
	if imap == "" {
		imap = joinPath(system, parentDir(system, m365), "imap", "app.env")
	}
	out := []LegacyFileSpec{
		{Provider: "m365", Account: "", Nature: "app", Path: joinPath(system, m365, "app.env"), Upper: false},
		{Provider: "m365", Account: "", Nature: "jeton", Path: joinPath(system, m365, "token.json"), Upper: false}, //nolint:misspell // stored nature name, shared with Python
		{Provider: "gmail", Account: "", Nature: "app", Path: joinPath(system, gmail, "app.env"), Upper: false},
		{Provider: "gmail", Account: "", Nature: "jeton", Path: joinPath(system, gmail, "token.json"), Upper: false}, //nolint:misspell // stored nature name, shared with Python
		{Provider: "imap", Account: "", Nature: "app", Path: imap, Upper: true},
	}
	if conf != nil {
		if spaces, err := ReadSpaces(conf); err == nil {
			for _, acct := range spaces.Accounts {
				if acct.Provider == "gmail" && acct.CredFolder != "" {
					dir := acct.CredFolder
					if expandUser != nil {
						dir = expandUser(dir)
					}
					out = append(out,
						LegacyFileSpec{Provider: "gmail", Account: acct.Slug, Nature: "app",
							Path: joinPath(system, dir, "app.env"), Upper: false},
						LegacyFileSpec{Provider: "gmail", Account: acct.Slug, Nature: "jeton", //nolint:misspell // stored nature name, shared with Python
							Path: joinPath(system, dir, "token.json"), Upper: false},
					)
				}
			}
		}
	}
	return out
}
