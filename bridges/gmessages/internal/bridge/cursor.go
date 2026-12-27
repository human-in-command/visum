package bridge

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"

	"go.mau.fi/mautrix-gmessages/pkg/libgm/gmproto"
)

const maxCursorEncodedLen = 512

type wireCursor struct {
	ID       string `json:"id"`
	TS       int64  `json:"ts"`
	Mirrored bool   `json:"m,omitempty"`
}

var ErrInvalidCursor = errors.New("invalid cursor")

// Returns "" when the cursor is nil or has no item ID.
func EncodeCursor(c *gmproto.Cursor) string {
	if c == nil || strings.TrimSpace(c.GetLastItemID()) == "" {
		return ""
	}
	raw, err := json.Marshal(wireCursor{
		ID: c.GetLastItemID(),
		TS: c.GetLastItemTimestamp(),
	})
	if err != nil {
		return ""
	}
	return base64.RawURLEncoding.EncodeToString(raw)
}

func encodeMirrorCursor(id string, ts int64) string {
	raw, err := json.Marshal(wireCursor{ID: id, TS: ts, Mirrored: true})
	if err != nil {
		return ""
	}
	return base64.RawURLEncoding.EncodeToString(raw)
}

// An empty string decodes to (nil, nil).
func DecodeCursor(encoded string) (*gmproto.Cursor, error) {
	cursor, _, err := decodeListCursor(encoded)
	return cursor, err
}

func decodeListCursor(encoded string) (*gmproto.Cursor, bool, error) {
	s := strings.TrimSpace(encoded)
	if s == "" {
		return nil, false, nil
	}
	if len(s) > maxCursorEncodedLen {
		return nil, false, ErrInvalidCursor
	}
	raw, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return nil, false, ErrInvalidCursor
	}
	var wc wireCursor
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&wc); err != nil {
		return nil, false, ErrInvalidCursor
	}
	if strings.TrimSpace(wc.ID) == "" || wc.TS < 0 {
		return nil, false, ErrInvalidCursor
	}
	return &gmproto.Cursor{
		LastItemID:        wc.ID,
		LastItemTimestamp: wc.TS,
	}, wc.Mirrored, nil
}
