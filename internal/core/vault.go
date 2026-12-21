// Pure rules of the connector vault and `visum connection` (ported from `assistant/coffre.py`,
// `assistant/services_connexion.py` and `assistant/connecteurs/__init__.py`): closed provider and
// nature lists, allowed `app` keys per provider, KEY=VALUE parsing and validation without ever
// exposing a value, target account resolution from CLI filters, legacy file path derivation, and
// terminal/stream settings line reading. No file, database, network or clock access lives here.

package core

import (
	"errors"
	"io"
	"slices"
	"sort"
	"strings"
)

// VaultProviders are the connectors whose secrets live in the vault (`coffre.PROVIDERS`).
var VaultProviders = []string{
	"m365", "gmail", "imap", "sms_gateway", "whatsapp", "gmessages",
}

// VaultNatures are the two kinds of secret row (`coffre.NATURES`): "jeton" holds an access token
// bundle, "app" holds the settings of an old app.env.
var VaultNatures = []string{"jeton", "app"} //nolint:misspell // stored nature name, shared with Python

// BuiltInConnectors are the shipped connectors sorted alphabetically (`registre.INTEGRES`).
var BuiltInConnectors = []string{
	"demo", "gmail", "gmessages", "imap", "m365", "sms_gateway", "whatsapp",
}

// appKeysByProvider lists the `app` settings accepted by `connection --settings` (`coffre.CLES_APP`).
var appKeysByProvider = map[string][]string{
	"m365":  {"TENANT_ID", "CLIENT_ID"},
	"gmail": {"CLIENT_ID", "CLIENT_SECRET", "ENVOI"},
	"imap": {
		"IMAP_HOST", "IMAP_PORT", "IMAP_USER", "IMAP_PASSWORD", "IMAP_SSL",
		"IMAP_FOLDER", "IMAP_DRAFTS_FOLDER", "IMAP_SENT_FOLDER",
		"SMTP_HOST", "SMTP_PORT", "SMTP_USER", "SMTP_PASSWORD", "SMTP_SSL",
		"FROM_EMAIL", "ENVOI",
	},
	"sms_gateway": {"SMS_GATEWAY_URL", "SMS_GATEWAY_USER", "SMS_GATEWAY_PASSWORD", "SMS_GATEWAY_PHONE", "ENVOI"},
	"whatsapp":    {"WHATSAPP_URL", "WHATSAPP_USER", "WHATSAPP_PASSWORD", "WHATSAPP_DEVICE", "WHATSAPP_PHONE", "ENVOI"},
	"gmessages":   {"GMESSAGES_URL", "GMESSAGES_TOKEN", "GMESSAGES_PHONE", "ENVOI"},
}

// IsKnownVaultProvider reports whether provider is in VaultProviders.
func IsKnownVaultProvider(provider string) bool {
	return slices.Contains(VaultProviders, provider)
}

// IsKnownVaultNature reports whether nature is in VaultNatures.
func IsKnownVaultNature(nature string) bool {
	return slices.Contains(VaultNatures, nature)
}

// IsBuiltInConnector reports whether provider is one of the shipped connectors.
func IsBuiltInConnector(provider string) bool {
	return slices.Contains(BuiltInConnectors, provider)
}

// AllowedAppKeys returns a copy of the `app` setting keys accepted for provider (`coffre.CLES_APP`),
// or nil when the provider has no storable app settings.
func AllowedAppKeys(provider string) []string {
	keys, ok := appKeysByProvider[provider]
	if !ok {
		return nil
	}
	return slices.Clone(keys)
}

// ReadEnvText parses `KEY=VALUE` lines (`#` comments, stripped quotes), upper-casing keys when
// asked (`coffre.lire_env_texte`). Pure.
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

// ValidateAppSettings parses KEY=VALUE lines for provider and checks that at least one setting was
// read and every key is allowed (`services_connexion.reglages_admis`). Refusals name only key
// names and never any value. Pure.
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
	return values, nil
}

// ReadSettingsLines reads KEY=VALUE text from r when not on a terminal, or one hidden line at a
// time until a blank line when on a terminal (`services_connexion.lire_entree`). Pure.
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

// ConnectionTarget is the provider and optional account selected by the CLI filters of
// `visum connection`.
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

// NoActiveAccountError builds the `introuvable` error when no active account matches filter: if
// filter.Space names no active space, the error points to `visum space list`; otherwise it reports
// no matching active account.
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
		return ConnectionTarget{Provider: "m365", Account: nil, HasFilter: hasFilter}, nil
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
	if mod := strings.TrimSpace(conf.Opt("connecteur", "module")); mod != "" {
		return ConnectionTarget{Provider: mod, Account: nil, HasFilter: hasFilter}, nil
	}
	return ConnectionTarget{Provider: "m365", Account: nil, HasFilter: hasFilter}, nil
}

// ResolveConnectionTarget resolves the target provider and configured account from conf and the CLI
// filters (`connecteurs.compte_de_objet` for CLI calls). Pure.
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

// VaultAccountSlug returns the vault account key for account: its slug when it is a Gmail account
// with a dedicated credential folder, "" otherwise (`connecteurs.slug_coffre`). Pure.
func VaultAccountSlug(account *Compte) string {
	if account != nil && account.CredFolder != "" && account.Provider == "gmail" {
		return account.Slug
	}
	return ""
}

// LegacyFileSpec describes one legacy credential file location in import order
// (`coffre.fichiers_anciens`).
type LegacyFileSpec struct {
	Provider string
	Account  string
	Nature   string
	Path     string
	Upper    bool
}

// parentDir returns the parent directory of path using the separator of system. Pure.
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

// LegacyCredentialFiles lists the legacy credential files to import into the vault in order
// (`coffre.fichiers_anciens`). Pure: no filesystem access.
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
