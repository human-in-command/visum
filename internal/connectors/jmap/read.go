// JMAP mail, conversation, search, and Message-ID lookup reads.
package jmap

import (
	"context"
	"encoding/json"
	"slices"
	"strings"

	"github.com/human-in-command/visum/internal/connectors/wire"
	"github.com/human-in-command/visum/internal/core"
)

func (c *Connector) ReadMail(ctx context.Context, messageRef string) (core.SourceMessage, error) {
	return c.readMailWithMode(ctx, messageRef, true)
}

func (c *Connector) readMailWithMode(ctx context.Context, messageRef string, readOnly bool) (core.SourceMessage, error) {
	emailID, ok := parseMessageRef(messageRef)
	if !ok {
		return core.SourceMessage{}, &core.ConnectorError{
			Code:   core.CodeExternal,
			Reason: c.tr.T("msg.jmap.invalid_target", core.StringParam("cible", messageRef)),
		}
	}
	sess, err := c.discoverSession(ctx)
	if err != nil {
		return core.SourceMessage{}, err
	}
	mailboxes, err := c.fetchMailboxesWithMode(ctx, sess, readOnly)
	if err != nil {
		return core.SourceMessage{}, err
	}
	emails, _, err := c.getEmailsByIDsWithMode(ctx, sess, []string{emailID}, emailFetchProperties, readOnly)
	if err != nil {
		return core.SourceMessage{}, err
	}
	if len(emails) == 0 {
		return core.SourceMessage{}, &core.ConnectorError{
			Code:           core.CodeExternal,
			Status:         404,
			StaleReference: true,
			Reason:         "JMAP email not found",
		}
	}
	ownerAddrs, err := c.resolveOwnerAddresses(ctx)
	if err != nil {
		return core.SourceMessage{}, err
	}
	return normalizeEmail(emails[0], ownerAddrs, mailboxRolesMap(mailboxes)), nil
}

func discardedReadEmail(em jmapEmail, roles map[string]string) bool {
	return em.Keywords["$draft"] || hasRole(em.MailboxIDs, roles, "junk")
}

func searchMailFilter(query string, roles map[string]string) map[string]any {
	filter := map[string]any{"notKeyword": "$draft"}
	if trimmed := strings.TrimSpace(query); trimmed != "" {
		filter["text"] = trimmed
	}
	var junk []string
	for id, role := range roles {
		if role == "junk" {
			junk = append(junk, id)
		}
	}
	if len(junk) == 0 {
		return filter
	}
	slices.Sort(junk)
	conditions := make([]any, 0, len(junk)+1)
	conditions = append(conditions, filter)
	for _, id := range junk {
		conditions = append(conditions, map[string]any{"operator": "NOT", "conditions": []any{map[string]any{"inMailbox": id}}})
	}
	return map[string]any{"operator": "AND", "conditions": conditions}
}

func (c *Connector) ReadConversation(ctx context.Context, query core.ChatQuery) ([]core.SourceMessage, error) {
	isThread, id, ok := parseConversationRef(query.Ref)
	if !ok {
		return nil, &core.ConnectorError{
			Code:   core.CodeExternal,
			Reason: c.tr.T("msg.jmap.invalid_target", core.StringParam("cible", query.Ref)),
		}
	}
	sess, err := c.discoverSession(ctx)
	if err != nil {
		return nil, err
	}
	mailboxes, err := c.fetchMailboxes(ctx, sess)
	if err != nil {
		return nil, err
	}
	roles := mailboxRolesMap(mailboxes)
	ownerAddrs, err := c.resolveOwnerAddresses(ctx)
	if err != nil {
		return nil, err
	}

	if after, err := core.ParseUTC(query.After); err == nil {
		query.After = core.ToUTCISO(after)
	}
	threadID := id
	if !isThread {
		emails, _, getErr := c.getEmailsByIDs(ctx, sess, []string{id}, emailFetchProperties)
		if getErr != nil {
			return nil, getErr
		}
		if len(emails) == 0 {
			return nil, &core.ConnectorError{Code: core.CodeExternal, Status: 404, StaleReference: true, Reason: "JMAP email not found"}
		}
		if !isValidID(emails[0].ThreadID) {
			if discardedReadEmail(emails[0], roles) {
				return []core.SourceMessage{}, nil
			}
			msg := normalizeEmail(emails[0], ownerAddrs, roles)
			if query.After != "" && msg.ReceivedAt <= query.After {
				return []core.SourceMessage{}, nil
			}
			return wire.NotAfter([]core.SourceMessage{msg}, query.Until), nil
		}
		threadID = emails[0].ThreadID
	}

	emailIDs, err := c.fetchThreadEmailIDs(ctx, sess, threadID)
	if err != nil {
		return nil, err
	}
	if len(emailIDs) == 0 {
		return []core.SourceMessage{}, nil
	}
	emails, _, err := c.getEmailsByIDs(ctx, sess, emailIDs, emailFetchProperties)
	if err != nil {
		return nil, err
	}
	messages := make([]core.SourceMessage, 0, len(emails))
	for _, em := range emails {
		if discardedReadEmail(em, roles) {
			continue
		}
		msg := normalizeEmail(em, ownerAddrs, roles)
		if query.After != "" && msg.ReceivedAt <= query.After {
			continue
		}
		messages = append(messages, msg)
	}
	messages = wire.NotAfter(messages, query.Until)
	slices.SortFunc(messages, compareMessages)
	if query.Limit > 0 && len(messages) > query.Limit {
		messages = messages[len(messages)-query.Limit:]
	}
	return messages, nil
}

