// JMAP attachment listing and RFC 8620 downloadUrl template download.
package jmap

import (
	"context"
	"net/http"
	"net/url"
	"strings"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/connectors/wire"
	"github.com/human-in-command/visum/internal/core"
)

const defaultMaxAttachmentBytes = 25 << 20

func (c *Connector) ListAttachments(ctx context.Context, messageRef string) ([]core.SourceFile, error) {
	emailID, ok := parseMessageRef(messageRef)
	if !ok {
		return nil, &core.ConnectorError{
			Code:   core.CodeExternal,
			Reason: c.tr.T("msg.jmap.invalid_target", core.StringParam("cible", messageRef)),
		}
	}
	sess, err := c.discoverSession(ctx)
	if err != nil {
		return nil, err
	}
	emails, _, err := c.getEmailsByIDs(ctx, sess, []string{emailID}, []string{"id", "attachments"})
	if err != nil {
		return nil, err
	}
	if len(emails) == 0 {
		return nil, &core.ConnectorError{Code: core.CodeExternal, Status: 404, StaleReference: true, Reason: "JMAP email not found"}
	}
	files := extractAttachments(emails[0].Attachments)
	if files == nil {
		return []core.SourceFile{}, nil
	}
	return files, nil
}

func (c *Connector) ReadAttachment(ctx context.Context, query core.AttachmentQuery) (core.AttachmentContent, error) {
	emailID, ok := parseMessageRef(query.MessageRef)
	if !ok || !isValidID(query.FileID) {
		return core.AttachmentContent{}, &core.ConnectorError{
			Code:   core.CodeExternal,
			Reason: c.tr.T("msg.jmap.invalid_target", core.StringParam("cible", query.MessageRef)),
		}
	}
	sess, err := c.discoverSession(ctx)
	if err != nil {
		return core.AttachmentContent{}, err
	}
	emails, _, err := c.getEmailsByIDs(ctx, sess, []string{emailID}, []string{"id", "attachments"})
	if err != nil {
		return core.AttachmentContent{}, err
	}
	if len(emails) == 0 {
		return core.AttachmentContent{}, &core.ConnectorError{Code: core.CodeExternal, Status: 404, StaleReference: true, Reason: "JMAP email not found"}
	}
	var matched *core.SourceFile
	for _, f := range extractAttachments(emails[0].Attachments) {
		if f.ID == query.FileID {
			copyFile := f
			matched = &copyFile
			break
		}
	}
	if matched == nil {
		return core.AttachmentContent{}, &core.ConnectorError{
			Code:   core.CodeExternal,
			Status: 404,
			Reason: c.tr.T("msg.jmap.attachment_not_found", core.StringParam("id", query.FileID)),
		}
	}
	maxBytes := query.MaxBytes
	if maxBytes <= 0 {
		maxBytes = defaultMaxAttachmentBytes
	}
	if matched.Size > maxBytes {
		return core.AttachmentContent{}, &core.ConnectorError{
			Code:   core.CodeExternal,
			Reason: c.tr.T("msg.rest.attachment_too_large", core.IntParam("max", max(maxBytes>>20, 1))),
		}
	}
	downloadURL, err := expandDownloadURL(sess.DownloadURL, sess.MailAccountID, matched.ID, matched.Name, matched.Type, c.tr)
	if err != nil {
		return core.AttachmentContent{}, err
	}
	resp, err := c.http.Do(ctx, connectors.Request{
		Method:     http.MethodGet,
		URL:        downloadURL,
		Credential: c.settings.credential,
		ReadOnly:   true,
		MaxBytes:   maxBytes,
	})
	if err != nil {
		return core.AttachmentContent{}, mapHTTPStatus(err, resp)
	}
	mimeType := matched.Type
	if mimeType == "" {
		mimeType = strings.TrimSpace(resp.Header.Get("Content-Type"))
	}
	return core.AttachmentContent{
		Name:    wire.SafeFileName(matched.Name),
		Type:    mimeType,
		Content: resp.Body,
	}, nil
}

func expandDownloadURL(template, accountID, blobID, name, mimeType string, tr *core.Translator) (string, error) {
	if strings.TrimSpace(template) == "" {
		return "", &core.ConnectorError{Code: core.CodeExternal, Reason: tr.M("msg.jmap.invalid_session_url")}
	}
	if mimeType == "" {
		mimeType = "application/octet-stream"
	}
	pathPart, queryPart, hasQuery := strings.Cut(template, "?")
	expandedPath := strings.NewReplacer(
		"{accountId}", url.PathEscape(accountID),
		"{blobId}", url.PathEscape(blobID),
		"{name}", url.PathEscape(name),
		"{type}", url.PathEscape(mimeType),
	).Replace(pathPart)
	expanded := expandedPath
	if hasQuery {
		expandedQuery := strings.NewReplacer(
			"{accountId}", url.QueryEscape(accountID),
			"{blobId}", url.QueryEscape(blobID),
			"{name}", url.QueryEscape(name),
			"{type}", url.QueryEscape(mimeType),
		).Replace(queryPart)
		expanded += "?" + expandedQuery
	}
	if _, err := checkJMAPURL(expanded, tr); err != nil {
		return "", &core.ConnectorError{Code: core.CodeExternal, Reason: tr.M("msg.jmap.invalid_session_url")}
	}
	return expanded, nil
}
