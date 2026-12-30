package caldav

import (
	"slices"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

type occurrenceRemoval int

const (
	removeNotFound occurrenceRemoval = iota
	removeWholeResource
	removeByExdate
	removeUnsupported
)

func excludedOccurrences(master icalVEvent) func(time.Time) bool {
	excluded := make(map[string]bool, len(master.ExDates))
	for _, ex := range master.ExDates {
		excluded[core.ToUTCISO(ex)] = true
		if master.AllDay {
			excluded[ex.UTC().Format("2006-01-02")] = true
		}
	}
	return func(start time.Time) bool {
		return excluded[core.ToUTCISO(start)] || (master.AllDay && excluded[start.UTC().Format("2006-01-02")])
	}
}

func parseVEventBlock(block []string, loc *time.Location) icalVEvent {
	events := parseVEvents(strings.Join(block, "\r\n"), loc)
	if len(events) == 0 {
		return icalVEvent{}
	}
	return events[0]
}

func findOccurrence(master icalVEvent, occID string) (time.Time, bool) {
	occStart, err := time.Parse(icalUTCLayout, occID)
	rule := parseRRule(master.RRule)
	if err != nil || master.Start.IsZero() || !rule.supported || excludedOccurrences(master)(occStart) {
		return occStart, false
	}
	candidates, _ := generateOccurrences(master.StartLocal, rule, 0, occStart, occStart)
	return occStart, slices.ContainsFunc(candidates, occStart.Equal)
}

func readOccurrence(
	rawICS string,
	cal caldavCalendar,
	ownerAddrs []string,
	loc *time.Location,
	uid, occID string,
) ([]core.SourceEvent, error) {
	target, err := time.Parse(icalUTCLayout, occID)
	if err != nil {
		return nil, err
	}
	var master, found icalVEvent
	for _, ve := range parseVEvents(rawICS, loc) {
		switch {
		case ve.UID != uid || ve.Start.IsZero():
		case ve.RecurrenceID == nil:
			master = ve
		case ve.RecurrenceID.Equal(target):
			found = ve
		}
	}
	if excludedOccurrences(master)(target) {
		return nil, nil
	}
	if found.Start.IsZero() {
		if _, ok := findOccurrence(master, occID); !ok {
			return nil, nil
		}
		found = master
		found.Start = target
		found.End = target.Add(master.End.Sub(master.Start))
	}
	event, err := buildSourceEvent(found, cal, ownerAddrs, true, target)
	if err != nil {
		return nil, err
	}
	return []core.SourceEvent{event}, nil
}

func formatTimeLike(name string, model icalProp, t time.Time, loc *time.Location) string {
	value := strings.TrimSpace(model.Value)
	tzid := strings.TrimSpace(model.Params["TZID"])
	switch {
	case isICalDate(value, model.Params):
		return name + ";VALUE=DATE:" + core.ToLocal(t, loc).Format(icalDateLayout)
	case strings.HasSuffix(strings.ToUpper(value), "Z"):
		return name + ":" + t.UTC().Format(icalUTCLayout)
	case tzid == "":
		return name + ":" + core.ToLocal(t, loc).Format(icalLocalLayout)
	}
	local := t.In(resolveICalLocation(tzid, loc)).Format(icalLocalLayout)
	if strings.ContainsAny(tzid, ":;,") {
		tzid = `"` + tzid + `"`
	}
	return name + ";TZID=" + tzid + ":" + local
}

func targetVEvent(blocks []icalBlock, uid, occID string, loc *time.Location) ([]icalBlock, int) {
	target := findVEvent(blocks, uid, occID, loc)
	if target >= 0 || occID == "" {
		return blocks, target
	}
	master := findVEvent(blocks, uid, "", loc)
	if master < 0 {
		return blocks, -1
	}
	override, ok := newOccurrenceOverride(blocks[master].lines, occID, loc)
	if !ok {
		return blocks, -1
	}
	return slices.Insert(blocks, master+1, icalBlock{lines: override, event: true}), master + 1
}

func newOccurrenceOverride(master []string, occID string, loc *time.Location) ([]string, bool) {
	ev := parseVEventBlock(master, loc)
	occStart, ok := findOccurrence(ev, occID)
	if !ok {
		return nil, false
	}
	start, _ := topLevelProp(master, "DTSTART")
	updates := map[string]string{
		"DTSTART":       formatTimeLike("DTSTART", start, occStart, loc),
		"RECURRENCE-ID": formatTimeLike("RECURRENCE-ID", start, occStart, loc),
	}
	if end, hasEnd := topLevelProp(master, "DTEND"); hasEnd {
		updates["DTEND"] = formatTimeLike("DTEND", end, occurrenceEnd(ev, occStart, loc), loc)
	}
	return rewriteVEvent(master, eventRewrite{
		updates: updates,
		drop:    []string{"RRULE", "RDATE", "EXDATE", "EXRULE"},
	}), true
}

func occurrenceEnd(master icalVEvent, occStart time.Time, loc *time.Location) time.Time {
	length := master.End.Sub(master.Start)
	if !master.AllDay {
		return occStart.Add(length)
	}
	days := int((length + 12*time.Hour) / (24 * time.Hour))
	return core.ToLocal(occStart, loc).AddDate(0, 0, days)
}

func removeOccurrence(
	rawICS string,
	uid string,
	occID string,
	now time.Time,
	loc *time.Location,
) (occurrenceRemoval, string) {
	blocks := splitICalBlocks(rawICS)
	override := findVEvent(blocks, uid, occID, loc)
	master := findVEvent(blocks, uid, "", loc)
	if master < 0 {
		return removeDetachedOverride(blocks, override), ""
	}
	ev := parseVEventBlock(blocks[master].lines, loc)
	occStart, expected := findOccurrence(ev, occID)
	if override < 0 && !expected {
		return removeNotFound, ""
	}
	start, _ := topLevelProp(blocks[master].lines, "DTSTART")
	lines := rewriteVEvent(blocks[master].lines, eventRewrite{updates: map[string]string{"DTSTAMP": dtstampLine(now)}})
	if !excludedOccurrences(ev)(occStart) {
		lines = insertTopLevelLine(lines, formatTimeLike("EXDATE", start, occStart, loc))
	}
	blocks[master].lines = lines
	blocks = slices.DeleteFunc(blocks, func(block icalBlock) bool {
		return block.event && veventMatchesTarget(block.lines, uid, occID, loc)
	})
	return removeByExdate, joinICalBlocks(blocks)
}

func removeDetachedOverride(blocks []icalBlock, override int) occurrenceRemoval {
	if override < 0 {
		return removeNotFound
	}
	for i, block := range blocks {
		if block.event && i != override {
			return removeUnsupported
		}
	}
	return removeWholeResource
}

func insertTopLevelLine(block []string, line string) []string {
	for i, current := range block[1:] {
		prop, _ := parseICalLine(current)
		if icalDepthChange(prop) != 0 {
			return slices.Insert(block, i+1, line)
		}
	}
	return block
}
