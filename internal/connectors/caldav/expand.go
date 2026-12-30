package caldav

import (
	"maps"
	"slices"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

type eventExpansion struct {
	cal         caldavCalendar
	ownerAddrs  []string
	windowStart time.Time
	windowEnd   time.Time
	overrides   map[string]icalVEvent
	consumed    map[string]bool
	events      []core.SourceEvent
	warnings    []string
}

func parseICalToSourceEvents(
	rawICS string,
	cal caldavCalendar,
	ownerAddrs []string,
	loc *time.Location,
	windowStart, windowEnd time.Time,
) ([]core.SourceEvent, []string, error) {
	x := &eventExpansion{
		cal:         cal,
		ownerAddrs:  ownerAddrs,
		windowStart: windowStart,
		windowEnd:   windowEnd,
		overrides:   make(map[string]icalVEvent),
		consumed:    make(map[string]bool),
	}
	var masters []icalVEvent
	for _, ve := range parseVEvents(rawICS, loc) {
		if ve.Start.IsZero() {
			continue
		}
		for _, tzid := range ve.UnknownZones {
			x.warn("caldav: unknown timezone " + tzid + " on event " + ve.UID)
		}
		if ve.RecurrenceID != nil {
			x.overrides[overrideKey(ve.UID, *ve.RecurrenceID)] = ve
			continue
		}
		masters = append(masters, ve)
	}
	if err := x.emitMasterEvents(masters); err != nil {
		return nil, nil, err
	}
	if err := x.emitRemainingOverrides(masters); err != nil {
		return nil, nil, err
	}
	return x.events, x.warnings, nil
}

func overrideKey(uid string, recurrenceID time.Time) string {
	return uid + "|" + core.ToUTCISO(recurrenceID)
}

func (x *eventExpansion) warn(text string) {
	if !slices.Contains(x.warnings, text) {
		x.warnings = append(x.warnings, text)
	}
}

func (x *eventExpansion) emit(ve icalVEvent, isOccurrence bool, occStart time.Time) error {
	event, err := buildSourceEvent(ve, x.cal, x.ownerAddrs, isOccurrence, occStart)
	if err != nil {
		return err
	}
	x.events = append(x.events, event)
	return nil
}

func (x *eventExpansion) visible(ve icalVEvent) bool {
	return inWindow(ve.Start, ve.End, x.windowStart, x.windowEnd)
}

func (x *eventExpansion) emitMasterEvents(masters []icalVEvent) error {
	for _, master := range masters {
		rule := parseRRule(master.RRule)
		if master.RRule != "" && rule.supported {
			if err := x.expandMaster(master, rule); err != nil {
				return err
			}
			continue
		}
		if master.RRule != "" {
			x.warn("caldav: unsupported recurrence rule on event " + master.UID)
		}
		if _, overridden := x.overrides[overrideKey(master.UID, master.Start)]; overridden || !x.visible(master) {
			continue
		}
		if err := x.emit(master, false, time.Time{}); err != nil {
			return err
		}
	}
	return nil
}

func (x *eventExpansion) expandMaster(master icalVEvent, rule parsedRRule) error {
	excluded := excludedOccurrences(master)
	dur := master.End.Sub(master.Start)
	candidates, truncated := generateOccurrences(master.StartLocal, rule, dur, x.windowStart, x.windowEnd)
	emitted := 0
	for _, occStart := range candidates {
		if excluded(occStart) {
			continue
		}
		ve := master
		ve.Start = occStart
		ve.End = occStart.Add(dur)
		key := overrideKey(master.UID, occStart)
		override, overridden := x.overrides[key]
		if overridden {
			ve = override
		}
		if !x.visible(ve) {
			continue
		}
		if emitted >= maxRecurrenceCount {
			truncated = true
			break
		}
		if err := x.emit(ve, true, occStart); err != nil {
			return err
		}
		x.consumed[key] = overridden
		emitted++
	}
	if truncated {
		x.warn("caldav: truncated recurrence expansion on event " + master.UID)
	}
	return nil
}

func (x *eventExpansion) emitRemainingOverrides(masters []icalVEvent) error {
	for _, key := range slices.Sorted(maps.Keys(x.overrides)) {
		override := x.overrides[key]
		cancelledByMaster := slices.ContainsFunc(masters, func(master icalVEvent) bool {
			return master.UID == override.UID && excludedOccurrences(master)(*override.RecurrenceID)
		})
		if x.consumed[key] || cancelledByMaster || !x.visible(override) {
			continue
		}
		if err := x.emit(override, true, *override.RecurrenceID); err != nil {
			return err
		}
	}
	return nil
}
