// Pure parsing of Android SMS Gateway payloads (`IncomingMessage` and `MmsDownloadedAttachment`) into core values:
// UTC ISO instants, E.164 phone senders, attachment descriptors, channels and messages. No network, no clock.

package smsgateway

import (
	"cmp"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/connectors/wire"
	"github.com/human-in-command/visum/internal/core"
)

// parseInboxItems reads a bare JSON array or an object holding `messages`, `items`, or `results` as a JSON array.
// ok is false when the payload is unreadable or holds no list, so a 200 error page never reads as an empty inbox.
func parseInboxItems(body []byte) ([]map[string]any, int, bool) {
	decoded, ok := wire.DecodeJSON(body)
	if !ok {
		return nil, 0, false
	}
	if list, isList := decoded.([]any); isList {
		return wire.ToObjects(list), len(list), true
	}
	obj, isObj := decoded.(map[string]any)
	if !isObj {
		return nil, 0, false
	}
	for _, key := range []string{"messages", "items", "results"} {
		if list, isList := obj[key].([]any); isList {
			return wire.ToObjects(list), len(list), true
		}
	}
	return nil, 0, false
}

// withoutPrefix strips the `sms:` prefix when present.
func withoutPrefix(ref any) string {
	s := wire.String(ref)
	if len(s) >= len(RefPrefix)+1 && strings.EqualFold(s[:len(RefPrefix)+1], RefPrefix+":") {
		return strings.TrimSpace(s[len(RefPrefix)+1:])
	}
	return s
}

func channelRefFor(rawOrPhone, defaultCountryCode string) string {
	trimmed := strings.TrimSpace(rawOrPhone)
	if trimmed == "" {
		return ""
	}
	if phone, ok := core.TryNormalizePhoneNumber(trimmed, nil, defaultCountryCode); ok {
		return RefPrefix + ":" + phone
	}
	if bare := withoutPrefix(trimmed); bare != "" {
		return RefPrefix + ":" + bare
	}
	return ""
}

func memberFromPhone(phone string) core.SourcePerson {
	return core.SourcePerson{
		Name:        phone,
		Phone:       phone,
		MessagingID: RefPrefix + ":" + phone,
	}
}

// instantISO converts an RFC 3339 string or an epoch (seconds or milliseconds) to UTC `...Z`; "" when unreadable.
func instantISO(value any) string {
	switch typed := value.(type) {
	case nil, bool:
		return ""
	case string:
		s := strings.TrimSpace(typed)
		if s == "" {
			return ""
		}
		if isNumericText(s) {
			if f, err := strconv.ParseFloat(s, 64); err == nil {
				return epochISO(f)
			}
		}
		if t, err := core.ParseUTC(s); err == nil {
			return core.ToUTCISO(t)
		}
		return ""
	default:
		if n := wire.Int64(value); n != nil {
			return epochISO(float64(*n))
		}
		if f, ok := floatValue(value); ok {
			return epochISO(f)
		}
		return ""
	}
}

func isNumericText(s string) bool {
	s = strings.TrimPrefix(s, "-")
	if s == "" {
		return false
	}
	dots := 0
	for _, r := range s {
		if r == '.' {
			dots++
			if dots > 1 {
				return false
			}
			continue
		}
		if r < '0' || r > '9' {
			return false
		}
	}
	return s != "."
}

func floatValue(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case interface{ Float64() (float64, error) }:
		f, err := n.Float64()
		return f, err == nil
	}
	return 0, false
}

func epochISO(value float64) string {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return ""
	}
	seconds := value
	if math.Abs(value) >= 1e12 {
		seconds = value / 1000.0
	}
	if seconds < -62135596800 || seconds > 253402300799 {
		return ""
	}
	return core.ToUTCISO(time.Unix(int64(math.Floor(seconds)), 0).UTC())
}

// attachmentFiles normalizes `attachments[]` from an `IncomingMessage` with id `<msgID>::<partID>`.
func attachmentFiles(raw map[string]any, msgID string) []core.SourceFile {
	if msgID == "" {
		return nil
	}
	list, _ := raw["attachments"].([]any)
	var files []core.SourceFile
	for _, att := range wire.ToObjects(list) {
		partID := wire.String(att["partId"])
		if partID == "" {
			continue
		}
		var size int64
		if n := wire.Int64(att["size"]); n != nil && *n > 0 {
			size = *n
		}
		name := wire.String(att["name"])
		if name == "" {
			name = "piece-" + wire.SafeFileName(partID)
		} else {
			name = wire.SafeFileName(name)
		}
		contentType := wire.String(att["contentType"])
		if contentType == "" {
			contentType = "application/octet-stream"
		}
		files = append(files, core.SourceFile{
			ID:   msgID + "::" + partID,
			Name: name,
			Type: contentType,
			Size: size,
		})
	}
	return files
}

// parseMessage normalizes one `IncomingMessage` into a core.SourceMessage. The gateway inbox reports no read state,
// so Read stays nil. Unusable items without an id or timestamp are skipped.
func parseMessage(raw map[string]any, defaultCountryCode string) (core.SourceMessage, bool) {
	if raw == nil {
		return core.SourceMessage{}, false
	}
	msgID := withoutPrefix(raw["id"])
	receivedAt := instantISO(raw["createdAt"])
	if msgID == "" || receivedAt == "" {
		return core.SourceMessage{}, false
	}
	sender := wire.String(raw["sender"])
	tel, ok := core.TryNormalizePhoneNumber(sender, nil, defaultCountryCode)
	chRef := channelRefFor(sender, defaultCountryCode)
	if chRef == "" {
		chRef = RefPrefix + ":" + msgID
	}
	author := core.SourcePerson{Name: sender}
	if ok {
		author.Phone = tel
		author.MessagingID = RefPrefix + ":" + tel
	}
	files := attachmentFiles(raw, msgID)
	return core.SourceMessage{
		ChannelRef:      chRef,
		Ref:             RefPrefix + ":" + msgID,
		ConversationRef: chRef,
		Author:          author,
		FromOwner:       false,
		ReceivedAt:      receivedAt,
		Body:            wire.TruncateRunes(wire.RawString(raw["contentPreview"]), core.SourceBodyMaxRunes),
		HasAttachments:  len(files) > 0,
		Attachments:     files,
	}, true
}

func normalizeMessages(raws []map[string]any, defaultCountryCode string) []core.SourceMessage {
	out := make([]core.SourceMessage, 0, len(raws))
	for _, raw := range raws {
		if msg, ok := parseMessage(raw, defaultCountryCode); ok {
			out = append(out, msg)
		}
	}
	slices.SortStableFunc(out, func(a, b core.SourceMessage) int {
		if c := strings.Compare(a.ReceivedAt, b.ReceivedAt); c != 0 {
			return c
		}
		return strings.Compare(a.Ref, b.Ref)
	})
	return out
}

func channelFromMessage(msg core.SourceMessage) core.SourceChannel {
	var members []core.SourcePerson
	if msg.Author.Phone != "" {
		members = []core.SourcePerson{memberFromPhone(msg.Author.Phone)}
	}
	title := cmp.Or(msg.Author.Phone, strings.TrimSpace(msg.Author.Name), msg.ChannelRef)
	return core.SourceChannel{
		Ref:     msg.ChannelRef,
		Type:    core.ChannelTypeChat1a1,
		Title:   title,
		Members: members,
	}
}
