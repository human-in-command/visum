// JMAP draft creation, blob upload, read-back verification, and EmailSubmission/set.
package jmap

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/connectors/wire"
	"github.com/human-in-command/visum/internal/core"
)

func (c *Connector) createDraft(ctx context.Context, sess sessionInfo, spec draftSpec) (string, int, error) {
	attachments, err := c.prepareAttachments(ctx, sess, spec)
	if err != nil {
		return "", 0, certain(err)
	}
	emailObj := buildDraftObject(spec, attachments)
	results, status, err := c.call(ctx, sess, false, []string{urnCore, urnMail}, []methodCall{
		{
			Name: "Email/set",
			Args: map[string]any{
				"accountId": sess.MailAccountID,
				"create":    map[string]any{"d0": emailObj},
			},
			CallID: "s0",
		},
	})
	if err != nil {
		if spec.draftOnly && core.WriteMayHaveLeft(err) {
			return "", 0, err
		}
		failure := certain(err)
		failure.Reason = c.tr.T("msg.jmap.draft_not_created",
			core.StringParam("detail", wire.TruncateRunes(failure.Reason, maxErrorDetailRunes)))
		return "", 0, failure
	}
	var setOut struct {
		Created map[string]struct {
			ID string `json:"id"`
		} `json:"created"`
		NotCreated map[string]jmapErrorPayload `json:"notCreated"`
	}
	if len(results) == 0 || json.Unmarshal(results[0].Data, &setOut) != nil {
		return "", 0, &core.ConnectorError{Code: core.CodeExternal, Reason: c.tr.T("msg.jmap.draft_not_created", core.StringParam("detail", "unreadable response"))}
	}
	if errObj, failed := setOut.NotCreated["d0"]; failed {
		return "", 0, &core.ConnectorError{
			Code:   core.CodeExternal,
			Reason: c.tr.T("msg.jmap.draft_not_created", core.StringParam("detail", formatJMAPError(errObj.Type, errObj.Description))),
		}
	}
	draftID := strings.TrimSpace(setOut.Created["d0"].ID)
	if !isValidID(draftID) {
		return "", 0, &core.ConnectorError{Code: core.CodeExternal, Reason: c.tr.T("msg.jmap.draft_not_created", core.StringParam("detail", "missing id"))}
	}
	return draftID, status, nil
}

func (c *Connector) prepareAttachments(ctx context.Context, sess sessionInfo, spec draftSpec) ([]map[string]any, error) {
	var out []map[string]any
	for _, f := range spec.files {
		if f.ContentID != "" {
			continue
		}
		blobID, err := c.uploadBlob(ctx, sess, f)
		if err != nil {
			return nil, err
		}
		mimeType := f.Type
		if mimeType == "" {
			mimeType = "application/octet-stream"
		}
		out = append(out, map[string]any{
			"blobId":      blobID,
			"type":        mimeType,
			"name":        wire.SafeFileName(f.Name),
			"disposition": "attachment",
		})
	}
	for _, reused := range spec.reusedBlobs {
		mimeType := reused.Type
		if mimeType == "" {
			mimeType = "application/octet-stream"
		}
		out = append(out, map[string]any{
			"blobId":      reused.BlobID,
			"type":        mimeType,
			"name":        wire.SafeFileName(reused.Name),
			"disposition": "attachment",
		})
	}
	return out, nil
}

func (c *Connector) uploadBlob(ctx context.Context, sess sessionInfo, f core.OutgoingFile) (string, error) {
	uploadURL, err := expandUploadURL(sess.UploadURL, sess.MailAccountID, c.tr)
	if err != nil {
		return "", err
	}
	mimeType := f.Type
	if mimeType == "" {
		mimeType = "application/octet-stream"
	}
	var out struct {
		BlobID string `json:"blobId"`
	}
	resp, err := c.http.DoJSON(ctx, connectors.Request{
		Method:      http.MethodPost,
		URL:         uploadURL,
		Credential:  c.settings.credential,
		Body:        f.Content,
		ContentType: mimeType,
		ReadOnly:    false,
	}, &out)
	if err != nil {
		return "", certain(mapHTTPStatus(err, resp))
	}
	if !isValidID(out.BlobID) {
		return "", &core.ConnectorError{Code: core.CodeExternal, Reason: "missing uploaded blobId"}
	}
	return out.BlobID, nil
}

