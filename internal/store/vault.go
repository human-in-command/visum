// Absolute security rule: no secret value ever reaches an error, a rendering, a summary, a log or the
// `historique` journal; only the authentication code that calls Read sees one.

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

var VaultProviders = core.VaultProviders

var VaultNatures = core.VaultNatures

// AppKeys is a closed list: `connection --settings` accepts no other setting.
var AppKeys = func() map[string][]string {
	out := make(map[string][]string, len(core.VaultProviders))
	for _, provider := range core.VaultProviders {
		out[provider] = core.AllowedAppKeys(provider)
	}
	return out
}()

// The secret names are a closed list; the refusal names the provider and nature only, never a value.
var ErrVaultUnknownKey = errors.New("unknown vault provider or nature")

// Reads and writes are scoped to the account slug; "" is the provider's default account.
type Vault struct {
	db      *DB
	account string
}

var _ core.SecretStore = (*Vault)(nil)

func NewVault(db *DB, account string) *Vault {
	return &Vault{db: db, account: account}
}

func vaultKey(provider, nature, account string) (string, string, string, error) {
	if !containsString(VaultProviders, provider) || !containsString(VaultNatures, nature) {
		return "", "", "", fmt.Errorf("%w: %s/%s", ErrVaultUnknownKey, provider, nature)
	}
	return provider, account, nature, nil
}

func containsString(list []string, value string) bool {
	for _, v := range list {
		if v == value {
			return true
		}
	}
	return false
}

// The refusal of a value that is not a flat map of simple values names the offending key, never a value.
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
	data, err := json.Marshal(value)
	if err != nil {
		return "", fmt.Errorf("secret: render the value: %w", err)
	}
	return string(data), nil
}

// An unreadable line reads as "not connected" (nil): no error is answered, so none carries the secret.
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

// Read answers nil when the secret is absent or unreadable. The value is a secret: log it nowhere.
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

// Get reads the app settings of the provider's default account. The string is a secret.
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

// Names are not secrets and are safe to show.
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

// SecretSummary never carries a value.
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

// Summary answers without a single value: providers, accounts, natures, key names, dates and sources.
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

// Only the key names of a secret may be shown, never a value.
func MaskedKeys(value map[string]any) []string {
	keys := make([]string, 0, len(value))
	for k := range value {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// A key given an empty value is removed. It answers the sorted keys kept, never a value.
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
	if err := v.Write(ctx, provider, "app", current, "reglages"); err != nil {
		return nil, err
	}
	return MaskedKeys(current), nil
}

// Best effort, no error answered: the failure that brought the caller here is never hidden. Nothing is
// recorded for a clearable error, no token, a refusal already noted, or a token other than the refused one.
func (v *Vault) RecordRefusal(ctx context.Context, provider string, token map[string]any, errCode string) {
	if !core.IsFinalTokenRefusal(errCode) {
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
	_ = v.Write(ctx, provider, "jeton", stored, "refus")
}

// "" for a database in memory, where no lock is needed. Name and folder (the one SQLite names) match
// Python's: behind a symbolic link both share the lock and never renew one token in parallel.
func (v *Vault) TokenLockPath(ctx context.Context, provider string) (string, error) {
	base, err := v.db.DatabaseListPath(ctx)
	if err != nil {
		return "", fmt.Errorf("find the folder of the %s token lock: %w", provider, err)
	}
	return tokenLockPath(base, provider, v.account), nil
}

// An empty account is the default one; the answer is "" when the database has no file.
func tokenLockPath(base, provider, account string) string {
	if base == "" {
		return ""
	}
	name := "jeton-" + provider
	if account != "" {
		name += "-" + account
	}
	return filepath.Join(filepath.Dir(base), name+".lock")
}

func ReadEnvText(text string, upper bool) map[string]string {
	return core.ReadEnvText(text, upper)
}

func LegacyFilesFromSpecs(specs []core.LegacyFileSpec) []LegacyFile {
	out := make([]LegacyFile, len(specs))
	for i, s := range specs {
		out[i] = LegacyFile{
			Provider: s.Provider,
			Account:  s.Account,
			Nature:   s.Nature,
			Path:     s.Path,
			Upper:    s.Upper,
		}
	}
	return out
}

// The French suffix of the Python implementation, byte for byte, so that the import of either one
// can be rolled back by renaming the file.
const legacySuffix = ".migre" //nolint:misspell // historical suffix shared with the Python implementation

// Never renames over an existing file: .migrated, then .migrated.2, .3...
func legacyTarget(path string, exists func(string) bool) string {
	target := path + legacySuffix
	for n := 2; exists(target); n++ {
		target = fmt.Sprintf("%s%s.%d", path, legacySuffix, n)
	}
	return target
}

// Paths only, never a value. An empty RenamedTo means the file stayed in place and will be taken in
// again at the next opening.
type ImportFact struct {
	Provider string
	Account  string
	Nature   string
	File     string
	Renamed  string
}

// A secret already in the database wins: a legacy file never replaces it. Only a regular file is taken
// in, and its rename never overwrites. A nil exists asks the disk.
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
