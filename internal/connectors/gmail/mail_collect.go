// Mail and Google Calendar collection pass for Gmail (ported from `collecter` of
// `assistant/connecteurs/gmail/connecteur.py`): walks mail pages down to already-seen IDs, keeps drafts/spam/trash
// unseen, collects filtered Google calendars when authorized, and preserves per-section cursors.

package gmail

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"time"

	"github.com/human-in-command/visum/internal/connectors/wire"
	"github.com/human-in-command/visum/internal/core"
)

const (
	defaultMailLimit    = 25
	defaultCalendarDays = 14
	maxCollectPages     = 4
	maxSeenMails        = 500

	sectionMails      = "mails"
	sectionCalendar   = "agenda"
	cursorSeen        = "mails_vus"
	cursorCalendar    = "agenda_vu"
	cursorLimitsNoted = "limites_signalees" //nolint:misspell // stored cursor key shared with Python
	limitNoCalendar   = "gmail_sans_agenda"
)

// Collect runs one collection pass. Teams and notes scopes have nothing to read in Gmail.
func (c *Connector) Collect(ctx context.Context, request core.CollectRequest) (core.Collection, error) {
	c.api.throttle.forget()
	out := emptyCollection()
	out.Cursors = wire.CloneCursors(request.Cursors)
	dropNullCursors(out.Cursors)
	out.Cursors["v"] = json.RawMessage("1")

	switch request.Scope {
	case core.CollectNotes, core.CollectTeams:
		return out, nil
	case core.CollectAll, core.CollectWithoutTeams:
	}

	owner, err := c.Owner(ctx)
	if err != nil {
		return core.Collection{}, err
	}

	var firstErr error
	attempted := 1
	if err := c.collectMails(ctx, request, owner, &out); err != nil {
		if endsPass(ctx, err) {
			return core.Collection{}, err
		}
		firstErr = err
		out.FailedSections = append(out.FailedSections, sectionMails)
		out.Warnings = append(out.Warnings, sectionMails+" : "+err.Error())
	}

	ranCalendar, calErr := c.collectCalendarSection(ctx, request, owner, &out)
	if ranCalendar {
		attempted++
	}
	if calErr != nil {
		if endsPass(ctx, calErr) {
			return core.Collection{}, calErr
		}
		if firstErr == nil {
			firstErr = calErr
		}
		out.FailedSections = append(out.FailedSections, sectionCalendar)
		out.Warnings = append(out.Warnings, c.environment.Translator.T(
			"msg.gmail_connecteur.calendar_error",
			core.StringParam("detail", calErr.Error()),
		))
	}

	if firstErr != nil && len(out.FailedSections) == attempted {
		return core.Collection{}, firstErr
	}
	slices.SortStableFunc(out.Messages, byReceivedAt)
	out.FirstPass = len(out.InitialSections) > 0
	return out, nil
}

func (c *Connector) collectCalendarSection(
	ctx context.Context,
	request core.CollectRequest,
	owner core.SourceAccount,
	out *core.Collection,
) (ran bool, err error) {
	token, tokErr := c.tokens.Token(ctx)
	if endsPass(ctx, tokErr) {
		return true, tokErr
	}
	limits, _ := cursor[[]string](request.Cursors, cursorLimitsNoted)
	if limits == nil {
		limits = []string{}
	}
	if tokErr != nil || !hasCalendarScope(token) {
		if !slices.Contains(limits, limitNoCalendar) {
			out.Warnings = append(out.Warnings, c.environment.Translator.M("msg.gmail_connecteur.limits_no_calendar"))
			limits = append(limits, limitNoCalendar)
		}
		if err := setCursor(out.Cursors, cursorLimitsNoted, limits); err != nil {
			return false, err
		}
		return false, nil
	}
	if err := setCursor(out.Cursors, cursorLimitsNoted, limits); err != nil {
		return true, err
	}

	nowTime := c.passNow(request.Now)
	days := request.CalendarDays
	if days <= 0 {
		days = defaultCalendarDays
	}
	window := core.TimeSpan{
		Start: core.ToUTCISO(nowTime.Add(-24 * time.Hour)),
		End:   core.ToUTCISO(nowTime.Add(time.Duration(days) * 24 * time.Hour)),
	}
	filter := cmp.Or(request.Calendars, "*")
	events, truncated, warnings, failedCount, totalCals, firstErr := c.collectCalendars(ctx, window, filter, owner.Addresses)
	if endsPass(ctx, firstErr) {
		return true, firstErr
	}
	if totalCals > 0 && failedCount == totalCals && firstErr != nil {
		return true, firstErr
	}
	for i := range events {
		events[i].Change = core.EventNew
	}
	out.Events = events
	if !truncated && len(warnings) == 0 {
		out.CalendarRead = &window
	}
	out.Warnings = append(out.Warnings, warnings...)
	if truncated {
		out.Warnings = append(out.Warnings, c.environment.Translator.T(
			"msg.gmail_connecteur.calendar_truncated",
			core.IntParam("n", int64(len(events))),
		))
	}
	if _, seen := cursor[string](request.Cursors, cursorCalendar); !seen {
		out.InitialSections = append(out.InitialSections, sectionCalendar)
	}
	if err := setCursor(out.Cursors, cursorCalendar, core.ToUTCISO(nowTime)); err != nil {
		return true, err
	}
	return true, nil
}

