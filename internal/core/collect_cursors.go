// Two passes of different kinds never overwrite each other's sections. A failed chat, mail or event keeps its cursor,
// so the next pass reads it again.

package core

import (
	"bytes"
	"encoding/json"
	"strings"
)

const (
	PassKindComplete = "complete"
	PassKindMails    = "mails"
	PassKindChats    = "teams"
	PassKindNotes    = "notes"
)

type PassOptions struct {
	TeamsOnly    bool
	NotesOnly    bool
	WithoutTeams bool
}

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

func PassLabel(system, kind string) string {
	if kind == PassKindChats || kind == PassKindNotes {
		return system + ":teams"
	}
	return system
}

func CursorSectionsForPass(kind string) []string {
	switch kind {
	case PassKindMails:
		return []string{"mails_vus", "mails_reprise", "mails_indesirables", "agenda"} //nolint:misspell // cursor keys shared with Python
	case PassKindChats:
		return []string{
			"chats", "canaux_equipe", "canaux_equipe_le", "canaux_equipe_incomplet",
			"canaux_equipe_pause_jusqu_a", "canaux_equipe_reprise_depuis", "notes", "chats_full_at",
		}
	case PassKindNotes:
		return []string{"notes"}
	default:
		return []string{
			"mails_vus", "mails_reprise", "mails_indesirables", "agenda", //nolint:misspell // cursor keys shared with Python
			"chats", "canaux_equipe", "canaux_equipe_le", "canaux_equipe_incomplet",
			"canaux_equipe_pause_jusqu_a", "canaux_equipe_reprise_depuis", "notes", "chats_full_at",
		}
	}
}

// An empty map when the row is nil, empty or unreadable.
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

// Only the written sections come from fresh; the others stay as read at write time, so concurrent passes
// never clobber one another.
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

// Failed items roll back so the next pass reads them again; a notes cursor absent before is dropped, so seeding
// stays initial.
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

// "" when neither is known.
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

// A pass that failed at its source never advances its cursors, whatever it gathered: the next pass reads again
// what it missed, so no message is lost.
func CursorsMayAdvance(gathered bool, passError string) bool {
	return gathered && passError == ""
}
