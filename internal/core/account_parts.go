// The parts of an account (mail, calendar, chat) and the level the owner chose for each, read from the keys of
// `[compte.<slug>]` (visum#908). A key that is absent restricts nothing: the account behaves as it did before these
// keys existed. Pure: a parsed configuration in, levels out.

package core

import (
	"fmt"
	"slices"
	"strings"
)

// Part is a part of an account. Its value is the name of its key in the configuration.
type Part string

// The parts an account may have.
const (
	PartMail     Part = "mail"
	PartCalendar Part = "calendar"
	PartChat     Part = "chat"
)

// PartLevel is how much of a part Visum may use; "" says the owner chose nothing.
type PartLevel string

// The levels. A part takes only those partLevels lists for it.
const (
	LevelOff   PartLevel = "off"
	LevelRead  PartLevel = "read"
	LevelDraft PartLevel = "draft" // leaves a mail as a draft, sends nothing
	LevelSend  PartLevel = "send"
	LevelWrite PartLevel = "write"
)

// Parts is every part, in the order they are told.
var Parts = []Part{PartMail, PartCalendar, PartChat}

// partLevels are the levels of each part, the narrowest first.
var partLevels = map[Part][]PartLevel{
	PartMail:     {LevelOff, LevelRead, LevelDraft, LevelSend},
	PartCalendar: {LevelOff, LevelRead, LevelWrite},
	PartChat:     {LevelOff, LevelRead, LevelSend},
}

// AccountParts are the levels chosen for an account, "" for a part its section says nothing about.
type AccountParts struct {
	Mail     PartLevel
	Calendar PartLevel
	Chat     PartLevel
}

// Level is the level chosen for a part, "" when none was.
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

// Chosen says whether any part has a level: without one, nothing changes for the account.
func (p AccountParts) Chosen() bool { return p != AccountParts{} }

// Allows says whether a use of a part that needs the level `need` is within what was chosen. A part without a level
// allows everything; a part or a level that does not exist allows nothing.
func (p AccountParts) Allows(part Part, need PartLevel) bool {
	levels := partLevels[part]
	wanted := slices.Index(levels, need)
	if wanted < 0 {
		return false
	}
	chosen := p.Level(part)
	return chosen == "" || slices.Index(levels, chosen) >= wanted
}

// narrowest keeps, for each part, the narrower of the two levels; a level wins over none.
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

// readAccountParts reads the levels of one account section. A value that is not a level of its part, and a key the
// connector takes no level for, are errors that name the key: ignoring one would let the owner believe in a limit that
// does not hold.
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

// ProviderParts are the levels that hold for a connector whose accounts share one stored connection: for each part,
// the narrowest level any of its accounts in use chose. A level of this connector that cannot be read is an error,
// never "no limit".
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

// PartsFor are the levels that hold for a write made through one account: those of the connector, narrowed by the
// account's own keys, in use or paused. account is its slug, "" when the call goes through none.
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

// levelAccounts are the accounts of a connector whose keys count: those in use, neither paused nor in a paused space.
// With none in use they all count: pausing everything never lifts a limit.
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

// UnreadableLevels are the level keys that cannot be read, one error per account.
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

// DifferingPartsWarnings words, once per connector, accounts that share one connection and do not say the same
// levels: the narrowest holds for all of them, and the owner is told so.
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

// CodePartLevel refuses a write above the level the owner chose for its part.
const CodePartLevel = "part_level"

// RequireLevel refuses a use of a part that needs more than the level chosen for the accounts of a connector, naming
// the keys that say so. bare is for a caller whose key has a reach: it is told the part and the level, never an account
// nor a section it may not know of. It reads the configuration alone, never the rights of a token: a token may hold more than what
// was chosen. A configuration that cannot be read refuses.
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
			keys = append(keys, "[compte."+one.Slug+"] "+string(part))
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

// PartOff says whether a readable configuration turns a part off for the accounts of a connector. A configuration that
// cannot be read turns nothing off here: what is told of a failure or of a gap is never hidden by it. Reading and
// writing refuse such a configuration by themselves.
func PartOff(f *INIFile, provider string, part Part) bool {
	holds, err := ProviderParts(f, provider)
	return err == nil && !holds.Allows(part, LevelRead)
}

// gapPart is the part a recorded gap belongs to: a connector with chats records its gaps on a chat, the others on a
// mail folder (GapFillOfGap).
func gapPart(connector string) Part {
	if descriptor, _ := ConnectorDescriptorOf(connector); descriptor.Chats {
		return PartChat
	}
	return PartMail
}

// GapsOfReadParts leaves out the gaps of a part that is off: what is not read is not missing.
func GapsOfReadParts(f *INIFile, gaps []RecordedGap) []RecordedGap {
	out := []RecordedGap{}
	for _, gap := range gaps {
		if !PartOff(f, gap.Connector, gapPart(gap.Connector)) {
			out = append(out, gap)
		}
	}
	return out
}
