package wire

import "testing"

func TestDecodeCharset(t *testing.T) {
	for _, tc := range []struct {
		labels    []string
		raw, want string
	}{
		{[]string{"", "utf-8", "utf8", "utf_8", "unknown"}, "café\xff", "café\uFFFD"},
		{[]string{"ascii", "us-ascii", "ansi_x3.4-1968"}, "hello", "hello"},
		{
			[]string{"iso-8859-1", "iso8859-1", "iso_8859-1", "iso88591", "latin1", "latin-1", "latin_1", "  \"ISO-8859-1\"  ", "'Latin1'"},
			"\xe9\xe0\xe7\xfc\xa4", "éàçü¤",
		},
		{
			[]string{"iso-8859-15", "iso8859-15", "iso_8859-15", "iso885915", "latin9", "latin-9", "latin_9"},
			"\xa4\xa6\xa8\xb4\xb8\xbc\xbd\xbe", "€ŠšŽžŒœŸ",
		},
		{
			[]string{"windows-1252", "cp1252", "cp-1252", "win-1252", "windows1252", " \"CP-1252\" "},
			"\x80\x91\x92\x93\x94\xfc", "€‘’“”ü",
		},
		{[]string{"latin1'", "\"latin1'", "iso-8859-10"}, "\xe9", "\uFFFD"},
	} {
		for _, label := range tc.labels {
			if got := DecodeCharset([]byte(tc.raw), label); got != tc.want {
				t.Errorf("DecodeCharset(%q, %q) = %q, want %q", tc.raw, label, got, tc.want)
			}
		}
	}
}

func TestWindows1252ExtraCharacters(t *testing.T) {
	raw := make([]byte, 32)
	for i := range raw {
		raw[i] = 0x80 + byte(i)
	}
	const want = "€\uFFFD‚ƒ„…†‡ˆ‰Š‹Œ\uFFFDŽ\uFFFD\uFFFD‘’“”•–—˜™š›œ\uFFFDžŸ"
	if got := DecodeCharset(raw, "windows-1252"); got != want {
		t.Errorf("Windows-1252 bytes 0x80–0x9F = %q, want %q", got, want)
	}
}

func TestDecodeHeader(t *testing.T) {
	for raw, want := range map[string]string{
		"plain":                       "plain",
		"=?UTF-8?B?Y2Fmw6k=?=":        "café",
		"=?iso-8859-1?Q?caf=E9?=":     "café",
		"=?iso88591?B?6Q==?=":         "é",
		"=?windows-1252?Q?=93hi=94?=": "“hi”",
		"=?cp-1252?Q?=80?=":           "€",
		"=?UTF-8?B?!!!?=":             "=?UTF-8?B?!!!?=",
	} {
		if got := DecodeHeader(raw); got != want {
			t.Errorf("DecodeHeader(%q) = %q, want %q", raw, got, want)
		}
	}
}

func TestDecodeTransfer(t *testing.T) {
	for _, tc := range []struct{ enc, raw, want string }{
		{" Base64 ", "Y2 Fm\r\nw6k=\t", "café"},
		{"base64", "Y2Fmw6k", "café"},
		{"quoted-printable", "caf=\r\n=C3=A9", "café"},
		{"7bit", "abc", "abc"},
		{"8bit", "\xe9", "\xe9"},
		{"base64", "not!valid", "not!valid"},
	} {
		if got := string(DecodeTransfer([]byte(tc.raw), tc.enc)); got != tc.want {
			t.Errorf("DecodeTransfer(%q, %q) = %q, want %q", tc.raw, tc.enc, got, tc.want)
		}
	}
}

func TestPartFileName(t *testing.T) {
	if got := PartFileName(" =?latin_1?Q?caf=E9.txt?= ", "other.txt"); got != "café.txt" {
		t.Errorf("disposition filename = %q", got)
	}
	if got := PartFileName("  ", " =?cp-1252?Q?=80.txt?= "); got != "€.txt" {
		t.Errorf("parameter filename = %q", got)
	}
}
