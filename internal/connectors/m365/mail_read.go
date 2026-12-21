// The reads of one mail on demand (ported from `lire_mail`, `lire_corps_mail`, `lister_pieces`, `lire_classe_source`,
// `lire_conversation` and `retrouver_mail` of `assistant/connecteurs/m365/connecteur.py`).

package m365

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/core"
)

const (
	attachmentFields         = "id,name,contentType,size,isInline,contentId"
	defaultConversationLimit = 30
	maxConversationLimit     = 50
	maxFoundMails            = 10
)

var (
	_ core.ConnectorConversations = (*Connector)(nil)
	_ core.ConnectorMailSearch    = (*Connector)(nil)
	_ core.ConnectorMailFinder    = (*Connector)(nil)
	_ core.ConnectorSourceClass   = (*Connector)(nil)

	_ core.ConnectorMailBodyRefetch = (*Connector)(nil)
)

// ReadMail reads one mail whole. Nothing is decided from it: its sender tells alone whether it is the owner.
func (c *Connector) ReadMail(ctx context.Context, messageRef string) (core.SourceMessage, error) {
	mail, err := c.readMail(ctx, messageRef, mailFields)
	if err != nil {
		return core.SourceMessage{}, err
	}
	details := mailDetails{listed: mail.needsAttachments()}
	if details.listed {
		if details.attachments, err = c.rawAttachments(ctx, mail.ID); err != nil {
			return core.SourceMessage{}, err
		}
	}
	owner, err := c.Owner(ctx)
	if err != nil {
		return core.SourceMessage{}, err
	}
	return mail.message(owner, true, details), nil
}

// ReadSourceClass reads again the tab Outlook puts a mail in, and nothing else of it.
func (c *Connector) ReadSourceClass(ctx context.Context, messageRef string) (string, error) {
	mail, err := c.readMail(ctx, messageRef, "id,inferenceClassification")
	if err != nil {
		return "", err
	}
	return sourceClass(mail.Class), nil
}

// ReadMailBody reads again the body of a mail, and nothing else of it: no attachment is listed or read.
func (c *Connector) ReadMailBody(ctx context.Context, messageRef string) (core.MailBody, error) {
	mail, err := c.readMail(ctx, messageRef, "id,body")
	if err != nil {
		return core.MailBody{}, err
	}
	return core.MailBody{ContentType: mail.Body.ContentType, Content: mail.Body.Content}, nil
}

// DecideMailBody is `decision_corps_relu`.
func (c *Connector) DecideMailBody(stored string, body core.MailBody) (string, string) {
	return decideMailBody(stored, graphBody{ContentType: body.ContentType, Content: body.Content})
}

func (c *Connector) readMail(ctx context.Context, messageRef, fields string) (graphMail, error) {
	path, err := c.mailPath(messageRef)
	if err != nil {
		return graphMail{}, err
	}
	address := path + "?$select=" + fields
	var mail graphMail
	if err := c.graph.get(ctx, address, nil, &mail); err != nil {
		return graphMail{}, c.mailFailure(err)
	}
	if mail.ID == "" {
		return graphMail{}, c.graph.http.UnreadableReply(
			connectors.Request{Method: http.MethodGet, URL: graphRoot + address}, http.StatusOK)
	}
	return mail, nil
}

// mailPath is the path of a mail. A reference that would name another path is one that names no mail.
func (c *Connector) mailPath(messageRef string) (string, error) {
	if strings.Trim(messageRef, ". ") == "" {
		return "", c.staleMail(http.StatusNotFound, "")
	}
	return "/me/messages/" + escapeID(messageRef), nil
}

// mailFailure tells a reference that no longer answers: Graph gives a mail another id when it changes folder.
func (c *Connector) mailFailure(err error) error {
	var failure *core.ConnectorError
	if errors.As(err, &failure) && (failure.Status == http.StatusNotFound || failure.RemoteCode == "ErrorItemNotFound") {
		return c.staleMail(failure.Status, failure.RemoteCode)
	}
	return err
}

