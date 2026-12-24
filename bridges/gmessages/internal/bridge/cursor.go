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
	ID string `json:"id"`
	TS int64  `json:"ts"`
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

// An empty string decodes to (nil, nil).
func DecodeCursor(encoded string) (*gmproto.Cursor, error) {
	s := strings.TrimSpace(encoded)
	if s == "" {
		return nil, nil
	}
	if len(s) > maxCursorEncodedLen {
		return nil, ErrInvalidCursor
	}
	raw, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return nil, ErrInvalidCursor
	}
	var wc wireCursor
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&wc); err != nil {
		return nil, ErrInvalidCursor
	}
	if strings.TrimSpace(wc.ID) == "" || wc.TS < 0 {
		return nil, ErrInvalidCursor
	}
	return &gmproto.Cursor{
		LastItemID:        wc.ID,
		LastItemTimestamp: wc.TS,
	}, nil
}
