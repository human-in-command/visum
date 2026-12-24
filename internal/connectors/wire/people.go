package wire

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"maps"
	"regexp"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

func PersonKey(m core.SourcePerson) string {
	for _, key := range []string{m.MessagingID, m.Phone, m.AccountID, m.Mail} {
		if key != "" {
			return key
		}
	}
	return ""
}

func MergePeople(groups ...[]core.SourcePerson) []core.SourcePerson {
	seen := map[string]bool{}
	out := []core.SourcePerson{}
	for _, group := range groups {
		for _, member := range group {
			key := PersonKey(member)
			if key != "" && seen[key] {
				continue
			}
			if key != "" {
				seen[key] = true
			}
			out = append(out, member)
		}
	}
	return out
}

func CloneCursors(src core.ConnectorCursors) core.ConnectorCursors {
	out := make(core.ConnectorCursors, len(src))
	maps.Copy(out, src)
	return out
}

func SetChatCursors(base core.ConnectorCursors, chats any) (core.ConnectorCursors, error) {
	encoded, err := json.Marshal(chats)
	if err != nil {
		return nil, err
	}
	cursors := CloneCursors(base)
	cursors["v"] = json.RawMessage("1")
	cursors["chats"] = encoded
	return cursors, nil
}

// An unreadable entry is skipped; only an absent or unreadable chats map restarts the pass.
func ParseChatCursors[T any](cursors core.ConnectorCursors, normalizeKey func(string) string) (prev map[string]T, initial bool) {
	prev = map[string]T{}
	trimmed := bytes.TrimSpace(cursors["chats"])
	if len(trimmed) == 0 || string(trimmed) == "null" {
		return prev, true
	}
	var rawMap map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &rawMap); err != nil || rawMap == nil {
		return prev, true
	}
	for key, rawVal := range rawMap {
		id := key
		if normalizeKey != nil {
			id = normalizeKey(key)
		}
		if id == "" {
			continue
		}
		valTrimmed := bytes.TrimSpace(rawVal)
		if len(valTrimmed) == 0 || valTrimmed[0] != '{' {
			continue
		}
		var cur T
		if err := json.Unmarshal(valTrimmed, &cur); err != nil {
			continue
		}
		prev[id] = cur
	}
	return prev, false
}

var (
	unsafeKeyRe      = regexp.MustCompile(`[^A-Za-z0-9._-]`)
	unsafeKeyColonRe = regexp.MustCompile(`[^A-Za-z0-9._:-]`)
)

// Stable for one confirmed pre-flight and one target.
// At most 255 characters of [A-Za-z0-9._-], or of [A-Za-z0-9._:-] when the bridge accepts a colon.
func IdempotencyKey(preflightID, targetRef string, allowColon bool) string {
	sum := sha256.Sum256([]byte(preflightID + "|" + targetRef))
	digest := hex.EncodeToString(sum[:])[:20]
	raw := "visum-" + preflightID + "-" + digest
	re := unsafeKeyRe
	if allowColon {
		re = unsafeKeyColonRe
	}
	cleaned := re.ReplaceAllString(raw, "-")
	if len(cleaned) > 255 {
		return cleaned[:255]
	}
	return cleaned
}

// "" keeps everything.
func UnknownChatThreshold(cursorTimes, messageTimes []string) string {
	delta := time.Hour
	pivot := latest(cursorTimes)
	if pivot == "" {
		delta = 24 * time.Hour
		pivot = latest(messageTimes)
	}
	if pivot == "" {
		return ""
	}
	t, err := core.ParseUTC(pivot)
	if err != nil {
		return ""
	}
	return core.ToUTCISO(t.Add(-delta))
}

func latest(instants []string) string {
	best := ""
	for _, at := range instants {
		if at > best {
			best = at
		}
	}
	return best
}
