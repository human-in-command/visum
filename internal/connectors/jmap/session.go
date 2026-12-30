// JMAP RFC 8620 session discovery and service URL validation.
package jmap

import (
	"context"
	"net/http"
	"strings"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/core"
)

const (
	urnCore       = "urn:ietf:params:jmap:core"
	urnMail       = "urn:ietf:params:jmap:mail"
	urnSubmission = "urn:ietf:params:jmap:submission"
)

type sessionInfo struct {
	APIURL              string
	DownloadURL         string
	UploadURL           string
	Username            string
	MailAccountID       string
	SubmissionAccountID string
	Capabilities        map[string]any
}

type rawSession struct {
	Capabilities    map[string]any    `json:"capabilities"`
	PrimaryAccounts map[string]string `json:"primaryAccounts"`
	Username        string            `json:"username"`
	APIURL          string            `json:"apiUrl"`
	DownloadURL     string            `json:"downloadUrl"`
	UploadURL       string            `json:"uploadUrl"`
}

func (c *Connector) discoverSession(ctx context.Context) (sessionInfo, error) {
	c.sessionMu.Lock()
	if c.session != nil {
		cached := *c.session
		c.sessionMu.Unlock()
		return cached, nil
	}
	c.sessionMu.Unlock()

	var raw rawSession
	resp, err := c.http.DoJSON(ctx, connectors.Request{
		Method:     http.MethodGet,
		URL:        c.settings.sessionURL,
		Credential: c.settings.credential,
		ReadOnly:   true,
	}, &raw)
	if err != nil {
		return sessionInfo{}, mapHTTPStatus(err, resp)
	}
	mailAccountID := strings.TrimSpace(raw.PrimaryAccounts[urnMail])
	if mailAccountID == "" {
		return sessionInfo{}, &core.ConnectorError{
			Code:   core.CodeExternal,
			Reason: c.tr.M("msg.jmap.account_not_found"),
		}
	}
	if _, err := checkJMAPURL(raw.APIURL, c.tr); err != nil {
		return sessionInfo{}, &core.ConnectorError{
			Code:   core.CodeExternal,
			Reason: c.tr.M("msg.jmap.invalid_session_url"),
		}
	}
	if err := checkTemplateURL(raw.DownloadURL, c.tr); err != nil {
		return sessionInfo{}, err
	}
	if err := checkTemplateURL(raw.UploadURL, c.tr); err != nil {
		return sessionInfo{}, err
	}

	info := sessionInfo{
		APIURL:              strings.TrimSpace(raw.APIURL),
		DownloadURL:         strings.TrimSpace(raw.DownloadURL),
		UploadURL:           strings.TrimSpace(raw.UploadURL),
		Username:            strings.TrimSpace(raw.Username),
		MailAccountID:       mailAccountID,
		SubmissionAccountID: strings.TrimSpace(raw.PrimaryAccounts[urnSubmission]),
		Capabilities:        raw.Capabilities,
	}

	c.sessionMu.Lock()
	c.session = &info
	c.sessionMu.Unlock()
	return info, nil
}

func checkTemplateURL(raw string, tr *core.Translator) error {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	sanitized := strings.NewReplacer(
		"{accountId}", "acc",
		"{blobId}", "blob",
		"{name}", "file",
		"{type}", "application/octet-stream",
	).Replace(trimmed)
	if _, err := checkJMAPURL(sanitized, tr); err != nil {
		return &core.ConnectorError{
			Code:   core.CodeExternal,
			Reason: tr.M("msg.jmap.invalid_session_url"),
		}
	}
	return nil
}
