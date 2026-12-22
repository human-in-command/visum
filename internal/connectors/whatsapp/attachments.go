// Attachment reads of the WhatsApp (GOWA) adapter: listing the files of a message, and downloading one in memory
// from the JSON answer (with a same-origin `file_url`) or from direct binary bytes.

package whatsapp

import (
	"bytes"
	"context"
	"net/url"
	"path"
	"slices"
	"strings"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/connectors/wire"
	"github.com/human-in-command/visum/internal/core"
)

// ListAttachments searches recent chats for messageRef and returns its attachment descriptors.
func (c *Connector) ListAttachments(ctx context.Context, messageRef string) ([]core.SourceFile, error) {
	target := strings.TrimSpace(messageRef)
	if !strings.HasPrefix(target, RefPrefix+":") {
		target = RefPrefix + ":" + target
	}
	rawChats, err := c.listRawChats(ctx, maxAttachmentSearchPages)
	if err != nil {
		return nil, err
	}
	for _, raw := range rawChats {
		jid := normalizeJID(wire.String(wire.FirstField(raw, "jid", "chat_jid", "id")))
		if jid == "" || isIgnoredJID(jid) {
			continue
		}
		rawMsgs, _, msgErr := c.listRawMessages(ctx, jid, 1, defaultPageSize, "")
		if msgErr != nil {
			continue
		}
		for _, msg := range normalizeMessages(rawMsgs, jid) {
			if msg.Ref == target {
				return slices.Clone(msg.Attachments), nil
			}
		}
	}
	return nil, c.attachmentNotFound(target)
}

// ReadAttachment downloads one attachment in memory from GOWA (JSON metadata + file_url or direct binary).
func (c *Connector) ReadAttachment(ctx context.Context, query core.AttachmentQuery) (core.AttachmentContent, error) {
	chatJID, messageID, ok := parseAttachmentID(query.FileID)
	if !ok {
		return core.AttachmentContent{}, c.attachmentNotFound(query.FileID)
	}
	maxBytes := query.MaxBytes
	if maxBytes <= 0 {
		maxBytes = defaultAttachmentMaxBytes
	}
	params := url.Values{"phone": {chatJID}}
	downloadPath := "/message/" + wire.QuotePath(messageID) + "/download"
	req, resp, err := c.doGet(ctx, downloadPath, params, maxBytes)
	if err != nil {
		return core.AttachmentContent{}, err
	}
	if bytes.HasPrefix(bytes.TrimSpace(resp.Body), []byte("{")) {
		return c.readJSONAttachment(ctx, req, resp, query, chatJID, maxBytes)
	}
	meta := c.findAttachmentMeta(ctx, chatJID, query.MessageRef, query.FileID)
	if meta != nil && meta.Size > 0 && int64(len(resp.Body)) != meta.Size {
		return core.AttachmentContent{}, c.attachmentNotFound(query.FileID)
	}
	name := "attachment"
	contentType := "application/octet-stream"
	if meta != nil {
		name = meta.Name
		contentType = meta.Type
	}
	return core.AttachmentContent{Name: name, Type: contentType, Content: resp.Body}, nil
}

func (c *Connector) readJSONAttachment(
	ctx context.Context, req connectors.Request, resp *connectors.Response,
	query core.AttachmentQuery, chatJID string, maxBytes int64,
) (core.AttachmentContent, error) {
	if _, ok := wire.DecodeJSON(resp.Body); !ok {
		return core.AttachmentContent{}, c.client.UnreadableReply(req, resp.Status)
	}
	res, _ := resultsObject(resp.Body)
	if res == nil {
		return core.AttachmentContent{}, c.attachmentNotFound(query.FileID)
	}
	serverPath := ""
	if rawPath := wire.String(res["file_path"]); rawPath != "" {
		var err error
		serverPath, err = safeServerPath(rawPath)
		if err != nil {
			return core.AttachmentContent{}, c.attachmentNotFound(query.FileID)
		}
	}
	var expectedSize int64
	if parsed := wire.Int64(res["file_size"]); parsed != nil && *parsed > 0 {
		expectedSize = *parsed
	}
	if expectedSize > maxBytes {
		return core.AttachmentContent{}, &core.ConnectorError{
			Code:   core.CodeExternal,
			Reason: c.tr.T("msg.rest.attachment_too_large", core.IntParam("max", maxBytes/(1024*1024))),
		}
	}
	fileName := c.resolveAttachmentName(ctx, res, serverPath, chatJID, query)
	fileURL, ok := c.resolveDownloadURL(wire.String(res["file_url"]), serverPath)
	if !ok || !c.sameOriginDownloadURL(fileURL) {
		return core.AttachmentContent{}, c.attachmentNotFound(query.FileID)
	}
	_, fileResp, err := c.doGetAbsolute(ctx, fileURL, maxBytes)
	if err != nil {
		return core.AttachmentContent{}, err
	}
	if expectedSize > 0 && int64(len(fileResp.Body)) != expectedSize {
		return core.AttachmentContent{}, c.attachmentNotFound(query.FileID)
	}
	return core.AttachmentContent{
		Name:    fileName,
		Type:    mimeType("", fileName),
		Content: fileResp.Body,
	}, nil
}