func (c *Connector) SearchMail(ctx context.Context, query string, limit int) ([]core.SourceMessage, error) {
	sess, err := c.discoverSession(ctx)
	if err != nil {
		return nil, err
	}
	mailboxes, err := c.fetchMailboxes(ctx, sess)
	if err != nil {
		return nil, err
	}
	roles := mailboxRolesMap(mailboxes)
	filter := searchMailFilter(query, roles)
	page, err := c.queryAndGetEmails(ctx, sess, filter, 0, clampLimit(limit, defaultCollectLimit, maxCollectLimit))
	if err != nil {
		return nil, err
	}
	ownerAddrs, err := c.resolveOwnerAddresses(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]core.SourceMessage, 0, len(page.emails))
	for _, em := range page.emails {
		if discardedReadEmail(em, roles) {
			continue
		}
		out = append(out, normalizeEmail(em, ownerAddrs, roles))
	}
	return out, nil
}

func (c *Connector) FindMail(ctx context.Context, internetMessageID string) ([]string, error) {
	trimmed := strings.TrimSpace(internetMessageID)
	if trimmed == "" {
		return []string{}, nil
	}
	sess, err := c.discoverSession(ctx)
	if err != nil {
		return nil, err
	}
	results, _, err := c.call(ctx, sess, true, []string{urnCore, urnMail}, []methodCall{
		{
			Name: "Email/query",
			Args: map[string]any{
				"accountId": sess.MailAccountID,
				"filter":    map[string]any{"header": []string{"Message-ID", trimmed}, "notKeyword": "$draft"},
			},
			CallID: "q0",
		},
	})
	if err != nil {
		return nil, err
	}
	var qOut struct {
		IDs []string `json:"ids"`
	}
	if len(results) == 0 || json.Unmarshal(results[0].Data, &qOut) != nil {
		return nil, &core.ConnectorError{Code: core.CodeExternal, Reason: "unreadable Email/query response"}
	}
	refs := make([]string, 0, len(qOut.IDs))
	for _, id := range qOut.IDs {
		if isValidID(id) {
			refs = append(refs, messageRef(id))
		}
	}
	return refs, nil
}

func (c *Connector) fetchMailboxes(ctx context.Context, sess sessionInfo) ([]jmapMailbox, error) {
	return c.fetchMailboxesWithMode(ctx, sess, true)
}

func (c *Connector) fetchMailboxesWithMode(ctx context.Context, sess sessionInfo, readOnly bool) ([]jmapMailbox, error) {
	results, _, err := c.call(ctx, sess, readOnly, []string{urnCore, urnMail}, []methodCall{
		{
			Name: "Mailbox/get",
			Args: map[string]any{
				"accountId":  sess.MailAccountID,
				"properties": []string{"id", "name", "role"},
			},
			CallID: "mb0",
		},
	})
	if err != nil {
		return nil, err
	}
	var out struct {
		List []jmapMailbox `json:"list"`
	}
	if len(results) == 0 || json.Unmarshal(results[0].Data, &out) != nil {
		return nil, &core.ConnectorError{Code: core.CodeExternal, Reason: "unreadable Mailbox/get response"}
	}
	return out.List, nil
}

