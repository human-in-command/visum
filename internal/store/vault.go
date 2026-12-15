// The connector vault (ported from `assistant/coffre.py`): tokens and secret settings live in the
// database — one place, already owner-only, already holding every personal fact. One row of the
// `secret` table maps (provider, account, nature) to a flat JSON value; the vault never touches the
// `historique` journal. The absolute security rule of this file: no secret value ever reaches an
// error, a rendering, a summary or a journal line — only the authentication code that calls Read sees
// one.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

// VaultProviders are the connectors the vault knows (coffre.PROVIDERS).
var VaultProviders = []string{
	"m365", "gmail", "imap", "sms_gateway", "whatsapp", "gmessages",
}

// VaultNatures are the two kinds of a secret row (coffre.NATURES): "jeton" is an access bundle,
// "app" the settings of an old app.env.
var VaultNatures = []string{"jeton", "app"}

// AppKeys are the app settings `connection --settings` accepts, per provider: the keys of the old
// app.env files, nothing else (coffre.CLES_APP).
var AppKeys = map[string][]string{
	"m365":        {"TENANT_ID", "CLIENT_ID"},
	"gmail":       {"CLIENT_ID", "CLIENT_SECRET", "ENVOI"},
	"imap":        {"IMAP_HOST", "IMAP_PORT", "IMAP_USER", "IMAP_PASSWORD", "IMAP_SSL", "IMAP_FOLDER", "IMAP_DRAFTS_FOLDER", "IMAP_SENT_FOLDER", "SMTP_HOST", "SMTP_PORT", "SMTP_USER", "SMTP_PASSWORD", "SMTP_SSL", "FROM_EMAIL", "ENVOI"},
	"sms_gateway": {"SMS_GATEWAY_URL", "SMS_GATEWAY_USER", "SMS_GATEWAY_PASSWORD", "SMS_GATEWAY_PHONE", "ENVOI"},
	"whatsapp":    {"WHATSAPP_URL", "WHATSAPP_USER", "WHATSAPP_PASSWORD", "WHATSAPP_DEVICE", "WHATSAPP_PHONE", "ENVOI"},
	"gmessages":   {"GMESSAGES_URL", "GMESSAGES_TOKEN", "GMESSAGES_PHONE", "ENVOI"},
}

// definitiveRefusals are the OAuth errors only the owner's login gets out of: a renewal they refused
// for good is recorded, so the state of the connection tells it without a call
// (coffre.REFUS_DEFINITIFS).
var definitiveRefusals = []string{"invalid_grant", "interaction_required"}

// ErrVaultUnknownKey refuses a provider or a nature the vault does not know: the secret names are a
// closed list, and the refusal names the provider and the nature only, never a value.
var ErrVaultUnknownKey = errors.New("unknown vault provider or nature")

// Vault is the secret store of one database and one account: reads and writes are scoped to the
// account slug ("" is the provider's default account), the way `pour_compte` scopes them in Python.
// It implements core.SecretStore.
type Vault struct {
	db      *DB
	account string
}

// ensure the vault answers the secret port of the pure core.
var _ core.SecretStore = (*Vault)(nil)

// NewVault is the vault of one database and one account ("" is the default account).
func NewVault(db *DB, account string) *Vault {
	return &Vault{db: db, account: account}
}

// vaultKey checks the provider and nature and answers the row key of the secret.
func vaultKey(provider, nature, account string) (string, string, string, error) {
	if !containsString(VaultProviders, provider) || !containsString(VaultNatures, nature) {
		return "", "", "", fmt.Errorf("%w: %s/%s", ErrVaultUnknownKey, provider, nature)
	}
	return provider, account, nature, nil
}

// containsString says whether the list holds the value.
func containsString(list []string, value string) bool {
	for _, v := range list {
		if v == value {
			return true
		}
	}
	return false
}

