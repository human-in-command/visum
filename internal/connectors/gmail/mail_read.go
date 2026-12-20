// On-demand mail reads for Gmail (ported from `lire_mail`, `lire_classe_source`, `lire_conversation`,
// `chercher_mails`, `retrouver_mail`, `lister_pieces` and `telecharger_piece_detail` of
// `assistant/connecteurs/gmail/connecteur.py`).

package gmail

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/connectors/wire"
	"github.com/human-in-command/visum/internal/core"
)

const (
	defaultConversationLimit = 30
	defaultSearchLimit       = 20
	maxResultsLimit          = 100
	maxFoundMails            = 5
	maxFileBytes             = 100 << 20 // PIECE_LECTURE_MAX
)

var (
	_ core.ConnectorConversations = (*Connector)(nil)
	_ core.ConnectorMailSearch    = (*Connector)(nil)
	_ core.ConnectorMailFinder    = (*Connector)(nil)
	_ core.ConnectorSourceClass   = (*Connector)(nil)
)

// ReadMail reads one message by its Gmail ID with full MIME normalization.
func (c *Connector) ReadMail(ctx context.Context, messageRef string) (core.SourceMessage, error) {
	raw, err := c.readRawMail(ctx, messageRef, "full")
	if err != nil {
		return core.SourceMessage{}, err
	}
	owner, err := c.Owner(ctx)
	if err != nil {
		return core.SourceMessage{}, err
	}
	return c.analyzeMessage(ctx, raw, owner.Addresses)
}

// ReadSourceClass reads only labels (`format=minimal`) to determine primary vs other tab classification.
func (c *Connector) ReadSourceClass(ctx context.Context, messageRef string) (string, error) {
	raw, err := c.readRawMail(ctx, messageRef, "minimal")
	if err != nil {
		return "", err
	}
	return sourceClass(raw.LabelIDs), nil
}

// ReadConversation reads messages of a Gmail thread, oldest first, excluding drafts, spam, and trash.
func (c *Connector) ReadConversation(ctx context.Context, query core.ChatQuery) ([]core.SourceMessage, error) {
	if isInvalidRef(query.Ref) {
		return nil, c.staleMail(http.StatusNotFound, "")
	}
	limit := query.Limit
	if limit <= 0 {
		limit = defaultConversationLimit
	}
	path := "/threads/" + wire.QuotePath(query.Ref) + "?format=full"
	var thread struct {
		Messages []gmailMessage `json:"messages"`
	}
	if err := c.api.get(ctx, path, &thread); err != nil {
		return nil, c.mailFailure(err)
	}
	owner, err := c.Owner(ctx)
	if err != nil {
		return nil, err
	}
	messages := []core.SourceMessage{}
	for _, raw := range thread.Messages {
		if hasAnyLabel(raw.LabelIDs, discardedLabels...) {
			continue
		}
		msg, err := c.analyzeMessage(ctx, raw, owner.Addresses)
		if err != nil {
			return nil, err
		}
		if query.After == "" || instant(msg.ReceivedAt).After(instant(query.After)) {
			messages = append(messages, msg)
		}
	}
	slices.SortStableFunc(messages, byReceivedAt)
	if len(messages) > limit {
		messages = messages[len(messages)-limit:]
	}
	return messages, nil
}

// SearchMail searches Gmail using Gmail search query syntax and returns full messages in provider order.
func (c *Connector) SearchMail(ctx context.Context, query string, limit int) ([]core.SourceMessage, error) {
	top := min(max(cmp.Or(limit, defaultSearchLimit), 1), maxResultsLimit)
	params := url.Values{
		"q":          {query},
		"maxResults": {strconv.Itoa(top)},
	}
	var list struct {
		Messages []struct {
			ID string `json:"id"`
		} `json:"messages"`
	}
	if err := c.api.get(ctx, "/messages?"+params.Encode(), &list); err != nil {
		return nil, err
	}
	messages := make([]core.SourceMessage, 0, len(list.Messages))
	for _, item := range list.Messages {
		msg, err := c.ReadMail(ctx, item.ID)
		if err != nil {
			return nil, err
		}
		messages = append(messages, msg)
	}
	return messages, nil
}

// FindMail locates current Gmail IDs matching an RFC 822 Message-ID.
func (c *Connector) FindMail(ctx context.Context, internetMessageID string) ([]string, error) {
	value := strings.Trim(strings.TrimSpace(internetMessageID), "<>")
	if value == "" || strings.ContainsFunc(value, unicode.IsSpace) {
		return nil, &core.ConnectorError{
			Code:   core.CodeExternal,
			Reason: c.environment.Translator.T("msg.gmail_connecteur.message_id_unusable"),
		}
	}
	params := url.Values{
		"q":          {"rfc822msgid:" + value},
		"maxResults": {strconv.Itoa(maxFoundMails)},
	}
	var list struct {
		Messages []struct {
			ID string `json:"id"`
		} `json:"messages"`
	}
	if err := c.api.get(ctx, "/messages?"+params.Encode(), &list); err != nil {
		return nil, err
	}
	refs := make([]string, 0, len(list.Messages))
	for _, item := range list.Messages {
		if item.ID != "" {
			refs = append(refs, item.ID)
		}
	}
	return refs, nil
}