func (c *Connector) staleMail(status int, remoteCode string) error {
	return &core.ConnectorError{Code: core.CodeExternal, Status: status, RemoteCode: remoteCode, StaleReference: true,
		Reason: c.environment.Translator.T("msg.m365_analyse.graph_id_stale")}
}

// ListAttachments lists the files of a mail, without the images of its body and without their content.
func (c *Connector) ListAttachments(ctx context.Context, messageRef string) ([]core.SourceFile, error) {
	attachments, err := c.rawAttachments(ctx, messageRef)
	if err != nil {
		return nil, err
	}
	files := []core.SourceFile{}
	for _, attachment := range attachments {
		if !attachment.Inline {
			files = append(files, attachment.file())
		}
	}
	return files, nil
}

// rawAttachments lists every attachment of a mail, inline images included.
func (c *Connector) rawAttachments(ctx context.Context, messageRef string) ([]graphAttachment, error) {
	path, err := c.mailPath(messageRef)
	if err != nil {
		return nil, err
	}
	path += "/attachments"
	attachments, _, err := getPage[graphAttachment](ctx, c.graph, path+"?$select="+attachmentFields, nil)
	if hasStatus(err, http.StatusBadRequest, http.StatusInternalServerError) {
		// The fields are refused on some mails: the bare call answers, with the contents too.
		attachments, _, err = getPage[graphAttachment](ctx, c.graph, path, nil)
	}
	if err != nil {
		return nil, c.mailFailure(err)
	}
	return attachments, nil
}

// ReadConversation reads the mails of a conversation, the oldest first, without drafts, junk and deleted mails.
func (c *Connector) ReadConversation(ctx context.Context, query core.ChatQuery) ([]core.SourceMessage, error) {
	limit := min(max(cmp.Or(query.Limit, defaultConversationLimit), 1), maxConversationLimit)
	mails, _, err := getPage[graphMail](ctx, c.graph, fmt.Sprintf("/me/messages?$filter=%s&$top=%d&$select=%s",
		equalFilter("conversationId", query.Ref), limit, mailFields), nil)
	if err != nil {
		return nil, err
	}
	owner, err := c.Owner(ctx)
	if err != nil {
		return nil, err
	}
	kept, err := c.keep(ctx, mails, nil)
	if err != nil {
		return nil, err
	}
	messages := []core.SourceMessage{}
	for _, mail := range kept {
		message := mail.message(owner, mail.sent, mailDetails{})
		if query.After == "" || instant(message.ReceivedAt).After(instant(query.After)) {
			messages = append(messages, message)
		}
	}
	slices.SortStableFunc(messages, byReceivedAt)
	return messages, nil
}

func byReceivedAt(a, b core.SourceMessage) int { return cmp.Compare(a.ReceivedAt, b.ReceivedAt) }

// FindMail gives the current ids of a mail that moved: its internet message id never changes.
func (c *Connector) FindMail(ctx context.Context, internetMessageID string) ([]string, error) {
	wanted := strings.TrimSpace(internetMessageID)
	if wanted == "" {
		return nil, &core.ConnectorError{Code: core.CodeExternal,
			Reason: c.environment.Translator.T("msg.m365_analyse.empty_internet_message_id")}
	}
	mails, err := c.searchInternetID(ctx, wanted, "id,internetMessageId,isDraft")
	if err != nil {
		return nil, err
	}
	refs := []string{}
	for _, mail := range mails {
		if !mail.Draft && mail.ID != "" {
			refs = append(refs, mail.ID)
		}
	}
	return refs, nil
}

func (c *Connector) searchInternetID(ctx context.Context, internetMessageID, fields string) ([]graphMail, error) {
	mails, _, err := getPage[graphMail](ctx, c.graph, fmt.Sprintf("/me/messages?$filter=%s&$top=%d&$select=%s",
		equalFilter("internetMessageId", internetMessageID), maxFoundMails, fields), nil)
	return mails, err
}

// equalFilter is the encoded filter `field eq 'value'`, the quotes of the value doubled as OData wants them.
func equalFilter(field, value string) string {
	return escapeID(field + " eq '" + strings.ReplaceAll(value, "'", "''") + "'")
}
