// Mail discovery for a Gmail collection pass without loss: the History API gives every mail added since the last
// stored position, a backlog cursor carries what one pass could not fetch, and a history too old to resume falls
// back to a listing and says so, naming the account. What the listing skips or the full backlog drops is recorded as
// a gap (#766), over a window that holds those mails.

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
	// cursorBacklogSince is an instant every backlog mail came after, "" when unknown or the backlog is empty.
	cursorBacklogSince = "mails_backlog_since"

	// mailGapChannel is the only mail folder of the pass and of its gaps: every mail but drafts, spam and trash.
	mailGapChannel = "mails"
)

// rescuedLabels are the labels whose removal can bring back a mail the pass had to ignore (spam, trash, draft).
var rescuedLabels = []string{"SPAM", "TRASH", "DRAFT"}

// mailDiscovery is what a pass found to read, newest first, and the history position to store afterwards ("" keeps
// none). cut says the listing reached its cap: mails older than the listed ones were skipped.
type mailDiscovery struct {
	ids  []string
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

// mailIDs are the mails this record adds or gives back.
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

// passTimes dates a gap: positionAt is when the stored history position was taken, backlogSince the instant the
// mails waiting at the end of this pass came after ("" when unknown, for both), passAt the instant of this pass.
type passTimes struct {
	positionAt   string
	backlogSince string
	passAt       string
}

// discoverMails finds the mails to read: from the stored history position when there is one and it is still valid,
// else by listing down to a known mail.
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

// passLoss is what a pass will never read: the mails older than a cut listing, and those its full backlog dropped.
// queue is what the pass had to read, the listed mails first; dropped is its oldest end.
type passLoss struct {
	queue   []string
	listed  int
	dropped []string
	cut     bool
}

// oldestListedKept is the oldest listed mail the pass read or kept for later, "" when there is none.
func (l passLoss) oldestListedKept() string {
	kept := min(l.listed, len(l.queue)-len(l.dropped))
	if kept == 0 {
		return ""
	}
	return l.queue[kept-1]
}

// lossGap is the one window holding all a pass lost. When listed mails are lost it ends at the oldest listed mail
// still held, newer than every lost one; when only earlier mails are, at the pass instant. It starts where the lost
// mails came after: the position for a cut listing, the older start of the backlog when the backlog dropped. A start
// not before the end is left to the store, rather than naming mails that were read.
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

// mailInstant is when a mail was received, "" when there is no mail or it cannot be read: only an error that ends the
// pass is returned.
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

// historySince lists the mails added (or given back from spam, trash or drafts) after the history position since.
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

// queueMails orders what to read: the new mails first, then the backlog of earlier passes, each once, none known.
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

// capBacklog keeps at most maxBacklog ids of the unread ones and of those to retry. The dropped ones are the end of
// unread, the oldest; a mail to retry, newer than them, is never dropped.
func capBacklog(unread, retry []string) (kept, dropped []string) {
	room := min(max(maxBacklog-len(retry), 0), len(unread))
	return append(slices.Clone(unread[:room]), retry...), unread[room:]
}