// ListAttachments returns the non-inline file attachments of a message, identified by stable partId.
func (c *Connector) ListAttachments(ctx context.Context, messageRef string) ([]core.SourceFile, error) {
	raw, err := c.readRawMail(ctx, messageRef, "full")
	if err != nil {
		return nil, err
	}
	_, files, _, err := bodyAndFiles(raw.Payload, c.partFetcher(ctx, raw.ID))
	if err != nil {
		return nil, err
	}
	return files, nil
}

// ReadAttachment reads an attachment's bytes into memory without writing to disk.
func (c *Connector) ReadAttachment(ctx context.Context, query core.AttachmentQuery) (core.AttachmentContent, error) {
	tr := c.environment.Translator
	if strings.TrimSpace(query.FileID) == "" {
		return core.AttachmentContent{}, &core.ConnectorError{
			Code:   core.CodeExternal,
			Reason: tr.T("msg.gmail_connecteur.attachment_not_found"),
		}
	}
	raw, err := c.readRawMail(ctx, query.MessageRef, "full")
	if err != nil {
		return core.AttachmentContent{}, err
	}
	var part *gmailPart
	for _, candidate := range leafParts(raw.Payload) {
		if partID(candidate) == query.FileID {
			part = candidate
			break
		}
	}
	if part == nil {
		return core.AttachmentContent{}, &core.ConnectorError{
			Code:   core.CodeExternal,
			Reason: tr.T("msg.gmail_connecteur.attachment_not_found"),
		}
	}
	limit := int64(maxFileBytes)
	if query.MaxBytes > 0 {
		limit = query.MaxBytes
	}
	if part.Body != nil && part.Body.Size > limit {
		return core.AttachmentContent{}, &core.ConnectorError{
			Code:   core.CodeExternal,
			Reason: tr.T("msg.gmail_connecteur.attachment_too_big", core.IntParam("size", part.Body.Size)),
		}
	}
	content, err := c.readPartBytes(ctx, raw.ID, part, limit)
	if err != nil {
		return core.AttachmentContent{}, err
	}
	if int64(len(content)) > limit {
		return core.AttachmentContent{}, &core.ConnectorError{
			Code:   core.CodeExternal,
			Reason: tr.T("msg.gmail_connecteur.attachment_too_big", core.IntParam("size", int64(len(content)))),
		}
	}
	name := wire.SafeFileName(cmp.Or(strings.TrimSpace(wire.DecodeHeader(part.Filename)), "piece-"+query.FileID))
	return core.AttachmentContent{Name: name, Type: part.MimeType, Content: content}, nil
}

func (c *Connector) readPartBytes(ctx context.Context, messageID string, part *gmailPart, limit int64) ([]byte, error) {
	if part.Body == nil {
		return nil, nil
	}
	data := part.Body.Data
	if data == "" && part.Body.AttachmentID != "" {
		var err error
		data, err = c.fetchAttachmentData(ctx, messageID, part.Body.AttachmentID, limit+limit/2+1<<20)
		if err != nil {
			return nil, err
		}
	}
	return decodeBase64URL(data)
}

func (c *Connector) readRawMail(ctx context.Context, messageRef, format string) (gmailMessage, error) {
	if isInvalidRef(messageRef) {
		return gmailMessage{}, c.staleMail(http.StatusNotFound, "")
	}
	address := "/messages/" + wire.QuotePath(messageRef) + "?format=" + url.QueryEscape(format)
	var raw gmailMessage
	if err := c.api.get(ctx, address, &raw); err != nil {
		return gmailMessage{}, c.mailFailure(err)
	}
	if raw.ID == "" {
		return gmailMessage{}, c.api.http.UnreadableReply(
			connectors.Request{Method: http.MethodGet, URL: gmailRoot + address}, http.StatusOK)
	}
	return raw, nil
}

func (c *Connector) analyzeMessage(ctx context.Context, raw gmailMessage, ownerAddresses []string) (core.SourceMessage, error) {
	return parseMessage(raw, ownerAddresses, c.partFetcher(ctx, raw.ID))
}

func (c *Connector) partFetcher(ctx context.Context, messageID string) partFetcher {
	return func(attachmentID string) (string, error) {
		return c.fetchAttachmentData(ctx, messageID, attachmentID, 0)
	}
}

func (c *Connector) fetchAttachmentData(ctx context.Context, messageID, attachmentID string, maxBytes int64) (string, error) {
	address := "/messages/" + wire.QuotePath(messageID) + "/attachments/" + wire.QuotePath(attachmentID)
	var answer struct {
		Data string `json:"data"`
	}
	if err := c.api.getUpTo(ctx, address, maxBytes, &answer); err != nil {
		return "", c.mailFailure(err)
	}
	return answer.Data, nil
}

func (c *Connector) mailFailure(err error) error {
	var failure *core.ConnectorError
	if errors.As(err, &failure) && failure.Status == http.StatusNotFound {
		return c.staleMail(failure.Status, failure.RemoteCode)
	}
	return err
}

func (c *Connector) staleMail(status int, remoteCode string) error {
	return &core.ConnectorError{
		Code:           core.CodeExternal,
		Status:         status,
		RemoteCode:     remoteCode,
		StaleReference: true,
		Reason:         c.environment.Translator.M("msg.gmail_connecteur.message_id_stale"),
	}
}

func isInvalidRef(ref string) bool {
	return strings.Trim(ref, ". ") == "" || strings.Contains(ref, "..")
}

func byReceivedAt(a, b core.SourceMessage) int { return cmp.Compare(a.ReceivedAt, b.ReceivedAt) }
