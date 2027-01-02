package jmap

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

var _ core.ConnectorHistoryWindow = (*Connector)(nil)

type historyCursor struct {
	position int
	anchor   string
}

func parseHistoryCursor(suite string) (historyCursor, error) {
	if suite == "" {
		return historyCursor{}, nil
	}
	rawPosition, anchor, ok := strings.Cut(suite, ":")
	position, err := strconv.Atoi(rawPosition)
	if !ok || anchor == "" || err != nil || position < 0 || position > int(^uint(0)>>1)-maxCollectLimit {
		return historyCursor{}, fmt.Errorf("invalid JMAP history cursor")
	}
	return historyCursor{position: position, anchor: anchor}, nil
}

func (c *Connector) PageHistoryWindow(ctx context.Context, folder, fromISO, toISO, suite string) (core.HistoryMailPage, error) {
	if folder != mailGapChannel {
		return core.HistoryMailPage{}, fmt.Errorf("JMAP mail folder %q is not the one of its gaps", folder)
	}
	from, err := core.ParseUTC(fromISO)
	if err != nil {
		return core.HistoryMailPage{}, fmt.Errorf("window start: %w", err)
	}
	to, err := core.ParseUTC(toISO)
	if err != nil {
		return core.HistoryMailPage{}, fmt.Errorf("window end: %w", err)
	}
	if to.Before(from) {
		return core.HistoryMailPage{}, fmt.Errorf("window end precedes start")
	}
	cursor, err := parseHistoryCursor(suite)
	if err != nil {
		return core.HistoryMailPage{}, err
	}
	sess, err := c.discoverSession(ctx)
	if err != nil {
		return core.HistoryMailPage{}, err
	}
	mailboxes, err := c.fetchMailboxes(ctx, sess)
	if err != nil {
		return core.HistoryMailPage{}, err
	}
	ownerAddrs, err := c.requireOwnerAddresses(ctx)
	if err != nil {
		return core.HistoryMailPage{}, err
	}
	filter := map[string]any{"after": core.ToUTCISO(from), "before": core.ToUTCISO(to.Add(time.Second))}
	page, cursor, err := c.readHistoryPage(ctx, sess, filter, cursor)
	if err != nil {
		return core.HistoryMailPage{}, err
	}
	return makeHistoryPage(page, cursor, core.ToUTCISO(from), core.ToUTCISO(to), ownerAddrs, mailboxRolesMap(mailboxes))
}

func (c *Connector) readHistoryPage(ctx context.Context, sess sessionInfo, filter map[string]any, cursor historyCursor) (emailPage, historyCursor, error) {
	limit := defaultCollectLimit
	if cursor.anchor != "" {
		limit++
	}
	page, err := c.queryAndGetEmails(ctx, sess, filter, cursor.position, limit)
	if err != nil {
		return emailPage{}, cursor, err
	}
	if err := validateHistoryPage(page); err != nil {
		return emailPage{}, cursor, err
	}
	if cursor.anchor != "" && (len(page.ids) == 0 || page.ids[0] != cursor.anchor) {
		cursor = historyCursor{}
		page, err = c.queryAndGetEmails(ctx, sess, filter, 0, defaultCollectLimit)
		if err != nil {
			return emailPage{}, cursor, err
		}
		if err := validateHistoryPage(page); err != nil {
			return emailPage{}, cursor, err
		}
	}
	if cursor.anchor != "" && len(page.ids) == 1 && !page.last {
		return emailPage{}, cursor, fmt.Errorf("JMAP history cursor cannot advance")
	}
	return page, cursor, nil
}

func historyPageError(page emailPage) error {
	return fmt.Errorf(
		"unreadable JMAP history query (ids=%d emails=%d not_found=%d last=%t)",
		len(page.ids), len(page.emails), len(page.notFound), page.last,
	)
}

func validateHistoryPage(page emailPage) error {
	if page.ids == nil || len(page.ids) != len(page.emails)+len(page.notFound) || (!page.last && len(page.ids) == 0) {
		return historyPageError(page)
	}
	ids := make(map[string]bool, len(page.ids))
	for _, id := range page.ids {
		if id == "" || ids[id] {
			return historyPageError(page)
		}
		ids[id] = true
	}
	for _, em := range page.emails {
		if !ids[em.ID] {
			return historyPageError(page)
		}
		delete(ids, em.ID)
	}
	for _, id := range page.notFound {
		if !ids[id] {
			return historyPageError(page)
		}
		delete(ids, id)
	}
	return nil
}

func makeHistoryPage(page emailPage, cursor historyCursor, start, end string, ownerAddrs []string, roles map[string]string) (core.HistoryMailPage, error) {
	out := core.HistoryMailPage{Messages: []core.SourceMessage{}, Channels: []core.SourceChannel{}, Done: page.last}
	if !page.last {
		last := len(page.ids) - 1
		out.Next = strconv.Itoa(cursor.position+last) + ":" + page.ids[last]
	}
	seenChannels := map[string]bool{}
	for _, em := range page.emails {
		received := normalizeTimestamp(em.ReceivedAt)
		if received == "" {
			return core.HistoryMailPage{}, fmt.Errorf("unreadable JMAP email date")
		}
		if out.Oldest == "" || received < out.Oldest {
			out.Oldest = received
		}
		if em.ID == cursor.anchor || received < start || received > end || em.Keywords["$draft"] || hasRole(em.MailboxIDs, roles, "junk") {
			continue
		}
		msg := normalizeEmail(em, ownerAddrs, roles)
		out.Messages = append(out.Messages, msg)
		if !seenChannels[msg.ChannelRef] {
			seenChannels[msg.ChannelRef] = true
			out.Channels = append(out.Channels, core.SourceChannel{Ref: msg.ChannelRef, Type: core.ChannelMail, Title: msg.Subject})
		}
	}
	if out.Oldest != "" && out.Oldest < start {
		out.Done = true
		out.Next = ""
	}
	return out, nil
}
