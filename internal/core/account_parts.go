// Absent part keys restrict nothing: the account behaves as before they existed (visum#908).

package core

import (
	"fmt"
	"slices"
	"strings"
)

// The value is the name of its configuration key.
type Part string

const (
	PartMail     Part = "mail"
	PartCalendar Part = "calendar"
	PartChat     Part = "chat"
)

// PartLevel is how much of a part Visum may use; empty means the owner chose nothing.
type PartLevel string

const (
	LevelOff   PartLevel = "off"
	LevelRead  PartLevel = "read"
	LevelDraft PartLevel = "draft"
	LevelSend  PartLevel = "send"
	LevelWrite PartLevel = "write"
)

var Parts = []Part{PartMail, PartCalendar, PartChat}

var partLevels = map[Part][]PartLevel{
	PartMail:     {LevelOff, LevelRead, LevelDraft, LevelSend},
	PartCalendar: {LevelOff, LevelRead, LevelWrite},
	PartChat:     {LevelOff, LevelRead, LevelSend},
}

// Empty level: the account's section says nothing about the part.
type AccountParts struct {
	Mail     PartLevel
	Calendar PartLevel
	Chat     PartLevel
}

// Empty when none was chosen.
func (p AccountParts) Level(part Part) PartLevel {
	switch part {
	case PartMail:
		return p.Mail
	case PartCalendar:
		return p.Calendar
	case PartChat:
		return p.Chat
	}
	return ""
}

func (p *AccountParts) set(part Part, level PartLevel) {
	switch part {
	case PartMail:
		p.Mail = level
	case PartCalendar:
		p.Calendar = level
	case PartChat:
		p.Chat = level
	}
}

// Without a level, nothing changes for the account.
func (p AccountParts) Chosen() bool { return p != AccountParts{} }

// No level chosen allows everything; an unknown part or level allows nothing.
func (p AccountParts) Allows(part Part, need PartLevel) bool {
	levels := partLevels[part]
	wanted := slices.Index(levels, need)
	if wanted < 0 {
		return false
	}
	chosen := p.Level(part)
	return chosen == "" || slices.Index(levels, chosen) >= wanted
}

func (p AccountParts) narrowest(other AccountParts) AccountParts {
	out := p
	for _, part := range Parts {
		level := other.Level(part)
		if level != "" && (out.Level(part) == "" || !other.Allows(part, out.Level(part))) {
			out.set(part, level)
		}
	}
	return out
}

// Invalid levels and keys the connector takes no level for are errors: ignoring one would let the owner
// believe in a limit that does not hold.
func readAccountParts(f *INIFile, section, slug, provider string) (AccountParts, error) {
	out := AccountParts{}
	descriptor, _ := ConnectorDescriptorOf(provider)
	for _, part := range Parts {
		raw, written := f.Value(section, string(part))
		if !written {
			continue
		}
		if !slices.Contains(descriptor.LevelParts, part) {
			return out, fmt.Errorf("account %q: connector %q takes no level for %q: remove the key [%s] %s",
				slug, provider, part, section, part)
		}
		level := PartLevel(strings.ToLower(strings.TrimSpace(raw)))
		if !slices.Contains(partLevels[part], level) {
			return out, fmt.Errorf("account %q: unknown value %q of [%s] %s (expected one of %s)",
				slug, raw, section, part, joinLevels(partLevels[part]))
		}
		out.set(part, level)
	}
	return out, nil
}

func joinLevels(levels []PartLevel) string {
	names := make([]string, len(levels))
	for i, level := range levels {
		names[i] = string(level)
	}
	return strings.Join(names, "|")
}

// An unreadable level is an error, never "no limit".
func ProviderParts(f *INIFile, provider string) (AccountParts, error) {
	out := AccountParts{}
	if f == nil {
		return out, nil
	}
	spaces, err := ReadSpaces(f)
	if err != nil {
		return out, err
	}
	for _, account := range levelAccounts(spaces, provider) {
		if account.PartsError != nil {
			return AccountParts{}, account.PartsError
		}
		out = out.narrowest(account.Parts)
	}
	return out, nil
}

// Empty account: the call goes through none.
func PartsFor(f *INIFile, provider, account string) (AccountParts, error) {
	out, err := ProviderParts(f, provider)
	if err != nil || f == nil || account == "" {
		return out, err
	}
	spaces, err := ReadSpaces(f)
	if err != nil {
		return AccountParts{}, err
	}
	for _, own := range spaces.Accounts {
		if own.Slug != account || own.Provider != provider {
			continue
		}
		if own.PartsError != nil {
			return AccountParts{}, own.PartsError
		}
		out = out.narrowest(own.Parts)
	}
	return out, nil
}

