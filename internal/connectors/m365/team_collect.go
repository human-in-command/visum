// The team channels of a pass (ported from `_collecter_canaux_equipe` of `assistant/connecteurs/m365/connecteur.py`).
// Graph lists them team by team and limits these reads more than the others: a 429 ends the sweep cleanly, the next one
// waits as long as Graph asked, and starts again from the team it stopped at.

package m365

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/connectors/wire"
	"github.com/human-in-command/visum/internal/core"
)

const (
	maxTeamPages           = 10
	maxTeamChannelPages    = 10 // for the channels of one team
	maxTeamMessagePages    = 5  // for the messages of one channel, and for the replies to one message
	defaultTeamChannelDays = 14
	maxTeamPause           = 24 * time.Hour // a wait out of reason does not hold the sweeps for good
	unknownCount           = "?"
)

// The cursors of the team channels, shared with Python.
const (
	cursorTeams           = "canaux_equipe"               //nolint:misspell // stored name, shared with Python
	cursorTeamsSweptAt    = "canaux_equipe_le"            //nolint:misspell // stored name, shared with Python
	cursorTeamsIncomplete = "canaux_equipe_incomplet"     //nolint:misspell // stored name, shared with Python
	cursorTeamsPause      = "canaux_equipe_pause_jusqu_a" //nolint:misspell // stored name, shared with Python
	cursorTeamsResume     = "canaux_equipe_reprise_depuis"
)

// errThrottled stops a channel between two reads, once Graph answered a 429 to this pass.
var errThrottled = errors.New("throttled")

type graphTeam struct {
	ID   string `json:"id"`
	Name string `json:"displayName"`
}

// teamSweep reads the team channels of one pass.
type teamSweep struct {
	part
	initial    bool // the first sweep, or one that never came to its end
	start      string
	stored     orderedMap[chatCursor]
	next       orderedMap[chatCursor]
	read       int
	unreadable map[string]bool // the teams and the channels that are refused or gone
}

// teamStop is where a 429 stopped a sweep: the channels left in the team, the teams not reached, and the wait Graph asked
// for, nil when it gave none.
type teamStop struct {
	channels, teams string
	wait            *float64
}

// collectTeams is the section of the team channels.
func collectTeams(ctx context.Context, p *pass, found *core.Collection) (bool, error) {
	stored, known := cursor[orderedMap[chatCursor]](p.request.Cursors, cursorTeams)
	incomplete, _ := cursor[bool](p.request.Cursors, cursorTeamsIncomplete)
	days := p.request.TeamChannelDays
	if days <= 0 {
		days = defaultTeamChannelDays
	}
	s := &teamSweep{part: part{p, found}, initial: !known || incomplete, stored: stored, next: stored.clone(),
		start: daysBefore(days, p.request.Now), unreadable: map[string]bool{}}
	if s.waits() {
		return s.initial, nil
	}
	resume, _ := cursor[string](p.request.Cursors, cursorTeamsResume)
	if p.graph.throttle.limited() {
		return s.initial, s.giveWay(teamStop{unknownCount, unknownCount, p.graph.throttle.wait()}, resume)
	}
	teams, truncated, err := getPages[graphTeam](ctx, p.graph, "/me/joinedTeams", maxTeamPages, nil)
	if hasStatus(err, http.StatusTooManyRequests) {
		return s.initial, s.giveWay(teamStop{unknownCount, unknownCount, asFailure(err).RetryAfter}, resume)
	}
	if err != nil {
		return false, err
	}
	if truncated {
		s.warn("msg.m365_connecteur.team_channels_truncated", core.IntParam("pages", maxTeamPages)) //nolint:misspell // catalogue key shared with Python
	}
	teams = startingFrom(teams, resume)
	for i, team := range teams {
		if team.ID == "" {
			continue
		}
		stop, err := s.readTeam(ctx, team, len(teams)-i)
		if err != nil {
			return false, err
		}
		if stop != nil {
			s.warnRefused()
			return s.initial, s.giveWay(*stop, team.ID)
		}
	}
	s.warnRefused()
	return s.initial, s.save(p.request.Now, nil, nil, nil)
}

// waits says that this pass leaves the channels alone: Graph asked to wait, or the last sweep is too recent.
func (s *teamSweep) waits() bool {
	if s.request.ForceTeamChannels {
		return false
	}
	now := instant(s.request.Now)
	if until, paused := cursor[string](s.request.Cursors, cursorTeamsPause); paused && now.Before(instant(until)) {
		return true
	}
	swept, known := cursor[string](s.request.Cursors, cursorTeamsSweptAt)
	return known && swept != "" && !s.initial && s.interval() > 0 && now.Sub(instant(swept)) < s.interval()
}

func (s *teamSweep) interval() time.Duration {
	return time.Duration(max(s.request.TeamChannelIntervalMin, 0)) * time.Minute
}