func (c *Connector) passNow(rawNow string) time.Time {
	if rawNow != "" {
		if parsed, err := core.ParseUTC(rawNow); err == nil {
			return parsed
		}
	}
	return c.environment.Clock.Now()
}

func (c *Connector) collectMails(
	ctx context.Context,
	request core.CollectRequest,
	owner core.SourceAccount,
	out *core.Collection,
) error {
	seen, hasSeen := cursor[[]string](request.Cursors, cursorSeen)
	backlog, _ := cursor[[]string](request.Cursors, cursorBacklog)
	since, _ := cursor[string](request.Cursors, cursorHistory)
	initial := !hasSeen && since == ""
	known := make(map[string]bool, len(seen))
	for _, id := range seen {
		known[id] = true
	}

	pageSize := min(max(cmp.Or(request.MailLimit, defaultMailLimit), 1), maxResultsLimit)
	positionAt, _ := cursor[string](request.Cursors, cursorPositionAt)
	times := passTimes{positionAt: positionAt, backlogSince: positionAt, passAt: core.ToUTCISO(c.passNow(request.Now))}
	if len(backlog) > 0 {
		times.backlogSince, _ = cursor[string](request.Cursors, cursorBacklogSince)
	}
	found, err := c.discoverMails(ctx, owner, since, pageSize, known, initial, times, out)
	if err != nil {
		return err
	}
	queue := queueMails(found.ids, backlog, known)
	cut := min(len(queue), maxCollectPages*pageSize)
	readIDs, retry, err := c.fetchCollectedMails(ctx, queue[:cut], owner.Addresses, out)
	if err != nil {
		return err
	}

	// What this pass did not read is kept for the next one, never forgotten.
	remaining, dropped := capBacklog(queue[cut:], retry)
	if len(dropped) > 0 {
		out.Warnings = append(out.Warnings, c.environment.Translator.T(
			"msg.gmail_connecteur.backlog_dropped",
			core.StringParam("account", owner.Mail),
			core.IntParam("n", int64(len(dropped))),
		))
	}
	if found.cut || len(dropped) > 0 {
		loss := passLoss{queue: queue, listed: len(found.ids), dropped: dropped, cut: found.cut}
		gap, err := c.lossGap(ctx, loss, times)
		if err != nil {
			return err
		}
		out.Gaps = append(out.Gaps, gap)
	}
	if err := setBacklog(out.Cursors, remaining, times.backlogSince); err != nil {
		return err
	}
	if found.next != "" {
		if err := setCursor(out.Cursors, cursorHistory, found.next); err != nil {
			return err
		}
		if err := setCursor(out.Cursors, cursorPositionAt, times.passAt); err != nil {
			return err
		}
	}
	if err := setCursor(out.Cursors, cursorSeen, mergeSeen(readIDs, seen)); err != nil {
		return err
	}
	if initial {
		out.InitialSections = append(out.InitialSections, sectionMails)
	}
	return nil
}

func setBacklog(cursors core.ConnectorCursors, backlog []string, since string) error {
	if len(backlog) == 0 {
		since = ""
	}
	if err := setCursor(cursors, cursorBacklog, backlog); err != nil {
		return err
	}
	return setCursor(cursors, cursorBacklogSince, since)
}

