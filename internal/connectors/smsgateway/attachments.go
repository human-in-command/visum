// MMS attachments of the SMS Gateway adapter: bounded lookup across recent `/inbox` pages and download via
// `GET /inbox/{id}/attachments/{partId}` (binary body or JSON `MmsDownloadedAttachment` with base64 `data`).

package smsgateway

import (
	"bytes"
	"cmp"
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"strings"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/connectors/wire"
	"github.com/human-in-command/visum/internal/core"
)

// ListAttachments searches bounded recent `/inbox` pages for messageRef and returns its MMS descriptors.
func (c *Connector) ListAttachments(ctx context.Context, messageRef string) ([]core.SourceFile, error) {
	msgID := withoutPrefix(messageRef)
	if msgID == "" || wire.HasUnsafeRefChars(msgID) {
		return nil, c.invalidTarget(messageRef)
	}
	rawMsgs, _, err := c.listInbox(ctx, "", 0, maxLookupPages)
	if err != nil {
		return nil, err
	}
	for _, raw := range rawMsgs {
		if withoutPrefix(raw["id"]) == msgID {
			return attachmentFiles(raw, msgID), nil
		}
	}
	return nil, c.attachmentNotFound()
}

// ReadAttachment downloads one MMS attachment in memory (`0`-network rejection of invalid IDs and size bounds).
func (c *Connector) ReadAttachment(ctx context.Context, query core.AttachmentQuery) (core.AttachmentContent, error) {
	msgID, partID, ok := parseAttachmentID(query.MessageRef, query.FileID)
	if !ok {
		return core.AttachmentContent{}, c.invalidTarget(cmp.Or(query.FileID, query.MessageRef))
	}
	maxBytes := query.MaxBytes
	if maxBytes <= 0 {
		maxBytes = defaultAttachMax
	}
	meta, err := c.findAttachmentMeta(ctx, msgID, partID)
	if err != nil {
		return core.AttachmentContent{}, err
	}
	if meta != nil && meta.Size > maxBytes {
		return core.AttachmentContent{}, c.tooLarge(maxBytes)
	}
	apiPath := "/inbox/" + wire.QuotePath(msgID) + "/attachments/" + wire.QuotePath(partID)
	req, resp, err := c.get(ctx, apiPath, nil, maxBytes, "")
	if err != nil {
		return core.AttachmentContent{}, err
	}
	if len(resp.Body) == 0 {
		return core.AttachmentContent{}, c.client.UnreadableReply(req, resp.Status)
	}
	return c.decodeAttachment(req, resp, meta, partID, maxBytes)
}

func parseAttachmentID(messageRef, fileID string) (msgID, partID string, ok bool) {
	msgID = withoutPrefix(messageRef)
	pid := strings.TrimSpace(fileID)
	if idx := strings.LastIndex(pid, "::"); idx >= 0 {
		left := strings.TrimSpace(pid[:idx])
		right := strings.TrimSpace(pid[idx+2:])
		if msgID == "" {
			msgID = withoutPrefix(left)
		}
		pid = right
	}
	if msgID == "" || pid == "" || wire.HasUnsafeRefChars(msgID) || wire.HasUnsafeRefChars(pid) {
		return "", "", false
	}
	return msgID, pid, true
}

func (c *Connector) findAttachmentMeta(ctx context.Context, msgID, partID string) (*core.SourceFile, error) {
	rawMsgs, _, err := c.listInbox(ctx, "", 0, maxLookupPages)
	if err != nil {
		var ce *core.ConnectorError
		if errors.As(err, &ce) && ce.Code == core.CodeExternal && ce.Status != http.StatusTooManyRequests {
			return nil, nil //nolint:nilnil // fallback: direct download decides
		}
		return nil, err
	}
	for _, raw := range rawMsgs {
		if withoutPrefix(raw["id"]) != msgID {
			continue
		}
		for _, file := range attachmentFiles(raw, msgID) {
			if strings.HasSuffix(file.ID, "::"+partID) {
				found := file
				return &found, nil
			}
		}
	}
	return nil, nil //nolint:nilnil // not on recent pages: direct download decides
}

func (c *Connector) decodeAttachment(
	req connectors.Request, resp *connectors.Response, meta *core.SourceFile, partID string, maxBytes int64,
) (core.AttachmentContent, error) {
	metaName, metaType := "", ""
	if meta != nil {
		metaName, metaType = meta.Name, meta.Type
	}
	isJSONType := strings.Contains(strings.ToLower(resp.Header.Get("Content-Type")), "application/json")
	trimmed := bytes.TrimLeft(resp.Body, " \t\r\n")
	if isJSONType || (len(trimmed) > 0 && trimmed[0] == '{') {
		decoded, ok := wire.DecodeJSON(resp.Body)
		if !ok {
			if isJSONType {
				return core.AttachmentContent{}, c.client.UnreadableReply(req, resp.Status)
			}
		} else if obj, isObj := decoded.(map[string]any); isObj {
			if _, hasData := obj["data"]; hasData {
				return c.decodeJSONAttachment(req, resp.Status, obj, metaName, metaType, partID, maxBytes)
			}
			if isJSONType {
				return core.AttachmentContent{}, c.client.UnreadableReply(req, resp.Status)
			}
		}
	}
	name := cmp.Or(metaName, "piece-"+wire.SafeFileName(partID))
	contentType := cmp.Or(metaType, headerMediaType(resp.Header), "application/octet-stream")
	return core.AttachmentContent{Name: name, Type: contentType, Content: resp.Body}, nil
}

func (c *Connector) decodeJSONAttachment(
	req connectors.Request, status int, obj map[string]any, metaName, metaType, partID string, maxBytes int64,
) (core.AttachmentContent, error) {
	rawData, isStr := obj["data"].(string)
	if !isStr {
		return core.AttachmentContent{}, c.client.UnreadableReply(req, status)
	}
	octets, err := base64.StdEncoding.DecodeString(rawData)
	if err != nil {
		return core.AttachmentContent{}, c.client.UnreadableReply(req, status)
	}
	if int64(len(octets)) > maxBytes {
		return core.AttachmentContent{}, c.tooLarge(maxBytes)
	}
	name := metaName
	if jsonName := wire.String(obj["name"]); jsonName != "" {
		name = wire.SafeFileName(jsonName)
	}
	if name == "" {
		name = "piece-" + wire.SafeFileName(partID)
	}
	contentType := cmp.Or(wire.String(obj["contentType"]), metaType, "application/octet-stream")
	return core.AttachmentContent{Name: name, Type: contentType, Content: octets}, nil
}

func headerMediaType(header http.Header) string {
	media, _, _ := strings.Cut(strings.TrimSpace(header.Get("Content-Type")), ";")
	return strings.TrimSpace(media)
}

func (c *Connector) tooLarge(maxBytes int64) error {
	return &core.ConnectorError{
		Code:   core.CodeExternal,
		Reason: c.tr.T("msg.rest.attachment_too_large", core.IntParam("max", maxBytes/(1024*1024))),
	}
}