// giveWay ends a sweep on a 429. What was read is kept.
func (s *teamSweep) giveWay(stop teamStop, from string) error {
	s.warn("msg.m365_connecteur.team_channels_throttled_429", core.IntParam("read", int64(s.read)), //nolint:misspell // catalogue key shared with Python
		core.StringParam("remaining", stop.channels), core.StringParam("equipes", stop.teams)) //nolint:misspell // parameter of the catalogue
	pause := s.interval()
	if stop.wait != nil {
		pause = time.Duration(math.Ceil(min(*stop.wait, maxTeamPause.Seconds()))) * time.Second
	}
	var until any
	if pause > 0 {
		until = core.ToUTCISO(instant(s.request.Now).Add(pause))
	}
	return s.save("", until, optional(from), s.initial)
}

// save stores where the sweep stands. A null cursor takes the stored one away.
func (s *teamSweep) save(sweptAt string, pause, resume, incomplete any) error {
	cursors := s.found.Cursors
	errs := []error{setCursor(cursors, cursorTeams, &s.next), setCursor(cursors, cursorTeamsPause, pause),
		setCursor(cursors, cursorTeamsResume, resume), setCursor(cursors, cursorTeamsIncomplete, incomplete)}
	if sweptAt != "" {
		errs = append(errs, setCursor(cursors, cursorTeamsSweptAt, sweptAt))
	}
	return errors.Join(errs...)
}

// startingFrom puts first the team a 429 stopped at: its channels wait since the previous sweep.
func startingFrom(teams []graphTeam, id string) []graphTeam {
	at := slices.IndexFunc(teams, func(team graphTeam) bool { return id != "" && team.ID == id })
	if at < 0 {
		return teams
	}
	return slices.Concat(teams[at:], teams[:at])
}

func (s *teamSweep) warnRefused() {
	if len(s.unreadable) > 0 {
		s.warn("msg.m365_connecteur.team_channels_unreadable_403_404", core.IntParam("n", int64(len(s.unreadable)))) //nolint:misspell // catalogue key shared with Python
	}
}

// readTeam reads the channels of a team. left counts the teams not read yet, this one included.
func (s *teamSweep) readTeam(ctx context.Context, team graphTeam, left int) (*teamStop, error) {
	if s.graph.throttle.limited() {
		return &teamStop{unknownCount, strconv.Itoa(left), nil}, nil
	}
	channels, truncated, err := getPages[graphTeam](ctx, s.graph, "/teams/"+escapeID(team.ID)+"/channels", maxTeamChannelPages, nil)
	switch {
	case endsPass(ctx, err):
		return nil, err
	case hasStatus(err, http.StatusTooManyRequests):
		return &teamStop{unknownCount, strconv.Itoa(left), asFailure(err).RetryAfter}, nil
	case hasStatus(err, http.StatusForbidden, http.StatusNotFound):
		s.unreadable[team.ID] = true
		return nil, nil
	case err != nil:
		s.warnUnreadable("msg.m365_connecteur.team_channels_list_failed", "team", shortRef(team.ID), err) //nolint:misspell // catalogue key shared with Python
		return nil, nil
	}
	if truncated {
		s.warn("msg.m365_connecteur.team_channels_truncated", core.IntParam("pages", maxTeamChannelPages)) //nolint:misspell // catalogue key shared with Python
	}
	for i, channel := range channels {
		if channel.ID == "" {
			continue
		}
		err := errThrottled
		if !s.graph.throttle.limited() {
			err = s.readChannel(ctx, team, channel)
		}
		if errors.Is(err, errThrottled) || hasStatus(err, http.StatusTooManyRequests) {
			stop := &teamStop{channels: strconv.Itoa(s.deferred(team, channels[i:])), teams: strconv.Itoa(left - 1)}
			if failure := asFailure(err); failure != nil {
				stop.wait = failure.RetryAfter
			}
			return stop, nil
		}
		if err != nil {
			return nil, err
		}
	}
	return nil, nil
}

// deferred counts the channels left for the next sweep: one that is refused is not.
func (s *teamSweep) deferred(team graphTeam, channels []graphTeam) int {
	count := 0
	for _, channel := range channels {
		if channel.ID != "" && !s.unreadable[team.ID+"/"+channel.ID] {
			count++
		}
	}
	return count
}

// readChannel gives the new messages of a channel and the new replies to those that moved. It fails only when the sweep
type pagedMessages struct {
	messages []graphChatMessage
	pages    int
	next     string
}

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

// readChannel gives the new messages of a channel, pending remainders from prior capped passes, and replies to those
// that moved. It fails only when the sweep has to stop; other failures warn and keep the pending cursor intact.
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
		// A reply bumps the lastModifiedDateTime of the message it answers: an edit of the root itself is an edit
		// instant past the bound and past what its replies explain, and only then is the root given again.
		if !emitted[root.ID] && editedSince(root) && instant(root.ModifiedAt).After(instant(after)) &&
			instant(root.ModifiedAt).After(instant(newestActivity(run.messages))) {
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

// skipChannel tells why a channel is not read. It gives back the failures that stop the sweep.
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

// readChannelPages reads up to maxPages pages of channel messages or replies whose instant is after a bound, the oldest
// first. On resume, expired skip tokens (400/404/410) are dropped with a warning, and partial progress is returned on
// 429 or server errors.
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

// channelCursor is the last activity of a channel once these messages were read. A channel that is still empty is known
// from now on.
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