// With none in use, all count: pausing everything never lifts a limit.
func levelAccounts(spaces SpaceAccounts, provider string) []Compte {
	paused := map[string]bool{}
	for _, space := range spaces.Spaces {
		paused[space.Slug] = !space.Active
	}
	all, used := []Compte{}, []Compte{}
	for _, account := range spaces.Accounts {
		if account.Provider != provider {
			continue
		}
		all = append(all, account)
		if account.Active && !paused[account.Space] {
			used = append(used, account)
		}
	}
	if len(used) == 0 {
		return all
	}
	return used
}

func UnreadableLevels(f *INIFile) []error {
	spaces, err := ReadSpaces(f)
	if err != nil {
		return nil // the command that reads the accounts refuses with the reason
	}
	var out []error
	for _, account := range spaces.Accounts {
		if account.PartsError != nil {
			out = append(out, account.PartsError)
		}
	}
	return out
}

// The narrowest level holds for all accounts sharing a connection; the owner is told so.
func DifferingPartsWarnings(f *INIFile, path string, tr *Translator) []string {
	spaces, err := ReadSpaces(f)
	if err != nil {
		return nil
	}
	var out []string
	for _, descriptor := range ConnectorCatalog {
		accounts, slugs, differ := levelAccounts(spaces, descriptor.Name), []string{}, []string{}
		for _, part := range descriptor.LevelParts {
			holds, said := AccountParts{}, map[PartLevel]bool{}
			for _, account := range accounts {
				said[account.Parts.Level(part)] = true
				holds = holds.narrowest(account.Parts)
			}
			if len(said) > 1 {
				differ = append(differ, string(part)+" = "+string(holds.Level(part)))
			}
		}
		for _, account := range accounts {
			slugs = append(slugs, account.Slug)
		}
		if len(differ) > 0 {
			out = append(out, tr.T("warn.config.levels_differ", StringParam("accounts", strings.Join(slugs, ", ")),
				StringParam("connector", descriptor.Name), StringParam("levels", strings.Join(differ, ", ")),
				StringParam("chemin", path)))
		}
	}
	return out
}

const CodePartLevel = "part_level"

// Refuses a use above the chosen level, naming the keys. A bare caller gets the part and level only,
// never an account or section. Reads the config alone, not the token's rights: a token may hold more.
// An unreadable config refuses.
func RequireLevel(f *INIFile, provider, account string, part Part, need PartLevel, tr *Translator, bare bool) error {
	holds, err := PartsFor(f, provider, account)
	if err != nil {
		if bare {
			return &AppError{Code: CodeConfigInvalid, Reason: tr.T("msg.levels.unreadable_bare")}
		}
		return &AppError{Code: CodeConfigInvalid, Reason: err.Error()}
	}
	if holds.Allows(part, need) {
		return nil
	}
	spaces, err := ReadSpaces(f)
	if err != nil {
		return &AppError{Code: CodeConfigInvalid, Reason: err.Error()}
	}
	keys := []string{}
	counted := levelAccounts(spaces, provider)
	if !slices.ContainsFunc(counted, func(one Compte) bool { return one.Slug == account }) {
		for _, one := range spaces.Accounts {
			if one.Slug == account && one.Provider == provider {
				counted = append(counted, one) // paused, its own keys still hold for its writes
			}
		}
	}
	for _, one := range counted {
		if !one.Parts.Allows(part, need) {
			keys = append(keys, "["+SectionAccount+"."+one.Slug+"] "+string(part))
		}
	}
	fix := "msg.levels.fix"
	if part == PartMail && need == LevelSend && holds.Mail == LevelDraft {
		fix = "msg.levels.fix_draft"
	}
	params := []Param{StringParam("keys", strings.Join(keys, ", ")), StringParam("part", string(part)),
		StringParam("level", string(holds.Level(part))), StringParam("need", string(need)),
		StringParam("connector", provider)}
	if bare {
		return &AppError{Code: CodePartLevel, Reason: tr.T("msg.levels.refused_bare", params...),
			Fix: tr.T(fix+"_bare", params...)}
	}
	return &AppError{Code: CodePartLevel, Reason: tr.T("msg.levels.refused", params...), Fix: tr.T(fix, params...)}
}

// An unreadable configuration turns nothing off here, so a failure is never hidden; reads and writes refuse it.
func PartOff(f *INIFile, provider string, part Part) bool {
	holds, err := ProviderParts(f, provider)
	return err == nil && !holds.Allows(part, LevelRead)
}

func gapPart(connector string) Part {
	if descriptor, _ := ConnectorDescriptorOf(connector); descriptor.Chats {
		return PartChat
	}
	return PartMail
}

// What is not read is not missing, so its gaps are left out.
func GapsOfReadParts(f *INIFile, gaps []RecordedGap) []RecordedGap {
	out := []RecordedGap{}
	for _, gap := range gaps {
		if !PartOff(f, gap.Connector, gapPart(gap.Connector)) {
			out = append(out, gap)
		}
	}
	return out
}
