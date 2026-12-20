// Attachment reads of the Google Messages adapter: finding the files of a message among the recent chats, and downloading
// one decrypted file in memory. The id of a file is `<conversation>::<message>::<part>`, and each part is checked before
// it enters a path.

package gmessages

import (
	"context"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/human-in-command/visum/internal/connectors/wire"
	"github.com/human-in-command/visum/internal/core"
)

const defaultAttachmentMaxBytes int64 = 25 << 20

var contentDispositionNameRe = regexp.MustCompile(`(?i)filename\s*=\s*(?:"((?:[^"\\]|\\.)*)"|([^;\s]+))`)

// ListAttachments searches the recent chats for the message and returns its files. When a chat could not be read and
// the message was not found elsewhere, that failure is returned instead of a false "not found".
func (c *Connector) ListAttachments(ctx context.Context, ref string) ([]core.SourceFile, error) {
	target := bareMessageRef(ref)
	if target == "" {
		return nil, c.invalidTarget(ref)
	}
	chats, _, err := c.listChats(ctx, "inbox", maxLookupChatPages)
	if err != nil {
		return nil, err
	}
	reader := c.phones()
	var firstFailure error
	for _, raw := range chats {
		facts, ok := readChatFacts(raw)
		if !ok || isIgnoredChat(raw) {
			continue
		}
		if _, safe := conversationID(facts.id); !safe {
			continue
		}
		rawMsgs, _, msgErr := c.listMessages(ctx, facts.id, 1, pageSize, "", "")
		if msgErr != nil {
			if !isPlainFailure(msgErr) {
				return nil, msgErr
			}
			if firstFailure == nil {
				firstFailure = msgErr
			}
			continue
		}
		for _, msg := range reader.normalizeMessages(rawMsgs, raw, facts.id) {
			if msg.Ref == target {
				return append([]core.SourceFile(nil), msg.Attachments...), nil
			}
		}
	}
	if firstFailure != nil {
		return nil, firstFailure
	}
	return nil, c.attachmentNotFound(target)
}

// parseFileID splits `<conversation>::<message>::<part>`; the part may hold a colon, no part may hold anything that
// cannot go in a path.
func parseFileID(raw string) (convID, msgID, partID string, ok bool) {
	parts := strings.SplitN(strings.TrimSpace(raw), "::", 3)
	if len(parts) != 3 {
		return "", "", "", false
	}
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
		if parts[i] == "" || wire.HasUnsafeRefChars(parts[i]) {
			return "", "", "", false
		}
	}
	return parts[0], parts[1], parts[2], true
}

// findFile reads the first page of the conversation to find the descriptor of a file; nil when it is not there.
func (c *Connector) findFile(ctx context.Context, convID, msgRef, fileID string) (*core.SourceFile, error) {
	rawMsgs, _, err := c.listMessages(ctx, convID, 1, pageSize, "", "")
	if err != nil {
		if isPlainFailure(err) {
			return nil, nil //nolint:nilnil // the descriptor is a refinement, the download decides
		}
		return nil, err
	}
	for _, msg := range c.phones().normalizeMessages(rawMsgs, nil, convID) {
		if msg.Ref != msgRef {
			continue
		}
		for _, file := range msg.Attachments {
			if file.ID == fileID {
				found := file
				return &found, nil
			}
		}
	}
	return nil, nil //nolint:nilnil // not on the first page: the download still decides
}

// ReadAttachment downloads one file in memory, at most MaxBytes (25 MiB by default).
func (c *Connector) ReadAttachment(ctx context.Context, query core.AttachmentQuery) (core.AttachmentContent, error) {
	convID, msgID, partID, ok := parseFileID(query.FileID)
	if !ok {
		return core.AttachmentContent{}, c.attachmentNotFound(query.FileID)
	}
	maxBytes := query.MaxBytes
	if maxBytes <= 0 {
		maxBytes = defaultAttachmentMaxBytes
	}
	msgRef := bareMessageRef(query.MessageRef)
	if msgRef == "" {
		msgRef = bareMessageRef(msgID)
	}
	meta, err := c.findFile(ctx, convID, msgRef, strings.TrimSpace(query.FileID))
	if err != nil {
		return core.AttachmentContent{}, err
	}
	if meta != nil && meta.Size > maxBytes {
		return core.AttachmentContent{}, c.tooLarge(maxBytes)
	}
	apiPath := "/chats/" + wire.QuotePath(convID) + "/messages/" + wire.QuotePath(msgID) +
		"/attachments/" + wire.QuotePath(partID)
	req, resp, err := c.get(ctx, apiPath, url.Values{}, maxBytes, "")
	if err != nil {
		return core.AttachmentContent{}, err
	}
	if len(resp.Body) == 0 {
		return core.AttachmentContent{}, c.client.UnreadableReply(req, resp.Status)
	}
	name := attachmentFileName(meta, resp.Header, partID)
	contentType := "application/octet-stream"
	switch {
	case meta != nil && meta.Type != "":
		contentType = meta.Type
	case headerMediaType(resp.Header) != "":
		contentType = headerMediaType(resp.Header)
	}
	return core.AttachmentContent{Name: name, Type: contentType, Content: resp.Body}, nil
}

func (c *Connector) tooLarge(maxBytes int64) error {
	return &core.ConnectorError{
		Code:   core.CodeExternal,
		Reason: c.tr.T("msg.rest.attachment_too_large", core.IntParam("max", maxBytes/(1024*1024))),
	}
}

// attachmentFileName prefers the name of the message when it has an extension (or when the bridge gave none), then the
// header of the bridge, which holds the real extension even for a message beyond the first page.
func attachmentFileName(meta *core.SourceFile, header http.Header, partID string) string {
	fromHeader := nameFromHeaders(header)
	fromMeta := ""
	if meta != nil {
		fromMeta = strings.TrimSpace(meta.Name)
	}
	switch {
	case fromMeta != "" && (strings.Contains(fromMeta, ".") || fromHeader == ""):
		return fromMeta
	case fromHeader != "":
		return fromHeader
	}
	return wire.SafeFileName("attachment-"+wire.SafeFileName(partID)) + extensionFromHeaders(header)
}

func nameFromHeaders(header http.Header) string {
	raw := strings.TrimSpace(header.Get("X-Attachment-Filename"))
	if raw == "" {
		if m := contentDispositionNameRe.FindStringSubmatch(header.Get("Content-Disposition")); m != nil {
			raw = strings.TrimSpace(strings.ReplaceAll(firstNonEmpty(m[1], m[2]), `\"`, `"`))
		}
	}
	if raw == "" {
		return ""
	}
	return wire.SafeFileName(raw)
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

func headerMediaType(header http.Header) string {
	media, _, _ := strings.Cut(header.Get("Content-Type"), ";")
	media = strings.ToLower(strings.TrimSpace(media))
	if media == "application/octet-stream" {
		return ""
	}
	return media
}

func extensionFromHeaders(header http.Header) string {
	media := headerMediaType(header)
	if media == "" {
		return ""
	}
	if exts, err := mime.ExtensionsByType(media); err == nil && len(exts) > 0 {
		return exts[0]
	}
	return ""
}
