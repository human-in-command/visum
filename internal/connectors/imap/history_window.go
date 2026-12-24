package imap

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

var _ core.ConnectorHistoryWindow = (*Adapter)(nil)

// RFC 3501 compares SINCE and BEFORE ignoring the time zone: a mail can fall a day off its UTC day.
const windowDayMargin = 1

// imapDayLayout is an IMAP date (RFC 3501 date-text): its day of the month is not padded.
const imapDayLayout = "2-Jan-2006"

// internalDateLayout is an IMAP INTERNALDATE: its day of the month may be space-padded.
const internalDateLayout = "_2-Jan-2006 15:04:05 -0700"

func windowBounds(fromISO, toISO string) (time.Time, time.Time, error) {
	from, errFrom := core.ParseUTC(fromISO)
	to, errTo := core.ParseUTC(toISO)
	if errFrom != nil || errTo != nil || to.Before(from) {
		return time.Time{}, time.Time{}, &core.ConnectorError{Code: core.CodeExternal, Reason: "invalid history window"}
	}
	return from.UTC(), to.UTC(), nil
}

func windowSearchArgs(from, to time.Time) []imapArg {
	since := from.UTC().AddDate(0, 0, -windowDayMargin)
	before := to.UTC().AddDate(0, 0, 1+windowDayMargin)
	return []imapArg{
		rawArg("SINCE"), rawArg(since.Format(imapDayLayout)),
		rawArg("BEFORE"), rawArg(before.Format(imapDayLayout)),
	}
}

func parseWindowCursor(suite string) (int, error) {
	if suite == "" {
		return 0, nil
	}
	uid, err := strconv.Atoi(suite)
	if !isDigits(suite) || err != nil || uid <= 0 {
		return 0, &core.ConnectorError{Code: core.CodeExternal, Reason: "invalid history window cursor"}
	}
	return uid, nil
}

func windowPage(uids []int, cursor, size int) (page []int, next string, done bool) {
	var older []int
	for _, uid := range uids {
		if cursor == 0 || uid < cursor {
			older = append(older, uid)
		}
	}
	slices.Sort(older)
	slices.Reverse(older)
	if len(older) <= size {
		return older, "", true
	}
	page = older[:size]
	return page, strconv.Itoa(page[size-1]), false
}

// A mail neither date reads is kept: a gap is never reported filled on a guess.
func messageInWindow(internal, received string, from, to time.Time) bool {
	at, err := time.Parse(internalDateLayout, internal)
	if err != nil {
		at, err = core.ParseUTC(received)
		if err != nil {
			return true
		}
	}
	at = at.UTC()
	return !at.Before(from) && !at.After(to)
}

// The search is by day: a neighbour outside the window is not this gap's.
func unreadableInWindow(folder, internal string, from, to time.Time) (core.CollectionGap, bool) {
	gap := core.CollectionGap{Channel: folder, Reason: core.GapUnreadableMessage}
	at, err := time.Parse(internalDateLayout, internal)
	if err != nil {
		return gap, true
	}
	if !messageInWindow(internal, "", from, to) {
		return core.CollectionGap{}, false
	}
	gap.From = core.ToUTCISO(at)
	gap.To = gap.From
	return gap, true
}

func internalDateOf(text string) string {
	const key = `INTERNALDATE "`
	idx := strings.Index(strings.ToUpper(text), key)
	if idx < 0 {
		return ""
	}
	rest := text[idx+len(key):]
	end := strings.IndexByte(rest, '"')
	if end < 0 {
		return ""
	}
	return rest[:end]
}

// BODY.PEEK: no \Seen flag is set.
func windowFetchArgs(uid int) []imapArg {
	return []imapArg{rawArg("UID"), rawArg("FETCH"), rawArg(strconv.Itoa(uid)), rawArg("(FLAGS INTERNALDATE BODY.PEEK[])")}
}

func (c *imapClient) uidFetchPeek(ctx context.Context, uid int) (fetchedMail, error) {
	return fetchBounded(c.exchange(ctx), strconv.Itoa(uid), windowFetchArgs(uid))
}

// A folder that cannot be opened is an error, never an empty window: the gap would be taken for filled.
func (a *Adapter) PageHistoryWindow(ctx context.Context, folder, fromISO, toISO, suite string) (core.HistoryMailPage, error) {
	from, to, err := windowBounds(fromISO, toISO)
	if err != nil {
		return core.HistoryMailPage{}, err
	}
	cursor, err := parseWindowCursor(suite)
	if err != nil {
		return core.HistoryMailPage{}, err
	}
	cli, err := openIMAP(ctx, a.cfg, a.opts, a.tr)
	if err != nil {
		return core.HistoryMailPage{}, err
	}
	defer cli.logout(ctx)

	version, err := cli.examine(ctx, folder)
	if err != nil {
		if errors.Is(err, errFolderInaccessible) {
			return core.HistoryMailPage{}, &core.ConnectorError{
				Code:   core.CodeExternal,
				Reason: a.tr.T("msg.imap_connecteur.folder_inaccessible", core.StringParam("folder", folder)), //nolint:misspell // catalogue key shared with Python
			}
		}
		return core.HistoryMailPage{}, err
	}
	uids, err := cli.uidSearch(ctx, windowSearchArgs(from, to)...)
	if err != nil {
		return core.HistoryMailPage{}, err
	}
	page, next, done := windowPage(uids, cursor, defaultMailTop(0))
	prefix := VersionedFolder(folder, version)
	out := core.HistoryMailPage{Messages: []core.SourceMessage{}, Channels: []core.SourceChannel{}, Next: next, Done: done}
	seen := map[string]bool{}
	setAside := func(ref, internal string) {
		if gap, within := unreadableInWindow(folder, internal, from, to); within {
			out.Unreadable = append(out.Unreadable, ref)
			out.SetAside = append(out.SetAside, gap)
		}
	}
	for _, uid := range page {
		ref := prefix + ":" + strconv.Itoa(uid)
		mail, fetchErr := cli.uidFetchPeek(ctx, uid)
		if errors.Is(fetchErr, errUIDStale) {
			continue
		}
		if errors.Is(fetchErr, errMailUnreadable) || errors.Is(fetchErr, errFetchRefused) {
			setAside(ref, mail.internal)
			continue
		}
		if fetchErr != nil {
			return core.HistoryMailPage{}, fetchErr
		}
		msg, parseErr := a.parseFetched(ref, mail)
		if parseErr != nil {
			setAside(ref, mail.internal)
			continue
		}
		if !messageInWindow(mail.internal, msg.ReceivedAt, from, to) {
			continue
		}
		out.Messages = append(out.Messages, msg)
		if !seen[msg.ChannelRef] {
			seen[msg.ChannelRef] = true
			out.Channels = append(out.Channels, buildMailChannel(msg))
		}
	}
	return out, nil
}
