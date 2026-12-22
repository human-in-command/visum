// Pure collection cursor rules (ported from `assistant/collecte.py`): pass kinds, section
// partitioning, cursor parsing, multi-pass cursor merging and per-item error rollback. Two passes
// of different kinds (e.g. Teams vs mails+agenda) never overwrite each other's sections, and any
// failed chat, mail or event leaves its cursor unchanged so the next pass reads it again.
// No database, no clock, no I/O.

package core

import (
	"bytes"
	"encoding/json"
	"strings"
)

// Collection pass kinds (`genre_passe`).
const (
	PassKindComplete = "complete"
	PassKindMails    = "mails"
	PassKindChats    = "teams"
	PassKindNotes    = "notes"
)

// PassOptions selects which sources a collection pass reads (`genre_passe`).
type PassOptions struct {
	TeamsOnly    bool
	NotesOnly    bool
	WithoutTeams bool
}

// PassKind returns the canonical pass kind from options (`genre_passe`): "teams", "notes", "mails",
// or "complete".
func PassKind(opts PassOptions) string {
	switch {
	case opts.TeamsOnly:
		return PassKindChats
	case opts.NotesOnly:
		return PassKindNotes
	case opts.WithoutTeams:
		return PassKindMails
	default:
		return PassKindComplete
	}
}

// PassLabel returns the stored `passe.connecteur` label (`etiquette_passe`): Teams and notes passes
// carry the `:teams` suffix so health and status distinguish them from mail/agenda passes.
func PassLabel(system, kind string) string {
	if kind == PassKindChats || kind == PassKindNotes {
		return system + ":teams"
	}
	return system
}

// CursorSectionsForPass returns the cursor keys owned by a pass kind (`SECTIONS_CURSEURS`).
func CursorSectionsForPass(kind string) []string {
	switch kind {
	case PassKindMails:
		return []string{"mails_vus", "mails_reprise", "mails_indesirables", "agenda"} //nolint:misspell // cursor keys shared with Python
	case PassKindChats:
		return []string{
			"chats", "canaux_equipe", "canaux_equipe_le", "canaux_equipe_incomplet",
			"canaux_equipe_pause_jusqu_a", "canaux_equipe_reprise_depuis", "notes",
		}
	case PassKindNotes:
		return []string{"notes"}
	default:
		return []string{
			"mails_vus", "mails_reprise", "mails_indesirables", "agenda", //nolint:misspell // cursor keys shared with Python
			"chats", "canaux_equipe", "canaux_equipe_le", "canaux_equipe_incomplet",
			"canaux_equipe_pause_jusqu_a", "canaux_equipe_reprise_depuis", "notes",
		}
	}
}

// ParseCursorValue decodes the JSON object held by a CursorRow (`valeur_curseurs`), returning an
// empty ConnectorCursors map when the row is nil, empty or unreadable.
func ParseCursorValue(row *CursorRow) ConnectorCursors {
	out := ConnectorCursors{}
	if row == nil || strings.TrimSpace(row.Value) == "" {
		return out
	}
	if err := json.Unmarshal([]byte(row.Value), &out); err != nil || out == nil {
		return ConnectorCursors{}
	}
	return out
}

// MergeCursors merges fresh cursor sections into current (`fusion_curseurs`): only keys listed in
// writtenSections are taken from fresh; all other keys stay as read from SQLite at write time so
// concurrent passes of different kinds never clobber one another. `limites_signalees` is unioned.
func MergeCursors(current, fresh ConnectorCursors, writtenSections []string) ConnectorCursors {
	out := cloneCursors(current)
	for _, key := range writtenSections {
		if raw, ok := fresh[key]; ok {
			out[key] = cloneRawJSON(raw)
		}
	}
	if containsString(writtenSections, "canaux_equipe_incomplet") {
		if _, hasTeam := fresh["canaux_equipe"]; hasTeam && jsonIsFalsy(fresh["canaux_equipe_incomplet"]) {
			delete(out, "canaux_equipe_incomplet")
		}
	}
	if v, ok := fresh["v"]; ok && !jsonIsNull(v) {
		out["v"] = cloneRawJSON(v)
	} else if _, hasV := out["v"]; !hasV {
		out["v"] = json.RawMessage("1")
	}
	limits := mergeUniqueStrings(decodeStringSlice(current["limites_signalees"]),
		decodeStringSlice(fresh["limites_signalees"]))
	if encoded, err := json.Marshal(limits); err == nil {
		out["limites_signalees"] = encoded
	}
	return out
}

