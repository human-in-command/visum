// Attachment listing and bounded resource download for Lark (Feishu).
package lark

import (
	"cmp"
	"context"
	"errors"
	"mime"
	"net/url"
	"slices"
	"strings"

	"github.com/human-in-command/visum/internal/connectors/wire"
	"github.com/human-in-command/visum/internal/core"
)

type singleMessageData struct {
	Items []rawMessage `json:"items"`
}

func (c *Connector) ListAttachments(ctx context.Context, messageRef string) ([]core.SourceFile, error) {
	chatID, msgID, ok := parseMessageRef(messageRef)
	if !ok {
		return nil, c.invalidTarget(messageRef)
	}
	msg, err := c.fetchVerifiedMessage(ctx, chatID, msgID, messageRef)
	if err != nil {
		return nil, err
	}
	_, files := parseMessageBody(msg.MsgType, msg.Body.Content, msg.Mentions)
	if files == nil {
		return []core.SourceFile{}, nil
	}
	return slices.Clone(files), nil
}

func (c *Connector) ReadAttachment(ctx context.Context, query core.AttachmentQuery) (core.AttachmentContent, error) {
	chatID, msgID, ok := parseMessageRef(query.MessageRef)
	if !ok {
		return core.AttachmentContent{}, c.invalidTarget(query.MessageRef)
	}
	resType, fileKey, ok := parseAttachmentID(query.FileID)
	if !ok {
		return core.AttachmentContent{}, c.attachmentNotFound(query.FileID)
	}
	maxBytes := query.MaxBytes
	if maxBytes <= 0 {
		maxBytes = defaultAttachmentMaxBytes
	}

	msg, err := c.fetchVerifiedMessage(ctx, chatID, msgID, query.MessageRef)
	if err != nil {
		return core.AttachmentContent{}, err
	}
	_, files := parseMessageBody(msg.MsgType, msg.Body.Content, msg.Mentions)
	meta, found := findFileMeta(files, query.FileID, resType, fileKey)
	if !found {
		return core.AttachmentContent{}, c.attachmentNotFound(query.FileID)
	}

	resourcePath := messagesPath + "/" + wire.QuotePath(msgID) + "/resources/" + wire.QuotePath(fileKey)
	params := url.Values{"type": {resType}}
	resp, err := c.api.getBinary(ctx, resourcePath, params, maxBytes)
	if err != nil {
		if isResponseTooLarge(err, maxBytes, c.tr) {
			return core.AttachmentContent{}, c.attachmentTooLarge(maxBytes)
		}
		return core.AttachmentContent{}, err
	}
	if int64(len(resp.Body)) > maxBytes {
		return core.AttachmentContent{}, c.attachmentTooLarge(maxBytes)
	}

	name := resolveAttachmentFileName(resp.Header.Get("Content-Disposition"), meta.Name, fileKey)
	contentType := resolveAttachmentContentType(resp.Header.Get("Content-Type"), meta.Type, name)
	return core.AttachmentContent{
		Name:    name,
		Type:    contentType,
		Content: resp.Body,
	}, nil
}

func (c *Connector) fetchVerifiedMessage(
	ctx context.Context, expectedChatID, msgID, rawRef string,
) (rawMessage, error) {
	var data singleMessageData
	if err := c.api.getJSON(ctx, messagesPath+"/"+wire.QuotePath(msgID), nil, &data); err != nil {
		return rawMessage{}, err
	}
	for _, item := range data.Items {
		if strings.TrimSpace(item.MessageID) != msgID {
			continue
		}
		if item.Deleted || strings.TrimSpace(item.ChatID) != expectedChatID {
			return rawMessage{}, c.attachmentNotFound(rawRef)
		}
		return item, nil
	}
	return rawMessage{}, c.attachmentNotFound(rawRef)
}

func findFileMeta(files []core.SourceFile, requestedID, resType, fileKey string) (core.SourceFile, bool) {
	canonicalID := resType + ":" + fileKey
	for _, f := range files {
		if f.ID == requestedID || f.ID == canonicalID {
			return f, true
		}
	}
	return core.SourceFile{}, false
}

func resolveAttachmentFileName(contentDisposition, metaName, fileKey string) string {
	if contentDisposition != "" {
		if _, params, err := mime.ParseMediaType(contentDisposition); err == nil {
			if raw := strings.TrimSpace(params["filename"]); raw != "" {
				return wire.SafeFileName(raw)
			}
		}
	}
	return wire.SafeFileName(cmp.Or(strings.TrimSpace(metaName), fileKey))
}

func resolveAttachmentContentType(headerType, metaType, fileName string) string {
	if headerType != "" {
		if mediaType, _, err := mime.ParseMediaType(headerType); err == nil &&
			mediaType != "" && mediaType != "application/octet-stream" {
			return mediaType
		}
	}
	if metaType != "" {
		return metaType
	}
	return mimeFromName(fileName, "application/octet-stream")
}

func isResponseTooLarge(err error, limit int64, tr *core.Translator) bool {
	var ce *core.ConnectorError
	if !errors.As(err, &ce) {
		return false
	}
	return ce.Reason == tr.T("msg.rest.response_too_large", core.IntParam("max", limit))
}

func (c *Connector) attachmentTooLarge(maxBytes int64) error {
	mib := max(1, maxBytes/(1024*1024))
	return &core.ConnectorError{
		Code:   core.CodeExternal,
		Reason: c.tr.T("msg.rest.attachment_too_large", core.IntParam("max", mib)),
	}
}
