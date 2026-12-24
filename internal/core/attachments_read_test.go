package core

import (
	"errors"
	"testing"
)

func TestAttachmentReadWay(t *testing.T) {
	for _, test := range []struct {
		channelType string
		want        string
	}{
		{ChannelMail, AttachmentWayMail},
		{ChannelTypeChat1a1, AttachmentWayChat},
		{ChannelTypeGroupChat, AttachmentWayChat},
		{"notes", AttachmentWayChat},
		{"canal_equipe", AttachmentWayChat}, //nolint:misspell // stored channel type shared with Python
		{"", AttachmentWayChat},
	} {
		if got := AttachmentReadWay(test.channelType); got != test.want {
			t.Errorf("AttachmentReadWay(%q) = %q, want %q", test.channelType, got, test.want)
		}
	}
}

func TestStaleRetry(t *testing.T) {
	stale := error(&ConnectorError{Code: CodeExternal, StaleReference: true})
	plain := error(&ConnectorError{Code: CodeExternal})
	if !StaleRetry(stale, false) {
		t.Error("a stale reference must be retried once")
	}
	if StaleRetry(stale, true) {
		t.Error("a stale reference is never retried twice")
	}
	if StaleRetry(plain, false) {
		t.Error("an ordinary failure is not a stale reference")
	}
	if StaleRetry(errors.New("boom"), false) {
		t.Error("an error that is not a connector failure is never retried")
	}
}

func TestToSummariseAfterRead(t *testing.T) {
	if !ToSummariseAfterRead(false) {
		t.Error("a file without an agent summary is to summarise")
	}
	if ToSummariseAfterRead(true) {
		t.Error("a file the agent already summarised is not to summarise again")
	}
}

func TestAttachmentFilePath(t *testing.T) {
	for _, test := range []struct {
		dir, name, want string
	}{
		{"/pieces", "report.txt", "/pieces/report.txt"},
		{"/pieces", "../report.txt", "/pieces/report.txt"},
		{"/pieces", "a/b/report.txt", "/pieces/report.txt"},
		{"/pieces", `a\b.txt`, "/pieces/b.txt"},
		{"/pieces", "  spaced.txt  ", "/pieces/spaced.txt"},
	} {
		if got := AttachmentFilePath(test.dir, test.name); got != test.want {
			t.Errorf("AttachmentFilePath(%q, %q) = %q, want %q", test.dir, test.name, got, test.want)
		}
	}
}

func TestPiecesPath(t *testing.T) {
	if got := PiecesPath(SystemLinux, map[string]string{}, "/home/owner"); got != "/home/owner/.local/state/assistant/pieces" {
		t.Errorf("PiecesPath(linux) = %q", got)
	}
	if got := PiecesPath(SystemWindows, map[string]string{}, `C:\Users\owner`); got != `C:\Users\owner\AppData\Local\assistant\pieces` {
		t.Errorf("PiecesPath(windows) = %q", got)
	}
}
