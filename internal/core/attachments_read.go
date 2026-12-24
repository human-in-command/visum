package core

import (
	"errors"
	"path"
	"strings"
)

const (
	AttachmentWayMail = "mail"
	AttachmentWayChat = "chat"
)

// Only the mail way retries a stale reference: a chat message is found again by its conversation, never by a moved id.
func AttachmentReadWay(channelType string) string {
	if channelType == ChannelMail {
		return AttachmentWayMail
	}
	return AttachmentWayChat
}

// One retry, and only for a stale remote id; any other error goes up as it is.
func StaleRetry(err error, retried bool) bool {
	var failure *ConnectorError
	return !retried && errors.As(err, &failure) && failure.StaleReference
}

func ToSummariseAfterRead(hasAgentSummary bool) bool { return !hasAgentSummary }

// Stored under the pieces directory; a separator only ever names a file, so the name never leaves it.
func AttachmentFilePath(dir, name string) string {
	clean := strings.ReplaceAll(name, "\\", "/")
	return path.Join(dir, path.Base(strings.TrimSpace(clean)))
}

// The environment override is read by the platform layer, not here.
func PiecesPath(system System, env map[string]string, home string) string {
	return joinPath(system, Dirs(system, env, home).Etat, "pieces")
}