func expandUploadURL(template, accountID string, tr *core.Translator) (string, error) {
	if strings.TrimSpace(template) == "" {
		return "", &core.ConnectorError{Code: core.CodeExternal, Reason: tr.M("msg.jmap.invalid_session_url")}
	}
	pathPart, queryPart, hasQuery := strings.Cut(template, "?")
	expanded := strings.ReplaceAll(pathPart, "{accountId}", url.PathEscape(accountID))
	if hasQuery {
		expanded += "?" + strings.ReplaceAll(queryPart, "{accountId}", url.QueryEscape(accountID))
	}
	if _, err := checkJMAPURL(expanded, tr); err != nil {
		return "", &core.ConnectorError{Code: core.CodeExternal, Reason: tr.M("msg.jmap.invalid_session_url")}
	}
	return expanded, nil
}

func buildDraftObject(spec draftSpec, attachments []map[string]any) map[string]any {
	toAddrList := func(addrs []string) []map[string]string {
		out := make([]map[string]string, len(addrs))
		for i, a := range addrs {
			out[i] = map[string]string{"email": a}
		}
		return out
	}
	plainText := wire.HTMLToPlainText(spec.htmlBody)
	obj := map[string]any{
		"mailboxIds": map[string]bool{spec.draftMailbox: true},
		"keywords":   map[string]bool{"$draft": true, "$seen": true},
		"subject":    spec.subject,
		"to":         toAddrList(spec.recipients.To),
		"cc":         toAddrList(spec.recipients.Cc),
		"bcc":        toAddrList(spec.recipients.Bcc),
		"bodyValues": map[string]any{
			"text": map[string]any{"value": plainText},
			"html": map[string]any{"value": spec.htmlBody},
		},
		"textBody": []map[string]any{{"partId": "text", "type": "text/plain"}},
		"htmlBody": []map[string]any{{"partId": "html", "type": "text/html"}},
	}
	if spec.senderAddress != "" {
		obj["from"] = []map[string]string{{"email": spec.senderAddress}}
	}
	if len(spec.inReplyTo) > 0 {
		obj["inReplyTo"] = spec.inReplyTo
	}
	if len(spec.references) > 0 {
		obj["references"] = spec.references
	}
	if len(attachments) > 0 {
		obj["attachments"] = attachments
	}
	return obj
}

func (c *Connector) verifyDraft(ctx context.Context, sess sessionInfo, draftID string, spec draftSpec) (core.MailContent, error) {
	emails, _, err := c.getEmailsByIDsWithMode(ctx, sess, []string{draftID}, emailFetchProperties, false)
	if err != nil {
		return core.MailContent{}, draftLeftoverError(draftID, certain(err), nil,
			c.tr.T("msg.jmap.draft_not_reread", core.StringParam("type", certain(err).Code)))
	}
	if len(emails) == 0 {
		return core.MailContent{}, draftLeftoverError(draftID, &core.ConnectorError{Code: core.CodeExternal}, nil,
			c.tr.T("msg.jmap.draft_not_reread", core.StringParam("type", "not_found")))
	}
	em := emails[0]
	actualRecipients := extractMailRecipients(em)
	if recGaps := core.CompareMailRecipients(spec.recipients, actualRecipients); len(recGaps) > 0 {
		detail := core.DescribeRecipientGap(spec.recipients, actualRecipients, c.tr)
		base := draftLeftoverError(draftID, &core.ConnectorError{Code: core.CodeExternal}, []string{detail},
			c.tr.T("msg.jmap.draft_recipients_differ", core.StringParam("detail", detail)))
		return core.MailContent{}, core.RecipientsMismatch(base, spec.recipients, actualRecipients)
	}
	announcedFiles := announcedMailFiles(spec)
	actualFiles := actualMailFiles(em.Attachments)
	if gaps := core.CompareDraftAttachments(announcedFiles, actualFiles, c.tr); len(gaps) > 0 {
		return core.MailContent{}, core.AttachmentsMismatch(draftLeftoverError(draftID,
			&core.ConnectorError{Code: core.CodeExternal}, gaps,
			c.tr.T("msg.jmap.draft_attachments_differ", core.StringParam("detail", strings.Join(gaps, c.tr.ListSeparator())))))
	}
	if strings.Join(strings.Fields(em.Subject), " ") != strings.Join(strings.Fields(spec.subject), " ") {
		return core.MailContent{}, draftLeftoverError(draftID, &core.ConnectorError{Code: core.CodeExternal}, nil,
			c.tr.M("msg.jmap.draft_subject_differs"))
	}
	return core.MailContent{
		Operation:  spec.operation,
		Subject:    em.Subject,
		Recipients: actualRecipients,
		Files:      actualFiles,
	}, nil
}

