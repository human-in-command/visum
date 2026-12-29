package m365

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"

	"github.com/human-in-command/visum/internal/connectors/wire"
	"github.com/human-in-command/visum/internal/core"
)

type channelReadState struct {
	sweep          *teamSweep
	team, channel  graphTeam
	ref            string
	path, short    string
	seen           chatCursor
	after          string
	found          []core.SourceMessage
	read           []graphChatMessage
	rem            *teamRemainder
	replyBudgets   map[string]int
	handledReplies map[string]bool
	progressMade   bool
}

func (s *teamSweep) readChannel(ctx context.Context, team, channel graphTeam) error {
	ref := team.ID + "/" + channel.ID
	seen, known := s.stored.get(ref)
	after := s.start
	if known {
		after = seen.at
	}
	rem := seen.remainder.clone()
	if rem == nil {
		rem = &teamRemainder{}
	}
	st := &channelReadState{
		sweep: s, team: team, channel: channel, ref: ref,
		path: teamChannelPath(team.ID, channel.ID), short: wire.TruncateRunes(team.ID, 8) + "/" + shortRef(channel.ID),
		seen: seen, after: after, rem: rem, replyBudgets: map[string]int{}, handledReplies: map[string]bool{},
	}
	freshRun, err := st.readFreshRootsAndReplies(ctx)
	if err != nil {
		return s.skipChannel(ctx, ref, st.short, err)
	}
	if freshRun.next == "" && st.rem.Next != "" {
		if err := st.resumeRootRemainder(ctx, maxTeamMessagePages-freshRun.pages); err != nil {
			return st.finishWithThrottleOrError(ctx, err)
		}
	}
	if err := st.resumeReplyRemainders(ctx); err != nil {
		return st.finishWithThrottleOrError(ctx, err)
	}
	st.commit(true)
	s.read++
	return nil
}

func (st *channelReadState) readFreshRootsAndReplies(ctx context.Context) (pagedMessages, error) {
	freshURL := fmt.Sprintf("%s?$top=%d", st.path, maxChatLimit)
	run, err := st.sweep.readChannelPages(ctx, freshURL, st.after, st.short, "", maxTeamMessagePages, false, lastActivity)
	if err != nil {
		return pagedMessages{}, err
	}
	pageFound, pageRead, err := st.readRootsAndReplies(ctx, run.messages, st.after, st.rem)
	if err != nil {
		return pagedMessages{}, err
	}
	st.found, st.read = append(st.found, pageFound...), append(st.read, pageRead...)
	if run.next != "" {
		bound := st.after
		if st.seen.remainder != nil && st.seen.remainder.Next != "" {
			bound = olderBound(st.after, st.seen.remainder.After)
		}
		st.rem.Next, st.rem.After = run.next, bound
	}
	st.progressMade = true
	return run, nil
}

func (st *channelReadState) resumeRootRemainder(ctx context.Context, budget int) error {
	for budget > 0 && st.rem.Next != "" {
		remAfter := st.rem.After
		run, err := st.sweep.readChannelPages(ctx, st.rem.Next, remAfter, st.short, "", 1, true, lastActivity)
		if err != nil {
			return err
		}
		if run.pages == 0 {
			if run.next == "" {
				st.rem.Next, st.rem.After, st.progressMade = "", "", true
			}
			return nil
		}
		pageRem := st.rem.clone()
		if pageRem == nil {
			pageRem = &teamRemainder{}
		}
		pageFound, pageRead, err := st.readRootsAndReplies(ctx, run.messages, remAfter, pageRem)
		if err != nil {
			return err
		}
		st.found, st.read, st.rem = append(st.found, pageFound...), append(st.read, pageRead...), pageRem
		st.rem.Next = run.next
		if run.next == "" {
			st.rem.After = ""
		}
		st.progressMade = true
		budget--
	}
	return nil
}

func (st *channelReadState) readRootsAndReplies(ctx context.Context, roots []graphChatMessage, after string,
	rem *teamRemainder) ([]core.SourceMessage, []graphChatMessage, error) {
	found, read := []core.SourceMessage{}, slices.Clone(roots)
	emitted := map[string]bool{}
	for _, root := range roots {
		if instant(root.CreatedAt).After(instant(after)) && root.written() {
			found = append(found, root.message(st.sweep.owner, st.ref, ""))
			emitted[root.ID] = true
		}
	}
	for _, root := range roots {
		if !root.written() || root.ID == "" {
			continue
		}
		if st.sweep.graph.throttle.limited() {
			return nil, nil, errThrottled
		}
		repliesURL := fmt.Sprintf("%s/%s/replies?$top=%d", st.path, escapeID(root.ID), maxChatLimit)
		run, err := st.sweep.readChannelPages(ctx, repliesURL, after, st.short, root.ID, maxTeamMessagePages, false, lastActivity)
		if hasStatus(err, http.StatusForbidden, http.StatusNotFound) {
			st.sweep.unreadable[st.ref] = true
			continue
		}
		if err != nil {
			return nil, nil, err
		}
		// A reply, or a reaction, moves the lastModifiedDateTime of the message it answers without editing it:
		// only a `lastEditedDateTime` past the bound gives the root again.
		if !emitted[root.ID] && editedSince(root) && instant(root.EditedAt).After(instant(after)) {
			found = append(found, root.message(st.sweep.owner, st.ref, ""))
		}
		st.appendReplies(&found, &read, root.ID, run.messages)
		if run.next != "" {
			bound := after
			if prev, ok := rem.Replies[root.ID]; ok {
				bound = olderBound(after, prev.After)
			}
			rem.setReply(root.ID, replyRemainder{Next: run.next, After: bound})
			st.handledReplies[root.ID] = true
		} else if _, hasRem := rem.Replies[root.ID]; hasRem {
			st.replyBudgets[root.ID] = maxTeamMessagePages - run.pages
		}
	}
	return found, read, nil
}