// CursorsAfterErrors rolls back individual failed chats, mails and events in next to their values
// in previous (`curseurs_apres_erreurs`) so the next pass reads them again. If "notes" was absent
// from previous and a notes chat failed, "notes" is dropped so seeding stays initial.
func CursorsAfterErrors(previous, next ConnectorCursors,
	failedChats, failedMails, failedEvents []string) ConnectorCursors {
	out := cloneCursors(next)
	rollbackFailedChats(previous, out, failedChats)
	if len(failedMails) > 0 {
		if mails, ok := decodeStringSliceStrict(out["mails_vus"]); ok {
			failed := toStringSet(failedMails)
			kept := make([]string, 0, len(mails))
			for _, id := range mails {
				if !failed[id] {
					kept = append(kept, id)
				}
			}
			if encoded, err := json.Marshal(kept); err == nil {
				out["mails_vus"] = encoded
			}
		}
	}
	if len(failedEvents) > 0 {
		rollbackSectionMapEntries(previous, out, "agenda", failedEvents)
	}
	return out
}

func rollbackFailedChats(previous, out ConnectorCursors, failedChats []string) {
	if len(failedChats) == 0 {
		return
	}
	_, hadNotes := previous["notes"]
	remaining := make([]string, 0, len(failedChats))
	for _, ref := range failedChats {
		if !hadNotes {
			if notesMap, ok := decodeObjectMap(out["notes"]); ok {
				if _, exists := notesMap[ref]; exists {
					delete(out, "notes")
					continue
				}
			}
		}
		remaining = append(remaining, ref)
	}
	if len(remaining) == 0 {
		return
	}
	for _, key := range []string{"chats", "canaux_equipe", "notes"} {
		rollbackSectionMapEntries(previous, out, key, remaining)
	}
}

func rollbackSectionMapEntries(previous, out ConnectorCursors, section string, refs []string) {
	nextMap, ok := decodeObjectMap(out[section])
	if !ok {
		return
	}
	prevMap, _ := decodeObjectMap(previous[section])
	changed := false
	for _, ref := range refs {
		if prevVal, existed := prevMap[ref]; existed && !jsonIsNull(prevVal) {
			nextMap[ref] = cloneRawJSON(prevVal)
			changed = true
		} else if _, present := nextMap[ref]; present {
			delete(nextMap, ref)
			changed = true
		}
	}
	if changed {
		if encoded, err := json.Marshal(nextMap); err == nil {
			out[section] = encoded
		}
	}
}

// AfterForNoteRead returns the `after` bound when re-reading a notes chat (`apres_pour_lecture`):
// the latest stored message timestamp, else the first element of the notes cursor `[date, id]`,
// else "".
func AfterForNoteRead(lastInDB string, noteCursor json.RawMessage) string {
	if lastInDB != "" {
		return lastInDB
	}
	var pair []json.RawMessage
	if len(noteCursor) == 0 || json.Unmarshal(noteCursor, &pair) != nil || len(pair) == 0 {
		return ""
	}
	var first string
	if json.Unmarshal(pair[0], &first) != nil {
		return ""
	}
	return first
}

func cloneCursors(in ConnectorCursors) ConnectorCursors {
	out := make(ConnectorCursors, len(in))
	for k, v := range in {
		out[k] = cloneRawJSON(v)
	}
	return out
}

func cloneRawJSON(in json.RawMessage) json.RawMessage {
	if in == nil {
		return nil
	}
	return append(json.RawMessage(nil), in...)
}

func jsonIsNull(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	return len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null"))
}

func jsonIsFalsy(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	return len(trimmed) == 0 ||
		bytes.Equal(trimmed, []byte("null")) ||
		bytes.Equal(trimmed, []byte("false")) ||
		bytes.Equal(trimmed, []byte("0")) ||
		bytes.Equal(trimmed, []byte(`""`)) ||
		bytes.Equal(trimmed, []byte("[]")) ||
		bytes.Equal(trimmed, []byte("{}"))
}

func decodeObjectMap(raw json.RawMessage) (map[string]json.RawMessage, bool) {
	if jsonIsNull(raw) {
		return nil, false
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil || m == nil {
		return nil, false
	}
	return m, true
}

func decodeStringSlice(raw json.RawMessage) []string {
	list, _ := decodeStringSliceStrict(raw)
	return list
}

func decodeStringSliceStrict(raw json.RawMessage) ([]string, bool) {
	if jsonIsNull(raw) {
		return nil, false
	}
	var list []string
	if err := json.Unmarshal(raw, &list); err != nil || list == nil {
		return nil, false
	}
	return list, true
}

func mergeUniqueStrings(a, b []string) []string {
	out := make([]string, 0, len(a)+len(b))
	seen := make(map[string]bool, len(a)+len(b))
	for _, s := range a {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	for _, s := range b {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

func toStringSet(list []string) map[string]bool {
	out := make(map[string]bool, len(list))
	for _, s := range list {
		out[s] = true
	}
	return out
}

// CursorsMayAdvance says whether a pass writes the cursors its source gave it. A pass that failed at its source never
// does, whatever it gathered: the next pass reads again what this one could not read, so no message is lost.
func CursorsMayAdvance(gathered bool, passError string) bool {
	return gathered && passError == ""
}