func (c *Connector) findAttachmentMeta(
	ctx context.Context, chatJID, messageRef, fileID string,
) *core.SourceFile {
	rawMsgs, _, err := c.listRawMessages(ctx, chatJID, 1, defaultPageSize, "")
	if err != nil {
		return nil
	}
	for _, msg := range normalizeMessages(rawMsgs, chatJID) {
		if msg.Ref != messageRef {
			continue
		}
		for _, file := range msg.Attachments {
			if file.ID == fileID {
				copyFile := file
				return &copyFile
			}
		}
	}
	return nil
}

func (c *Connector) resolveAttachmentName(
	ctx context.Context, res map[string]any, serverPath, chatJID string, query core.AttachmentQuery,
) string {
	if name := wire.String(res["filename"]); name != "" {
		return wire.SafeFileName(name)
	}
	if serverPath != "" {
		return wire.SafeFileName(path.Base(serverPath))
	}
	if meta := c.findAttachmentMeta(ctx, chatJID, query.MessageRef, query.FileID); meta != nil {
		return wire.SafeFileName(meta.Name)
	}
	return "attachment"
}

func (c *Connector) resolveDownloadURL(rawURL, serverPath string) (string, bool) {
	fileURL := rawURL
	if fileURL == "" && serverPath != "" {
		fileURL = "/" + serverPath
	}
	if fileURL == "" {
		return "", false
	}
	lower := strings.ToLower(fileURL)
	if !strings.HasPrefix(lower, "http://") && !strings.HasPrefix(lower, "https://") {
		fileURL = c.settings.baseURLText + "/" + strings.TrimLeft(fileURL, "/")
	}
	return fileURL, true
}

func (c *Connector) sameOriginDownloadURL(fileURL string) bool {
	parsed, err := connectors.CheckURL(fileURL, c.tr)
	if err != nil {
		return false
	}
	baseHost := strings.ToLower(c.settings.baseURL.Hostname())
	fileHost := strings.ToLower(parsed.Hostname())
	sameHost := fileHost == baseHost || (isLoopbackHost(baseHost) && isLoopbackHost(fileHost))
	if baseHost == "" || !sameHost {
		return false
	}
	if parsed.Scheme != c.settings.baseURL.Scheme || effectivePort(parsed) != effectivePort(c.settings.baseURL) {
		return false
	}
	decodedPath, err := url.PathUnescape(parsed.EscapedPath())
	if err != nil {
		return false
	}
	return !slices.Contains(strings.Split(decodedPath, "/"), "..")
}

func isLoopbackHost(host string) bool {
	return host == "127.0.0.1" || host == "localhost" || host == "::1"
}

func effectivePort(u *url.URL) string {
	if port := u.Port(); port != "" {
		return port
	}
	if u.Scheme == "https" {
		return "443"
	}
	return "80"
}

func parseAttachmentID(raw string) (chatJID, messageID string, ok bool) {
	chatPart, msgPart, hasSep := strings.Cut(raw, "::")
	if !hasSep {
		return "", "", false
	}
	chatJID = normalizeJID(chatPart)
	messageID = strings.TrimSpace(msgPart)
	if !isValidJID(chatJID) || isIgnoredJID(chatJID) || !isValidMessageID(messageID) {
		return "", "", false
	}
	return chatJID, messageID, true
}
