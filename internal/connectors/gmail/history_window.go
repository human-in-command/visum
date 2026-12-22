// The window reader of Gmail (#773): the mails received between two instants, read page by page to fill a gap of the
// ledger. Strictly read-only: it lists and gets, and never changes a mail or a label.

package gmail

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"

	"github.com/human-in-command/visum/internal/core"
)

var _ core.ConnectorHistoryWindow = (*Connector)(nil)

// PageHistoryWindow reads one page of the mails received within [fromISO, toISO], newest first. suite is the Next of
// the previous page. Drafts, spam and trash are left out, as by the collection pass.
func (c *Connector) PageHistoryWindow(
	ctx context.Context,
	folder, fromISO, toISO, suite string,
) (core.HistoryMailPage, error) {
	if folder != mailGapChannel {
		return core.HistoryMailPage{}, fmt.Errorf("gmail mail folder %q is not the one of its gaps", folder)
	}
	from, err := core.ParseUTC(fromISO)
	if err != nil {
		return core.HistoryMailPage{}, fmt.Errorf("window start: %w", err)
	}
	to, err := core.ParseUTC(toISO)
	if err != nil {
		return core.HistoryMailPage{}, fmt.Errorf("window end: %w", err)
	}
	owner, err := c.Owner(ctx)
	if err != nil {
		return core.HistoryMailPage{}, err
	}
	// Gmail excludes both bounds: ask one second wider, then filter exactly.
	params := url.Values{
		"maxResults": {strconv.Itoa(defaultMailLimit)},
		"q":          {fmt.Sprintf("after:%d before:%d -in:drafts", from.Unix()-1, to.Unix()+1)},
	}
	if suite != "" {
		params.Set("pageToken", suite)
	}
	var list struct {
		Messages []struct {
			ID string `json:"id"`
		} `json:"messages"`
		NextPageToken string `json:"nextPageToken"`
	}
	if err := c.api.get(ctx, "/messages?"+params.Encode(), &list); err != nil {
		return core.HistoryMailPage{}, err
	}
	page := core.HistoryMailPage{
		Messages: []core.SourceMessage{},
		Channels: []core.SourceChannel{},
		Next:     list.NextPageToken,
		Done:     list.NextPageToken == "",
	}
	start, end := core.ToUTCISO(from), core.ToUTCISO(to)
	seenChannels := map[string]bool{}
	for _, item := range list.Messages {
		raw, err := c.readRawMail(ctx, item.ID, "full")
		if hasStatus(err, http.StatusNotFound) {
			continue // removed since it was listed
		}
		if err != nil {
			return core.HistoryMailPage{}, err
		}
		received := internalDateUTC(raw.InternalDate)
		page.Oldest = received
		if received < start || received > end || hasAnyLabel(raw.LabelIDs, discardedLabels...) {
			continue
		}
		msg, err := c.analyzeMessage(ctx, raw, owner.Addresses)
		if err != nil {
			return core.HistoryMailPage{}, err
		}
		page.Messages = append(page.Messages, msg)
		if !seenChannels[msg.ChannelRef] {
			seenChannels[msg.ChannelRef] = true
			page.Channels = append(page.Channels, channelFromMessage(msg))
		}
	}
	return page, nil
}