func (c *Connector) listNewMailIDs(
	ctx context.Context,
	top int,
	known map[string]bool,
	initial bool,
) (newIDs []string, truncated bool, err error) {
	seenInPass := map[string]bool{}
	page := ""
	for range maxListPages {
		params := url.Values{
			"maxResults": {strconv.Itoa(top)},
			"q":          {"-in:drafts"},
		}
		if page != "" {
			params.Set("pageToken", page)
		}
		var list struct {
			Messages []struct {
				ID string `json:"id"`
			} `json:"messages"`
			NextPageToken string `json:"nextPageToken"`
		}
		if err := c.api.get(ctx, "/messages?"+params.Encode(), &list); err != nil {
			return nil, false, err
		}
		hitKnown := false
		for _, item := range list.Messages {
			if known[item.ID] {
				hitKnown = true
				continue
			}
			if item.ID != "" && !seenInPass[item.ID] {
				seenInPass[item.ID] = true
				newIDs = append(newIDs, item.ID)
			}
		}
		page = list.NextPageToken
		if initial || page == "" || hitKnown {
			return newIDs, false, nil
		}
	}
	return newIDs, true, nil
}

func (c *Connector) fetchCollectedMails(
	ctx context.Context,
	ids []string,
	ownerAddresses []string,
	out *core.Collection,
) (readIDs, retry []string, err error) {
	readIDs = make([]string, 0, len(ids))
	seenChannels := map[string]bool{}
	for _, id := range ids {
		raw, err := c.readRawMail(ctx, id, "full")
		if err == nil && hasAnyLabel(raw.LabelIDs, discardedLabels...) {
			// Keep discarded items unseen so a sent draft or rescued spam can return on a later pass.
			continue
		}
		var msg core.SourceMessage
		if err == nil {
			msg, err = c.analyzeMessage(ctx, raw, ownerAddresses)
		}
		if err != nil {
			if endsPass(ctx, err) {
				return nil, nil, err
			}
			if !hasStatus(err, http.StatusNotFound) {
				retry = append(retry, id)
				out.Warnings = append(out.Warnings, c.environment.Translator.T(
					"msg.gmail_connecteur.mail_unreadable",
					core.StringParam("id", wire.TruncateRunes(id, 12)),
					core.StringParam("detail", err.Error()),
				))
			}
			continue
		}
		readIDs = append(readIDs, id)
		out.Messages = append(out.Messages, msg)
		if !seenChannels[msg.ChannelRef] {
			seenChannels[msg.ChannelRef] = true
			out.Channels = append(out.Channels, channelFromMessage(msg))
		}
	}
	return readIDs, retry, nil
}

func mergeSeen(readIDs, previous []string) []string {
	merged := make([]string, 0, min(len(readIDs)+len(previous), maxSeenMails))
	added := map[string]bool{}
	for _, list := range [][]string{readIDs, previous} {
		for _, id := range list {
			if id != "" && !added[id] && len(merged) < maxSeenMails {
				added[id] = true
				merged = append(merged, id)
			}
		}
	}
	return merged
}

func emptyCollection() core.Collection {
	return core.Collection{
		Channels:        []core.SourceChannel{},
		Messages:        []core.SourceMessage{},
		Events:          []core.SourceEvent{},
		Reactions:       []core.SourceReactions{},
		ReadStates:      []core.SourceReadState{},
		Cursors:         core.ConnectorCursors{},
		InitialSections: []string{},
		FailedSections:  []string{},
		Warnings:        []string{},
	}
}

func dropNullCursors(cursors core.ConnectorCursors) {
	for name, raw := range cursors {
		if len(raw) == 0 || string(raw) == "null" {
			delete(cursors, name)
		}
	}
}

func endsPass(ctx context.Context, err error) bool {
	if err == nil {
		return false
	}
	var failure *core.ConnectorError
	return ctx.Err() != nil || (errors.As(err, &failure) && failure.Code == core.CodeAuthRequired)
}

func cursor[T any](cursors core.ConnectorCursors, name string) (value T, stored bool) {
	raw := cursors[name]
	if len(raw) == 0 || string(raw) == "null" {
		return value, false
	}
	var read T
	if json.Unmarshal(raw, &read) != nil {
		return value, false
	}
	return read, true
}

func setCursor(cursors core.ConnectorCursors, name string, value any) error {
	encoded, err := json.Marshal(value)
	if err != nil {
		return &core.ConnectorError{Code: core.CodeExternal, Reason: "the cursor “" + name + "” could not be encoded"}
	}
	cursors[name] = encoded
	return nil
}
