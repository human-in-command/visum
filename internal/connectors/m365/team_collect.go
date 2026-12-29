package m365

import (
	"context"
	"errors"
	"math"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

const (
	maxTeamPages           = 10
	maxTeamChannelPages    = 10
	maxTeamMessagePages    = 5
	defaultTeamChannelDays = 14
	maxTeamPause           = 24 * time.Hour // a wait out of reason does not hold the sweeps for good
	unknownCount           = "?"
)

// The cursors of the team channels are stored under these names.
const (
	cursorTeams           = "canaux_equipe"               //nolint:misspell // stored name, shared with Python
	cursorTeamsSweptAt    = "canaux_equipe_le"            //nolint:misspell // stored name, shared with Python
	cursorTeamsIncomplete = "canaux_equipe_incomplet"     //nolint:misspell // stored name, shared with Python
	cursorTeamsPause      = "canaux_equipe_pause_jusqu_a" //nolint:misspell // stored name, shared with Python
	cursorTeamsResume     = "canaux_equipe_reprise_depuis"
)

var errThrottled = errors.New("throttled")

type graphTeam struct {
	ID   string `json:"id"`
	Name string `json:"displayName"`
}

type teamSweep struct {
	part
	initial    bool
	start      string
	stored     orderedMap[chatCursor]
	next       orderedMap[chatCursor]
	read       int
	unreadable map[string]bool
}

type teamStop struct {
	channels, teams string
	wait            *float64 // the wait Graph asked for, nil when it gave none
}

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

// What was read is kept.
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

// A null cursor takes the stored one away.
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

func (s *teamSweep) deferred(team graphTeam, channels []graphTeam) int {
	count := 0
	for _, channel := range channels {
		if channel.ID != "" && !s.unreadable[team.ID+"/"+channel.ID] {
			count++
		}
	}
	return count
}

type pagedMessages struct {
	messages []graphChatMessage
	pages    int
	next     string
}
