// Keyed by message and recorded once while open (core.CollectionGap.Once): the margin reads it again each pass.

package smsgateway

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	"github.com/human-in-command/visum/internal/core"
)

type unreadableMessage struct {
	Ref   string
	Field string
	Gap   core.CollectionGap
}

func unreadableMessages(raws []map[string]any) []unreadableMessage {
	var out []unreadableMessage
	seen := map[string]bool{}
	for _, raw := range raws {
		id := withoutPrefix(raw["id"])
		at := instantISO(raw["createdAt"])
		if id != "" && at != "" {
			continue
		}
		item := unreadableMessage{Field: "createdAt"}
		if id == "" {
			item.Field = "id"
			item.Ref = RefPrefix + ":?" + fingerprint(raw)
		} else {
			item.Ref = RefPrefix + ":" + id
		}
		if seen[item.Ref] {
			continue
		}
		seen[item.Ref] = true
		item.Gap = core.CollectionGap{Channel: item.Ref, From: at, To: at, Reason: core.GapUnreadableMessage, Once: true}
		out = append(out, item)
	}
	return out
}

// The same message is the same key at every pass; no field of it is shown.
func fingerprint(raw map[string]any) string {
	encoded, err := json.Marshal(raw)
	if err != nil {
		encoded = []byte("unencodable")
	}
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:8])
}
