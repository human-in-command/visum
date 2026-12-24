// Mail search at the source (core.ConnectorMailSearch) via Microsoft Graph `/me/messages`.

package m365

import (
	"cmp"
	"context"
	"fmt"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

const (
	defaultSearchLimit = 20
	maxSearchLimit     = 100
	searchMailFields   = "id,receivedDateTime,sentDateTime,subject,from,toRecipients,ccRecipients,bccRecipients,bodyPreview," +
		"hasAttachments,conversationId,internetMessageId,isRead,inferenceClassification,isDraft,parentFolderId"
)

// SearchMail searches Microsoft 365 messages via Microsoft Graph (`$search` or recent messages when blank),
// excluding drafts, junk, and deleted items, and returns normalized source messages using bodyPreview.
func (c *Connector) SearchMail(ctx context.Context, query string, limit int) ([]core.SourceMessage, error) {
	top := min(max(cmp.Or(limit, defaultSearchLimit), 1), maxSearchLimit)
	mails, _, err := getPage[graphMail](ctx, c.graph, searchMailAddress(query, top), nil)
	if err != nil {
		return nil, err
	}
	kept, err := c.keep(ctx, mails, nil)
	if err != nil {
		return nil, err
	}
	if len(kept) == 0 {
		return []core.SourceMessage{}, nil
	}
	owner, err := c.Owner(ctx)
	if err != nil {
		return nil, err
	}
	messages := make([]core.SourceMessage, len(kept))
	for i, mail := range kept {
		messages[i] = mail.message(owner, mail.sent, mailDetails{})
		messages[i].MailFacts = nil // the search asks for neither the headers nor the flag
		// the blind copies, which the typed fields carry elsewhere: a sealed one must be known
		for _, person := range mail.Bcc {
			messages[i].Recipients = append(messages[i].Recipients, core.SourceRecipient{Name: person.Address.Name,
				Mail: strings.ToLower(person.Address.Address), Role: core.MailRoleBcc})
		}
	}
	return messages, nil
}

func searchMailAddress(query string, top int) string {
	trimmed := strings.TrimSpace(query)
	if trimmed == "" {
		return fmt.Sprintf("/me/messages?$top=%d&$orderby=receivedDateTime%%20desc&$select=%s", top, searchMailFields)
	}
	return fmt.Sprintf("/me/messages?$search=%s&$top=%d&$select=%s", searchFilter(trimmed), top, searchMailFields)
}

// searchFilter encodes a Graph `$search="..."` query parameter value, escaping `\` and `"` inside the outer quotes.
func searchFilter(query string) string {
	escaped := strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(query)
	return escapeID(`"` + escaped + `"`)
}