func (st *channelReadState) appendReplies(found *[]core.SourceMessage, read *[]graphChatMessage, rootID string,
	replies []graphChatMessage) {
	*read = append(*read, replies...)
	for _, reply := range replies {
		if reply.written() {
			*found = append(*found, reply.message(st.sweep.owner, st.ref, rootID))
		}
	}
}

func (st *channelReadState) resumeReplyRemainders(ctx context.Context) error {
	for _, rootID := range slices.Sorted(maps.Keys(st.rem.Replies)) {
		if st.handledReplies[rootID] {
			continue
		}
		budget := maxTeamMessagePages
		if remaining, ok := st.replyBudgets[rootID]; ok {
			budget = remaining
		}
		if budget <= 0 {
			continue
		}
		rRem := st.rem.Replies[rootID]
		run, err := st.sweep.readChannelPages(ctx, rRem.Next, rRem.After, st.short, rootID, budget, true, lastActivity)
		if len(run.messages) > 0 {
			st.appendReplies(&st.found, &st.read, rootID, run.messages)
			st.progressMade = true
		}
		if err != nil {
			if stop, handledErr := st.handleReplyRemainderError(ctx, rootID, rRem, run.next, err); stop {
				return handledErr
			}
			continue
		}
		if run.next == "" {
			delete(st.rem.Replies, rootID)
			st.progressMade = true
		} else if run.next != rRem.Next {
			st.rem.setReply(rootID, replyRemainder{Next: run.next, After: rRem.After})
			st.progressMade = true
		}
	}
	return nil
}

func (st *channelReadState) handleReplyRemainderError(ctx context.Context, rootID string, rRem replyRemainder,
	nextLink string, err error) (bool, error) {
	if errors.Is(err, errThrottled) || hasStatus(err, http.StatusTooManyRequests) {
		if nextLink != "" && nextLink != rRem.Next {
			st.rem.setReply(rootID, replyRemainder{Next: nextLink, After: rRem.After})
			st.progressMade = true
		}
		return true, err
	}
	if endsPass(ctx, err) {
		return true, err
	}
	if hasStatus(err, http.StatusForbidden) {
		st.sweep.unreadable[st.ref] = true
	} else {
		st.sweep.warnUnreadable("msg.m365_connecteur.team_channel_reread_failed", "channel", st.short, err) //nolint:misspell // catalogue key shared with Python
	}
	return false, nil
}

func (st *channelReadState) finishWithThrottleOrError(ctx context.Context, err error) error {
	if endsPass(ctx, err) {
		return err
	}
	if st.progressMade {
		st.commit(false)
	}
	if errors.Is(err, errThrottled) || hasStatus(err, http.StatusTooManyRequests) {
		return err
	}
	return st.sweep.skipChannel(ctx, st.ref, st.short, err)
}

func (st *channelReadState) commit(emitChannel bool) {
	st.sweep.found.Messages = append(st.sweep.found.Messages, st.found...)
	if emitChannel || len(st.found) > 0 {
		st.sweep.found.Channels = append(st.sweep.found.Channels, core.SourceChannel{
			Ref: st.ref, Type: core.ChannelTypeTeam, Title: channelTitle(st.team, st.channel), Members: []core.SourcePerson{},
		})
	}
	nextCursor := channelCursor(st.seen, st.read, st.sweep.request.Now)
	nextCursor.remainder = st.rem.normalized()
	st.sweep.next.set(st.ref, nextCursor)
}

func (s *teamSweep) skipChannel(ctx context.Context, ref, short string, err error) error {
	switch {
	case endsPass(ctx, err), errors.Is(err, errThrottled), hasStatus(err, http.StatusTooManyRequests):
		return err
	case hasStatus(err, http.StatusForbidden, http.StatusNotFound):
		s.unreadable[ref] = true
	default:
		s.warnUnreadable("msg.m365_connecteur.team_channel_reread_failed", "channel", short, err) //nolint:misspell // catalogue key shared with Python
	}
	return nil
}