// serializeSecret renders a flat value as stable JSON, keys sorted (coffre.serialiser). Anything but
// a flat map of simple values is refused, and the refusal names no value: only the offending key.
func serializeSecret(value map[string]any) (string, error) {
	for k, v := range value {
		if k == "" {
			return "", fmt.Errorf("secret: empty key")
		}
		switch v.(type) {
		case nil, string, bool, int, int64, float64:
		default:
			return "", fmt.Errorf("secret: key %s does not hold a simple value", k)
		}
	}
	data, err := json.Marshal(value) // map keys are sorted, the rendering is stable
	if err != nil {
		return "", fmt.Errorf("secret: render the value: %w", err)
	}
	return string(data), nil
}

// deserializeSecret reads a stored JSON value; an unreadable line is worth "not connected", never a
// trace (coffre.deserialiser): it answers nil, and no error carries the text.
func deserializeSecret(text string) map[string]any {
	if text == "" {
		return nil
	}
	var value map[string]any
	if err := json.Unmarshal([]byte(text), &value); err != nil {
		return nil
	}
	return value
}

// Read answers the secret value of one provider and nature for the vault's account, nil when it is
// absent or unreadable (coffre.lire). The value a caller gets is a secret: it logs it nowhere.
func (v *Vault) Read(ctx context.Context, provider, nature string) (map[string]any, error) {
	p, account, n, err := vaultKey(provider, nature, v.account)
	if err != nil {
		return nil, err
	}
	var text *string
	err = v.db.readConn(ctx, func(c *sql.Conn) error {
		return c.QueryRowContext(ctx,
			"SELECT valeur FROM secret WHERE provider=? AND compte=? AND nature=?",
			p, account, n).Scan(&text)
	})
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read the %s %s secret: %w", provider, nature, err)
	}
	if text == nil {
		return nil, nil
	}
	return deserializeSecret(*text), nil
}

// Write replaces the secret of one provider and nature for the vault's account (coffre.ecrire).
// Source says where the value comes from; it is stored, never shown with a value.
func (v *Vault) Write(ctx context.Context, provider, nature string, value map[string]any,
	source string) error {
	p, account, n, err := vaultKey(provider, nature, v.account)
	if err != nil {
		return err
	}
	text, err := serializeSecret(value)
	if err != nil {
		return err
	}
	now := v.db.nowISO()
	return v.db.tx(ctx, func(c *sql.Conn) error {
		if _, err := c.ExecContext(ctx,
			"INSERT INTO secret (provider, compte, nature, valeur, source, cree_le, maj_le) "+
				"VALUES (?,?,?,?,?,?,?) "+
				"ON CONFLICT(provider, compte, nature) DO UPDATE SET valeur=excluded.valeur, "+
				"source=excluded.source, maj_le=excluded.maj_le",
			p, account, n, text, source, now, now); err != nil {
			return fmt.Errorf("write the %s %s secret: %w", provider, nature, err)
		}
		return nil
	})
}

// Get answers the serialized secret the core asks for by provider name: the app settings of the
// provider's default account. The string a caller gets is a secret.
func (v *Vault) Get(name string) (string, bool, error) {
	if !containsString(VaultProviders, name) {
		return "", false, nil
	}
	vault := NewVault(v.db, v.account)
	value, err := vault.Read(context.Background(), name, "app")
	if err != nil || value == nil {
		return "", false, err
	}
	text, err := serializeSecret(value)
	if err != nil {
		return "", false, err
	}
	return text, true, nil
}