func draftLeftoverError(draftID string, base *core.ConnectorError, gaps []string, reason string) error {
	copyErr := *base
	copyErr.Code = core.CodeExternal
	copyErr.Reason = reason
	copyErr.Gaps = gaps
	copyErr.Leftover = core.ConnectorLeftover{
		DraftRef:     messageRef(draftID),
		DraftDeleted: false,
	}
	return &copyErr
}

func (c *Connector) submitDraft(
	ctx context.Context,
	sess sessionInfo,
	draftID string,
	spec draftSpec,
	verified core.MailContent,
) (core.MailReceipt, error) {
	submissionAccount := c.primarySubmissionAccount(sess)
	onSuccess := map[string]any{
		"#sub0": map[string]any{
			"keywords/$draft": nil,
		},
	}
	if spec.sentMailbox != "" && spec.sentMailbox != spec.draftMailbox {
		patch := onSuccess["#sub0"].(map[string]any)
		patch["mailboxIds/"+spec.draftMailbox] = nil
		patch["mailboxIds/"+spec.sentMailbox] = true
	}
	results, status, err := c.call(ctx, sess, false, []string{urnCore, urnMail, urnSubmission}, []methodCall{
		{
			Name: "EmailSubmission/set",
			Args: map[string]any{
				"accountId": submissionAccount,
				"create": map[string]any{
					"sub0": map[string]any{
						"identityId": spec.identityID,
						"emailId":    draftID,
					},
				},
				"onSuccessUpdateEmail": onSuccess,
			},
			CallID: "sub0",
		},
	})
	if err := c.checkSubmission(sess, draftID, results, status, err); err != nil {
		return core.MailReceipt{}, err
	}
	return core.MailReceipt{
		WriteReceipt: core.WriteReceipt{Status: status, MessageRef: messageRef(draftID)},
		DraftRef:     messageRef(draftID),
		Verified:     verified,
	}, nil
}

func (c *Connector) checkSubmission(
	sess sessionInfo,
	draftID string,
	results []methodResult,
	status int,
	callErr error,
) error {
	var outcome struct {
		Created map[string]struct {
			ID string `json:"id"`
		} `json:"created"`
		NotCreated map[string]jmapErrorPayload `json:"notCreated"`
	}
	data, answered := resultData(results, "EmailSubmission/set")
	if answered && json.Unmarshal(data, &outcome) == nil {
		if strings.TrimSpace(outcome.Created["sub0"].ID) != "" {
			return nil
		}
		if errObj, refused := outcome.NotCreated["sub0"]; refused {
			return c.sendRefused(draftID, &core.ConnectorError{
				Status: status,
				Reason: formatJMAPError(errObj.Type, errObj.Description),
			})
		}
	}
	if answered || callErr == nil {
		callErr = c.unreadableWrite(sess, status)
	}
	if !core.WriteMayHaveLeft(callErr) {
		return c.sendRefused(draftID, certain(callErr))
	}
	var failure *core.ConnectorError
	if !errors.As(callErr, &failure) {
		return callErr
	}
	uncertain := *failure
	uncertain.Leftover = core.ConnectorLeftover{DraftRef: messageRef(draftID)}
	return &uncertain
}

func (c *Connector) sendRefused(draftID string, failure *core.ConnectorError) error {
	return draftLeftoverError(draftID, failure, nil, c.tr.T("msg.jmap.send_refused",
		core.StringParam("detail", wire.TruncateRunes(failure.Reason, maxErrorDetailRunes))))
}

func (c *Connector) resolveSubmissionIdentity(ctx context.Context, sess sessionInfo, sender string) (string, error) {
	identities, err := c.fetchIdentities(ctx, sess, false)
	if err != nil {
		return "", err
	}
	if id := pickIdentity(identities, sender); id != "" {
		return id, nil
	}
	return "", &core.ConnectorError{Code: core.CodeExternal, Reason: c.tr.M("msg.jmap.identity_not_found")}
}

func pickIdentity(identities []jmapIdentity, sender string) string {
	var wildcard, fallback string
	for _, item := range identities {
		if !isValidID(item.ID) {
			continue
		}
		email := strings.ToLower(strings.TrimSpace(item.Email))
		switch {
		case isWildcardAddress(email):
			if wildcard == "" && ownsAddress([]string{email}, sender) {
				wildcard = item.ID
			}
		case sender != "" && strings.EqualFold(email, sender):
			return item.ID
		case fallback == "":
			fallback = item.ID
		}
	}
	return cmp.Or(wildcard, fallback)
}
