package imap

import (
	"encoding/base64"
	"encoding/binary"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

var mailboxBase64 = base64.NewEncoding("ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+,").
	WithPadding(base64.NoPadding).Strict()

func mailboxArg(folder string) imapArg { return stringArg(encodeMailboxName(folder)) }

func encodeMailboxName(name string) string {
	if isModifiedUTF7(name) {
		return name
	}
	var out strings.Builder
	var pending []uint16
	flush := func() {
		if len(pending) == 0 {
			return
		}
		raw := make([]byte, 0, 2*len(pending))
		for _, unit := range pending {
			raw = binary.BigEndian.AppendUint16(raw, unit)
		}
		out.WriteString("&" + mailboxBase64.EncodeToString(raw) + "-")
		pending = pending[:0]
	}
	for _, r := range name {
		if r < 0x20 || r > 0x7E {
			pending = utf16.AppendRune(pending, r)
			continue
		}
		flush()
		out.WriteRune(r)
		if r == '&' {
			out.WriteByte('-')
		}
	}
	flush()
	return out.String()
}

func isModifiedUTF7(name string) bool {
	if !isPrintableASCII(name) {
		return false
	}
	for {
		_, after, found := strings.Cut(name, "&")
		if !found {
			return true
		}
		run, rest, closed := strings.Cut(after, "-")
		if !closed || run != "" && !isShiftedRun(run) {
			return false
		}
		name = rest
	}
}

func isShiftedRun(run string) bool {
	raw, err := mailboxBase64.DecodeString(run)
	if err != nil || len(raw)%2 != 0 {
		return false
	}
	units := make([]uint16, len(raw)/2)
	for i := range units {
		units[i] = binary.BigEndian.Uint16(raw[2*i:])
	}
	for _, r := range utf16.Decode(units) {
		if r == utf8.RuneError || r >= 0x20 && r <= 0x7E {
			return false
		}
	}
	return true
}