func (s *teamSweep) readChannelPages(ctx context.Context, startURL, after, short, messageID string, maxPages int,
	isResume bool, at func(graphChatMessage) string) (pagedMessages, error) {
	if maxPages <= 0 {
		if isResume {
			return pagedMessages{next: startURL}, nil
		}
		return pagedMessages{}, nil
	}
	currentURL, messages, pages := startURL, []graphChatMessage{}, 0
	for pages < maxPages {
		if s.graph.throttle.limited() {
			return pagedMessages{messages: since(messages, after, at), pages: pages, next: currentURL}, errThrottled
		}
		page, next, err := getPage[graphChatMessage](ctx, s.graph, currentURL, nil)
		if err != nil {
			return s.handleChannelPageError(ctx, currentURL, after, short, messageID, isResume, pages, messages, at, err)
		}
		pages++
		messages = append(messages, page...)
		if next == "" || len(page) < maxChatLimit || (!isResume && after == "") ||
			(after != "" && len(page) > 0 && !instant(at(page[len(page)-1])).After(instant(after))) {
			return pagedMessages{messages: since(messages, after, at), pages: pages}, nil
		}
		currentURL = next
		if pages >= maxPages {
			if !isResume {
				s.warnTooMany(short, messageID, len(messages))
			}
			return pagedMessages{messages: since(messages, after, at), pages: pages, next: currentURL}, nil
		}
	}
	return pagedMessages{messages: since(messages, after, at), pages: pages, next: currentURL}, nil
}

func (s *teamSweep) handleChannelPageError(ctx context.Context, currentURL, after, short, messageID string,
	isResume bool, pages int, messages []graphChatMessage, at func(graphChatMessage) string, err error) (pagedMessages, error) {
	kept := pagedMessages{messages: since(messages, after, at), pages: pages, next: currentURL}
	switch {
	case endsPass(ctx, err):
		return pagedMessages{}, err
	case hasStatus(err, http.StatusTooManyRequests):
		return kept, err
	case isResume && hasStatus(err, http.StatusBadRequest, http.StatusNotFound, http.StatusGone):
		s.warnExpiredRemainder(short, messageID, err)
		kept.next = ""
		return kept, nil
	case isServerError(err) && (pages > 0 || isResume):
		s.warn("msg.m365_connecteur.team_channel_page_unreadable", core.StringParam("channel", short), //nolint:misspell // catalogue key shared with Python
			core.IntParam("page", int64(pages+1)), core.StringParam("error", err.Error()), core.IntParam("n", int64(len(messages))))
		return kept, nil
	case pages == 0 || !isResume:
		return pagedMessages{}, err
	default:
		return kept, err
	}
}

func (s *teamSweep) warnExpiredRemainder(channel, messageID string, err error) {
	key, fallback := "msg.m365_connecteur.team_channel_remainder_dropped", "team channel {channel}: pending remainder link expired and dropped ({error})"
	params := []core.Param{core.StringParam("channel", channel), core.StringParam("error", err.Error())}
	if messageID != "" {
		key = "msg.m365_connecteur.team_channel_replies_remainder_dropped" //nolint:misspell // catalogue key shared with Python
		fallback = "team channel {channel} (message {message}): pending reply remainder link expired and dropped ({error})"
		params = append(params, core.StringParam("message", shortRef(messageID)))
	}
	s.found.Warnings = append(s.found.Warnings, s.environment.Translator.TOr(key, fallback, params...))
}

func (s *teamSweep) warnTooMany(channel, messageID string, count int) {
	if messageID != "" {
		s.warn("msg.m365_connecteur.team_channel_replies_too_many", core.StringParam("channel", channel), //nolint:misspell // catalogue key shared with Python
			core.StringParam("message", shortRef(messageID)), core.IntParam("n", int64(count)))
		return
	}
	s.warn("msg.m365_connecteur.team_channel_too_many", core.StringParam("channel", channel), //nolint:misspell // catalogue key shared with Python
		core.IntParam("n", int64(count)))
}

func channelTitle(team, channel graphTeam) string {
	names := slices.DeleteFunc([]string{strings.TrimSpace(team.Name), strings.TrimSpace(channel.Name)},
		func(name string) bool { return name == "" })
	return strings.Join(names, " / ")
}

func channelCursor(seen chatCursor, read []graphChatMessage, now string) chatCursor {
	best := chatCursor{at: seen.at, id: seen.id}
	for _, message := range read {
		at := lastActivity(message)
		if at == "" {
			continue
		}
		newer := instant(at).Compare(instant(best.at))
		if newer > 0 || newer == 0 && message.ID != "" && message.ReplyToID != "" {
			best = chatCursor{at: at, id: message.ID}
		}
	}
	if best.at == "" {
		return chatCursor{at: now}
	}
	return best
}
