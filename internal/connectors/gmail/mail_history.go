package gmail

import (
	"cmp"
	"context"
	"net/http"
	"net/url"
	"slices"
	"strconv"

	"github.com/human-in-command/visum/internal/core"
)

const (
	maxHistoryPages = 200
	maxListPages    = 40
	maxBacklog      = 2000
	historyPageSize = 500

	cursorHistory = "historique"
	cursorBacklog = "mails_en_attente"
	// cursorPositionAt is the instant of the pass that stored the history position: what a gap skipped came after it.
	cursorPositionAt = "mails_position_at"
	// an instant every backlog mail came after; "" when unknown or the backlog is empty.
	cursorBacklogSince = "mails_backlog_since"

	mailGapChannel = "mails"
)

var rescuedLabels = []string{"SPAM", "TRASH", "DRAFT"}

type mailDiscovery struct {
	ids []string
	// the history position to store afterwards; "" keeps none.
	next string
	cut  bool
}

type historyRecord struct {
	ID            string `json:"id"`
	MessagesAdded []struct {
		Message historyMessage `json:"message"`
	} `json:"messagesAdded"`
	LabelsRemoved []struct {
		Message  historyMessage `json:"message"`
		LabelIDs []string       `json:"labelIds"`
	} `json:"labelsRemoved"`
}

type historyMessage struct {
	ID string `json:"id"`
}

func (r historyRecord) mailIDs() []string {
	var ids []string
	for _, added := range r.MessagesAdded {
		ids = append(ids, added.Message.ID)
	}
	for _, removed := range r.LabelsRemoved {
		if hasAnyLabel(removed.LabelIDs, rescuedLabels...) {
			ids = append(ids, removed.Message.ID)
		}
	}
	return ids
}

type passTimes struct {
	// positionAt and backlogSince are "" when unknown.
	positionAt   string
	backlogSince string
	passAt       string
}

func (c *Connector) discoverMails(
	ctx context.Context,
	owner core.SourceAccount,
	since string,
	pageSize int,
	known map[string]bool,
	initial bool,
	times passTimes,
	out *core.Collection,
) (mailDiscovery, error) {
	if since != "" {
		found, err := c.historySince(ctx, since)
		if err == nil || !hasStatus(err, http.StatusNotFound) {
			return found, err
		}
		out.Warnings = append(out.Warnings, c.environment.Translator.T(
			"msg.gmail_connecteur.history_expired",
			core.StringParam("account", owner.Mail),
		))
		out.Gaps = append(out.Gaps, core.CollectionGap{
			Channel: mailGapChannel, From: times.positionAt, To: times.passAt, Reason: core.GapHistoryExpired,
		})
	}
	ids, truncated, err := c.listNewMailIDs(ctx, pageSize, known, initial)
	if err != nil {
		return mailDiscovery{}, err
	}
	if truncated {
		out.Warnings = append(out.Warnings, c.environment.Translator.T(
			"msg.gmail_connecteur.too_many_new",
			core.StringParam("account", owner.Mail),
			core.IntParam("n", int64(len(ids))),
		))
	}
	return mailDiscovery{ids: ids, next: c.profileHistoryID(), cut: truncated}, nil
}

type passLoss struct {
	queue   []string
	listed  int
	dropped []string
	cut     bool
}

func (l passLoss) oldestListedKept() string {
	kept := min(l.listed, len(l.queue)-len(l.dropped))
	if kept == 0 {
		return ""
	}
	return l.queue[kept-1]
}

// A start not before the end is left to the store: it would name mails already read.
func (c *Connector) lossGap(ctx context.Context, loss passLoss, times passTimes) (core.CollectionGap, error) {
	gap := core.CollectionGap{Channel: mailGapChannel, To: times.passAt, Reason: core.GapPageLimit}
	if loss.cut || loss.listed > len(loss.queue)-len(loss.dropped) {
		to, err := c.mailInstant(ctx, loss.oldestListedKept())
		if err != nil {
			return core.CollectionGap{}, err
		}
		gap.To = cmp.Or(to, gap.To)
	}
	from := times.positionAt
	if len(loss.dropped) > 0 {
		from = times.backlogSince
		if from == "" {
			// A backlog kept before its start was recorded: its last mail is the best date left.
			oldest, err := c.mailInstant(ctx, loss.dropped[len(loss.dropped)-1])
			if err != nil {
				return core.CollectionGap{}, err
			}
			from = oldest
		}
	}
	if from < gap.To {
		gap.From = from
	}
	return gap, nil
}

func (c *Connector) mailInstant(ctx context.Context, id string) (string, error) {
	if id == "" {
		return "", nil
	}
	raw, err := c.readRawMail(ctx, id, "minimal")
	if endsPass(ctx, err) {
		return "", err
	}
	if err != nil || raw.InternalDate == "" {
		return "", nil //nolint:nilerr // a mail that cannot be read has no date: the gap is dated wider
	}
	return internalDateUTC(raw.InternalDate), nil
}

func (c *Connector) historySince(ctx context.Context, since string) (mailDiscovery, error) {
	var ids []string
	next, page := since, ""
	for range maxHistoryPages {
		params := url.Values{
			"startHistoryId": {since},
			"maxResults":     {strconv.Itoa(historyPageSize)},
			"historyTypes":   {"messageAdded", "labelRemoved"},
		}
		if page != "" {
			params.Set("pageToken", page)
		}
		var list struct {
			History       []historyRecord `json:"history"`
			NextPageToken string          `json:"nextPageToken"`
			HistoryID     string          `json:"historyId"`
		}
		if err := c.api.get(ctx, "/history?"+params.Encode(), &list); err != nil {
			return mailDiscovery{}, err
		}
		for _, record := range list.History {
			ids = append(ids, record.mailIDs()...)
			next = cmp.Or(record.ID, next)
		}
		page = list.NextPageToken
		if page == "" {
			next = cmp.Or(list.HistoryID, next)
			break
		}
	}
	slices.Reverse(ids)
	return mailDiscovery{ids: ids, next: next}, nil
}

func queueMails(found, backlog []string, known map[string]bool) []string {
	queue := make([]string, 0, len(found)+len(backlog))
	queued := map[string]bool{}
	for _, list := range [][]string{found, backlog} {
		for _, id := range list {
			if id != "" && !known[id] && !queued[id] {
				queued[id] = true
				queue = append(queue, id)
			}
		}
	}
	return queue
}

func capBacklog(unread, retry []string) (kept, dropped []string) {
	room := min(max(maxBacklog-len(retry), 0), len(unread))
	return append(slices.Clone(unread[:room]), retry...), unread[room:]
}
