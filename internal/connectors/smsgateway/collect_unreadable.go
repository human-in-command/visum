// The messages of an inbox answer that cannot be read: one without a readable `id`, or without a readable `createdAt`.
// As an IMAP mail that cannot be read, such a message is set aside, never dropped in silence: a warning names it and a
// gap of reason unreadable_message is recorded. The margin of a pass reads the same messages again at every pass, so a
// gap is keyed by its message and recorded once while it stays open (core.CollectionGap.Once). Pure.

package smsgateway

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	"github.com/human-in-command/visum/internal/core"
)

// unreadableMessage is one message of an answer that cannot be read: its reference (the message's own when it has an
// id, else a fingerprint of its content), the field that cannot be read, and the gap it is recorded as.
type unreadableMessage struct {
	Ref   string
	Field string
	Gap   core.CollectionGap
}

// unreadableMessages lists the messages of an answer that no message can be made of, each once: two copies of the same
// unreadable message are named once.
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

// fingerprint is a short, stable digest of a message as the gateway sent it: the same message is the same key at
// every pass, and no field of it is shown.
func fingerprint(raw map[string]any) string {
	encoded, err := json.Marshal(raw)
	if err != nil {
		encoded = []byte("unencodable")
	}
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:8])
}