func (c *Connector) fetchThreadEmailIDs(ctx context.Context, sess sessionInfo, threadID string) ([]string, error) {
	results, _, err := c.call(ctx, sess, true, []string{urnCore, urnMail}, []methodCall{
		{
			Name: "Thread/get",
			Args: map[string]any{
				"accountId": sess.MailAccountID,
				"ids":       []string{threadID},
			},
			CallID: "th0",
		},
	})
	if err != nil {
		return nil, err
	}
	var out struct {
		List []struct {
			ID       string   `json:"id"`
			EmailIDs []string `json:"emailIds"`
		} `json:"list"`
		NotFound []string `json:"notFound"`
	}
	if len(results) == 0 || json.Unmarshal(results[0].Data, &out) != nil {
		return nil, &core.ConnectorError{Code: core.CodeExternal, Reason: "unreadable Thread/get response"}
	}
	if len(out.List) == 0 {
		return nil, &core.ConnectorError{Code: core.CodeExternal, Status: 404, StaleReference: true, Reason: "JMAP thread not found"}
	}
	return out.List[0].EmailIDs, nil
}

func (c *Connector) getEmailsByIDs(
	ctx context.Context,
	sess sessionInfo,
	ids []string,
	properties []string,
) ([]jmapEmail, string, error) {
	return c.getEmailsByIDsWithMode(ctx, sess, ids, properties, true)
}

func (c *Connector) getEmailsByIDsWithMode(
	ctx context.Context,
	sess sessionInfo,
	ids []string,
	properties []string,
	readOnly bool,
) ([]jmapEmail, string, error) {
	if len(ids) == 0 {
		return nil, "", nil
	}
	results, _, err := c.call(ctx, sess, readOnly, []string{urnCore, urnMail}, []methodCall{
		{
			Name: "Email/get",
			Args: map[string]any{
				"accountId":           sess.MailAccountID,
				"ids":                 ids,
				"properties":          properties,
				"fetchTextBodyValues": true,
				"fetchHTMLBodyValues": true,
			},
			CallID: "em0",
		},
	})
	if err != nil {
		return nil, "", err
	}
	var out struct {
		State string      `json:"state"`
		List  []jmapEmail `json:"list"`
	}
	if len(results) == 0 || json.Unmarshal(results[0].Data, &out) != nil {
		return nil, "", &core.ConnectorError{Code: core.CodeExternal, Reason: "unreadable Email/get response"}
	}
	return out.List, out.State, nil
}

type emailPage struct {
	ids      []string
	emails   []jmapEmail
	notFound []string
	state    string
	last     bool
}

func (c *Connector) queryAndGetEmails(
	ctx context.Context,
	sess sessionInfo,
	filter map[string]any,
	position, limit int,
) (emailPage, error) {
	qArgs := map[string]any{
		"accountId": sess.MailAccountID,
		"sort":      []map[string]any{{"property": "receivedAt", "isAscending": false}},
		"limit":     limit,
	}
	if len(filter) > 0 {
		qArgs["filter"] = filter
	}
	if position > 0 {
		qArgs["position"] = position
	}
	results, _, err := c.call(ctx, sess, true, []string{urnCore, urnMail}, []methodCall{
		{
			Name:   "Email/query",
			Args:   qArgs,
			CallID: "q0",
		},
		{
			Name: "Email/get",
			Args: map[string]any{
				"accountId": sess.MailAccountID,
				"#ids": map[string]any{
					"resultOf": "q0",
					"name":     "Email/query",
					"path":     "/ids",
				},
				"properties":          emailFetchProperties,
				"fetchTextBodyValues": true,
				"fetchHTMLBodyValues": true,
			},
			CallID: "em0",
		},
	})
	if err != nil {
		return emailPage{}, err
	}
	var listed struct {
		IDs   []string `json:"ids"`
		Limit int      `json:"limit"`
	}
	if len(results) < 2 || json.Unmarshal(results[0].Data, &listed) != nil {
		return emailPage{}, &core.ConnectorError{Code: core.CodeExternal, Reason: "unreadable Email/query response"}
	}
	var out struct {
		State    string      `json:"state"`
		List     []jmapEmail `json:"list"`
		NotFound []string    `json:"notFound"`
	}
	if json.Unmarshal(results[1].Data, &out) != nil {
		return emailPage{}, &core.ConnectorError{Code: core.CodeExternal, Reason: "unreadable Email/get response"}
	}
	if listed.Limit > 0 {
		limit = min(limit, listed.Limit)
	}
	return emailPage{
		ids:      listed.IDs,
		emails:   out.List,
		notFound: out.NotFound,
		state:    out.State,
		last:     len(listed.IDs) < limit,
	}, nil
}