// Names answers the providers that hold a secret for the vault's account, sorted. Names are not
// secrets and are safe to show.
func (v *Vault) Names() ([]string, error) {
	ctx := context.Background()
	providers := map[string]bool{}
	err := v.db.readConn(ctx, func(c *sql.Conn) (err error) {
		rows, err := c.QueryContext(ctx,
			"SELECT DISTINCT provider FROM secret WHERE compte=?", v.account)
		if err != nil {
			return fmt.Errorf("list the secret providers: %w", err)
		}
		defer func() {
			if cerr := rows.Close(); cerr != nil {
				err = errors.Join(err, fmt.Errorf("close the provider list: %w", cerr))
			}
		}()
		for rows.Next() {
			var name string
			if err := rows.Scan(&name); err != nil {
				return fmt.Errorf("read the provider list: %w", err)
			}
			providers[name] = true
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(providers))
	for name := range providers {
		names = append(names, name)
	}
	sort.Strings(names)
	return names, nil
}

// SecretSummary is one line of the vault summary: what is stored, never a value (coffre.resume).
type SecretSummary struct {
	Provider string   `json:"provider"`
	Account  string   `json:"account"`
	Nature   string   `json:"nature"`
	Keys     []string `json:"keys"`
	Updated  string   `json:"updated_at"`
	Source   string   `json:"source"`
}

// String names the entry, never a value.
func (s SecretSummary) String() string {
	return fmt.Sprintf("%s/%s %s (%s)", s.Provider, s.Account, s.Nature,
		strings.Join(s.Keys, ","))
}

// Summary answers what the vault holds, without a single value (coffre.resume): providers, accounts,
// natures, key names, dates and sources only.
func (v *Vault) Summary(ctx context.Context) ([]SecretSummary, error) {
	out := []SecretSummary{}
	err := v.db.readConn(ctx, func(c *sql.Conn) (err error) {
		rows, err := c.QueryContext(ctx,
			"SELECT provider, compte, nature, valeur, maj_le, source FROM secret "+
				"ORDER BY provider, compte, nature")
		if err != nil {
			return fmt.Errorf("list the secrets: %w", err)
		}
		defer func() {
			if cerr := rows.Close(); cerr != nil {
				err = errors.Join(err, fmt.Errorf("close the secret list: %w", cerr))
			}
		}()
		for rows.Next() {
			var provider, compte, nature, maj string
			var valeur, source sql.NullString
			if err := rows.Scan(&provider, &compte, &nature, &valeur, &maj, &source); err != nil {
				return fmt.Errorf("read the secret list: %w", err)
			}
			stored := ""
			if valeur.Valid {
				stored = valeur.String
			}
			origin := ""
			if source.Valid {
				origin = source.String
			}
			out = append(out, SecretSummary{
				Provider: provider, Account: compte, Nature: nature,
				Keys: MaskedKeys(deserializeSecret(stored)), Updated: maj, Source: origin,
			})
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// MaskedKeys answers what may be shown of a secret: the names of its keys, sorted, never a value
// (coffre.masquer).
func MaskedKeys(value map[string]any) []string {
	keys := make([]string, 0, len(value))
	for k := range value {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// MergeApp merges settings into the app secret of a provider: a key given an empty value is removed,
// the others are kept or replaced (coffre.fusionner_app). It answers the sorted keys kept, and never a
// value.
func (v *Vault) MergeApp(ctx context.Context, provider string, values map[string]string) ([]string, error) {
	current, err := v.Read(ctx, provider, "app")
	if err != nil {
		return nil, err
	}
	if current == nil {
		current = map[string]any{}
	}
	for k, val := range values {
		if val == "" {
			delete(current, k)
			continue
		}
		current[k] = val
	}
	if err := v.Write(ctx, provider, "app", current, "settings"); err != nil {
		return nil, err
	}
	return MaskedKeys(current), nil
}

// RecordRefusal keeps the date a provider refused for good to renew a token, with the token itself
// (coffre.noter_refus): the state of the connection then tells it without a call. Nothing is recorded
// for an error a renewal could still clear, when no token is stored, when it already says its refusal,
// or when the stored token is not the one that was refused. The failure that brought the caller here
// is never hidden: this method answers no error for the same reason the Python one swallows its own.
func (v *Vault) RecordRefusal(ctx context.Context, provider string, token map[string]any, errCode string) {
	if !containsString(definitiveRefusals, errCode) {
		return
	}
	stored, err := v.Read(ctx, provider, "jeton")
	if err != nil || stored == nil {
		return
	}
	if refused, ok := stored["refuse_le"].(string); ok && refused != "" {
		return
	}
	if token["refresh_token"] != stored["refresh_token"] {
		return
	}
	stored["refuse_le"] = v.db.nowISO()
	_ = v.Write(ctx, provider, "jeton", stored, "refusal")
}

// TokenLockPath is the renewal lock of a provider's token, next to the database file
// (coffre.chemin_verrou): "" when the database lives in memory, where no lock is needed. The file
// name is the one of the Python implementation: both share the same database, so they share the
// same lock and never renew one token in parallel.
func (v *Vault) TokenLockPath(provider string) (string, error) {
	base := v.db.Path()
	if base == "" {
		return "", nil
	}
	name := "jeton-" + provider
	if v.account != "" {
		name += "-" + v.account
	}
	return filepath.Join(filepath.Dir(base), name+".lock"), nil
}

// ReadEnvText reads the content of an old app.env (KEY=VALUE, # comments, quotes stripped), upper-cased
// when asked (coffre.lire_env_texte). Pure.
func ReadEnvText(text string, upper bool) map[string]string {
	env := map[string]string{}
	for _, line := range strings.Split(text, "\n") {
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

// legacySuffix is what an imported legacy file is renamed to (coffre.SUFFIXE_MIGRE): the historical
// French participle of the Python implementation, kept byte for byte so an owner can roll a file back
// by renaming it the other way, whatever implementation took it in.
const legacySuffix = ".migre" //nolint:misspell // historical suffix shared with the Python implementation

// legacyTarget is where a legacy file is renamed, never over what is already there: token.json ->
// token.json.migrated, then .migrated.2, .3... (coffre.chemin_migre).
func legacyTarget(path string, exists func(string) bool) string {
	target := path + legacySuffix
	for n := 2; exists(target); n++ {
		target = fmt.Sprintf("%s%s.%d", path, legacySuffix, n)
	}
	return target
}

// ImportFact is one legacy file the vault took in: paths only, never a value. RenamedTo is empty when
// the file was poured into the database but stayed in place — it will be taken in again at the next
// opening (coffre.reprendre).
type ImportFact struct {
	Provider string
	Account  string
	Nature   string
	File     string
	Renamed  string
}

// ImportLegacy takes the legacy files of the caller's list into the vault, then renames each one out
// of the way without ever overwriting (see vault_import.go for how the files are read). A file is
// taken in only when it is a regular file on disk; exists, when not nil, says whether a rename
// target is already there (the disk answers otherwise). The brief of this port settles one
// difference with the Python implementation: a secret already in the database wins, a legacy file
// never replaces it.
func (v *Vault) ImportLegacy(ctx context.Context, files []LegacyFile,
	exists func(string) bool) ([]ImportFact, error) {
	if exists == nil {
		exists = func(path string) bool {
			info, err := os.Stat(path)
			return err == nil && !info.IsDir()
		}
	}
	facts := []ImportFact{}
	for _, f := range files {
		info, err := os.Stat(f.Path)
		if err != nil || info.IsDir() {
			continue // absent, or not a file: nothing to take in
		}
		value, err := readLegacyFile(f)
		if err != nil || len(value) == 0 {
			continue // unreadable or empty: it stays in place and is not counted
		}
		scoped := NewVault(v.db, f.Account)
		stored, err := scoped.Read(ctx, f.Provider, f.Nature)
		if err != nil {
			return facts, err
		}
		if stored == nil {
			if err := scoped.Write(ctx, f.Provider, f.Nature, value,
				"file:"+filepath.Base(f.Path)); err != nil {
				return facts, err
			}
		}
		target := legacyTarget(f.Path, exists)
		if err := os.Rename(f.Path, target); err != nil {
			target = "" // poured into the database, but it stayed in place
		}
		facts = append(facts, ImportFact{
			Provider: f.Provider, Account: f.Account, Nature: f.Nature,
			File: f.Path, Renamed: target,
		})
	}
	return facts, nil
}
