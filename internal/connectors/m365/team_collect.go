// The team channels of a pass (ported from `_collecter_canaux_equipe` of `assistant/connecteurs/m365/connecteur.py`).
// Graph lists them team by team and limits these reads more than the others: a 429 ends the sweep cleanly, the next one
// waits as long as Graph asked, and starts again from the team it stopped at.

package m365

import (
	"context"
	"errors"
	"fmt"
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
// has to stop: any other failure is told, and leaves the cursor of the channel where it was.
func (s *teamSweep) readChannel(ctx context.Context, team, channel graphTeam) error {
	ref := team.ID + "/" + channel.ID
	seen, known := s.stored.get(ref)
	after := s.start
	if known {
		after = seen.at
	}
	path, short := teamChannelPath(team.ID, channel.ID), wire.TruncateRunes(team.ID, 8)+"/"+shortRef(channel.ID)
	roots, err := s.channelMessages(ctx, path, after, short, "", lastActivity)
	if err != nil {
		return s.skipChannel(ctx, ref, short, err)
	}
	found, read := []core.SourceMessage{}, slices.Clone(roots)
	for _, root := range roots {
		if instant(root.CreatedAt).After(instant(after)) && root.written() {
			found = append(found, root.message(s.owner, ref, ""))
		}
	}
	for _, root := range roots {
		if !root.written() || root.ID == "" {
			continue
		}
		if s.graph.throttle.limited() {
			return errThrottled
		}
		replies, err := s.channelMessages(ctx, path+"/"+escapeID(root.ID)+"/replies", after, short, root.ID, createdAt)
		if hasStatus(err, http.StatusForbidden, http.StatusNotFound) {
			s.unreadable[ref] = true
			continue
		}
		if err != nil {
			return s.skipChannel(ctx, ref, short, err)
		}
		read = append(read, replies...)
		for _, reply := range replies {
			if reply.written() {
				found = append(found, reply.message(s.owner, ref, root.ID))
			}
		}
	}
	s.found.Messages = append(s.found.Messages, found...)
	s.found.Channels = append(s.found.Channels, core.SourceChannel{Ref: ref, Type: core.ChannelTypeTeam,
		Title: channelTitle(team, channel), Members: []core.SourcePerson{}})
	s.next.set(ref, channelCursor(seen, read, s.request.Now))
	s.read++
	return nil
}

// skipChannel tells why a channel is not read. It gives back the failures that stop the sweep.
func (s *teamSweep) skipChannel(ctx context.Context, ref, short string, err error) error {
	switch {
	case endsPass(ctx, err), hasStatus(err, http.StatusTooManyRequests):
		return err
	case hasStatus(err, http.StatusForbidden, http.StatusNotFound):
		s.unreadable[ref] = true
	default:
		s.warnUnreadable("msg.m365_connecteur.team_channel_reread_failed", "channel", short, err) //nolint:misspell // catalogue key shared with Python
	}
	return nil
}

// channelMessages reads the messages of a channel, or the replies to one, whose instant is after a bound, the oldest
// first. It stops on a 429, warns when hitting maxTeamMessagePages with older items unread, and ends on what it has
// when a later page meets a server error.
func (s *teamSweep) channelMessages(ctx context.Context, path, after, short, messageID string,
	at func(graphChatMessage) string) ([]graphChatMessage, error) {
	page, next, err := getPage[graphChatMessage](ctx, s.graph, fmt.Sprintf("%s?$top=%d", path, maxChatLimit), nil)
	if err != nil {
		return nil, err
	}
	messages := page
	for pages := 1; after != "" && next != "" && len(page) >= maxChatLimit && !s.graph.throttle.limited(); pages++ {
		if !instant(at(page[len(page)-1])).After(instant(after)) {
			break
		}
		if pages >= maxTeamMessagePages {
			s.warnTooMany(short, messageID, len(messages))
			break
		}
		page, next, err = getPage[graphChatMessage](ctx, s.graph, next, nil)
		if endsPass(ctx, err) || err != nil && !isServerError(err) {
			return nil, err
		}
		if err != nil {
			s.warn("msg.m365_connecteur.team_channel_page_unreadable", core.StringParam("channel", short), //nolint:misspell // catalogue key shared with Python
				core.IntParam("page", int64(pages+1)), core.StringParam("error", err.Error()), core.IntParam("n", int64(len(messages))))
			break
		}
		messages = append(messages, page...)
	}
	return since(messages, after, at), nil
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

// lastActivity is the last time a message moved: a reply moves the message it answers.
func lastActivity(message graphChatMessage) string {
	return latest(message.CreatedAt, message.ModifiedAt)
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
