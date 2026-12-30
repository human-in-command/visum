package caldav

import (
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

const (
	icalUTCLayout   = "20060102T150405Z"
	icalLocalLayout = "20060102T150405"
	icalDateLayout  = "20060102"
)

type icalBlock struct {
	lines []string
	event bool
}

type eventRewrite struct {
	updates      map[string]string
	drop         []string
	bumpSequence bool
	lineHook     func(line string, prop icalProp) string
}

func splitICalBlocks(rawICS string) []icalBlock {
	var blocks []icalBlock
	var event []string
	depth := 0
	for _, line := range unfoldICal(rawICS) {
		prop, _ := parseICalLine(line)
		if depth == 0 && (prop.Name != "BEGIN" || !strings.EqualFold(prop.Value, "VEVENT")) {
			blocks = append(blocks, icalBlock{lines: []string{line}})
			continue
		}
		event = append(event, line)
		depth += icalDepthChange(prop)
		if depth == 0 {
			blocks = append(blocks, icalBlock{lines: event, event: true})
			event = nil
		}
	}
	if len(event) > 0 {
		blocks = append(blocks, icalBlock{lines: event})
	}
	return blocks
}

func icalDepthChange(prop icalProp) int {
	switch prop.Name {
	case "BEGIN":
		return 1
	case "END":
		return -1
	default:
		return 0
	}
}

func joinICalBlocks(blocks []icalBlock) string {
	var lines []string
	for _, block := range blocks {
		lines = append(lines, block.lines...)
	}
	return strings.Join(lines, "\r\n") + "\r\n"
}

func topLevelProps(block []string) []icalProp {
	var props []icalProp
	depth := 0
	for _, line := range block {
		prop, ok := parseICalLine(line)
		if !ok {
			continue
		}
		change := icalDepthChange(prop)
		depth += change
		if change == 0 && depth == 1 {
			props = append(props, prop)
		}
	}
	return props
}

func topLevelProp(block []string, name string) (icalProp, bool) {
	for _, prop := range topLevelProps(block) {
		if prop.Name == name {
			return prop, true
		}
	}
	return icalProp{}, false
}

func veventMatchesTarget(block []string, targetUID, targetOccID string, loc *time.Location) bool {
	var uid, occID string
	for _, prop := range topLevelProps(block) {
		switch prop.Name {
		case "UID":
			uid = strings.TrimSpace(prop.Value)
		case "RECURRENCE-ID":
			occID = strings.TrimSpace(prop.Value)
			if t, _, err := parseICalTime(prop.Value, prop.Params, loc); err == nil {
				occID = t.UTC().Format(icalUTCLayout)
			}
		}
	}
	return uid == targetUID && occID == targetOccID
}

func findVEvent(blocks []icalBlock, uid, occID string, loc *time.Location) int {
	return slices.IndexFunc(blocks, func(block icalBlock) bool {
		return block.event && veventMatchesTarget(block.lines, uid, occID, loc)
	})
}

func containsEventUID(rawICS, uid string, loc *time.Location) bool {
	return uid != "" && slices.ContainsFunc(parseVEvents(rawICS, loc), func(ev icalVEvent) bool { return ev.UID == uid })
}

func rewriteVEvent(block []string, edit eventRewrite) []string {
	out := make([]string, 0, len(block)+len(edit.updates)+1)
	seen := make(map[string]bool, len(edit.updates))
	depth := 0
	insertAt := -1
	for _, line := range block {
		prop, ok := parseICalLine(line)
		change := icalDepthChange(prop)
		if insertAt < 0 && depth == 1 && change != 0 {
			insertAt = len(out)
		}
		depth += change
		if !ok || change != 0 || depth != 1 {
			out = append(out, line)
			continue
		}
		if slices.Contains(edit.drop, prop.Name) || seen[prop.Name] {
			continue
		}
		out = append(out, rewriteTopLevelProp(line, prop, edit, seen))
	}
	if insertAt < 0 {
		return out
	}
	return slices.Insert(out, insertAt, missingUpdates(edit, seen)...)
}

func rewriteTopLevelProp(line string, prop icalProp, edit eventRewrite, seen map[string]bool) string {
	if prop.Name == "SEQUENCE" && edit.bumpSequence {
		n, _ := strconv.Atoi(strings.TrimSpace(prop.Value))
		seen[prop.Name] = true
		return "SEQUENCE:" + strconv.Itoa(n+1)
	}
	if replacement, handled := edit.updates[prop.Name]; handled {
		seen[prop.Name] = true
		return replacement
	}
	if edit.lineHook != nil {
		return edit.lineHook(line, prop)
	}
	return line
}

func missingUpdates(edit eventRewrite, seen map[string]bool) []string {
	var extra []string
	for _, name := range slices.Sorted(maps.Keys(edit.updates)) {
		if !seen[name] {
			extra = append(extra, edit.updates[name])
		}
	}
	if edit.bumpSequence && !seen["SEQUENCE"] {
		extra = append(extra, "SEQUENCE:1")
	}
	return extra
}

func dtstampLine(now time.Time) string {
	return "DTSTAMP:" + now.UTC().Format(icalUTCLayout)
}

func mutateVCalendarReply(
	rawICS string,
	uid string,
	occID string,
	partstat string,
	ownerAddrs []string,
	now time.Time,
	loc *time.Location,
	tr *core.Translator,
) (string, bool, error) {
	blocks, target := targetVEvent(splitICalBlocks(rawICS), uid, occID, loc)
	if target < 0 {
		return "", false, nil
	}
	answered := false
	blocks[target].lines = rewriteVEvent(blocks[target].lines, eventRewrite{
		updates: map[string]string{"DTSTAMP": dtstampLine(now)},
		lineHook: func(line string, prop icalProp) string {
			if prop.Name != "ATTENDEE" {
				return line
			}
			if mail := parseICalActor(prop).Mail; mail == "" || !slices.Contains(ownerAddrs, mail) {
				return line
			}
			answered = true
			return setAttendeePartstat(line, partstat)
		},
	})
	if !answered {
		return "", false, &core.ConnectorError{Code: core.CodeExternal, Reason: tr.M("msg.caldav.owner_not_invited")}
	}
	return joinICalBlocks(blocks), true, nil
}

func setAttendeePartstat(line, partstat string) string {
	colonIdx := indexOutsideQuotes(line, ':')
	if colonIdx < 0 {
		return line
	}
	left := line[:colonIdx]
	val := line[colonIdx+1:]
	parts := splitOutsideQuotes(left, ';')
	replaced := false
	for i := 1; i < len(parts); i++ {
		k, _, ok := strings.Cut(parts[i], "=")
		if ok && strings.EqualFold(strings.TrimSpace(k), "PARTSTAT") {
			parts[i] = "PARTSTAT=" + partstat
			replaced = true
		}
	}
	if !replaced {
		parts = append(parts, "PARTSTAT="+partstat)
	}
	return strings.Join(parts, ";") + ":" + val
}

func mutateVCalendarModify(
	rawICS string,
	uid string,
	occID string,
	fields core.CalendarFields,
	now time.Time,
	loc *time.Location,
	tr *core.Translator,
) (string, bool, error) {
	blocks, target := targetVEvent(splitICalBlocks(rawICS), uid, occID, loc)
	if target < 0 {
		return "", false, nil
	}
	updates, err := modifiedProps(fields, blocks[target].lines, loc)
	if err != nil {
		return "", false, &core.ConnectorError{Code: core.CodeExternal, Reason: err.Error()}
	}
	if len(updates) == 0 {
		return "", false, &core.ConnectorError{Code: core.CodeExternal, Reason: tr.M("msg.caldav.nothing_to_modify")}
	}
	updates["DTSTAMP"] = dtstampLine(now)
	edit := eventRewrite{updates: updates, bumpSequence: true}
	if _, writesEnd := updates["DTEND"]; writesEnd {
		edit.drop = []string{"DURATION"}
	}
	blocks[target].lines = rewriteVEvent(blocks[target].lines, edit)
	return joinICalBlocks(blocks), true, nil
}

func modifiedProps(fields core.CalendarFields, target []string, loc *time.Location) (map[string]string, error) {
	updates := map[string]string{}
	if s := strings.TrimSpace(textOf(fields.Subject)); s != "" {
		updates["SUMMARY"] = "SUMMARY:" + escapeICalText(s)
	}
	allDay := isSet(fields.AllDay)
	if start, ok := topLevelProp(target, "DTSTART"); ok && fields.AllDay == nil {
		allDay = isICalDate(strings.TrimSpace(start.Value), start.Params)
	}
	for name, value := range map[string]*string{"DTSTART": fields.Start, "DTEND": fields.End} {
		if value == nil {
			continue
		}
		line, err := modifiedTimeLine(name, *value, allDay, target, loc)
		if err != nil {
			return nil, err
		}
		updates[name] = line
	}
	if fields.Body != nil {
		updates["DESCRIPTION"] = "DESCRIPTION:" + escapeICalText(*fields.Body)
	}
	if fields.Location != nil {
		updates["LOCATION"] = "LOCATION:" + escapeICalText(*fields.Location)
	}
	if fields.ShownAs != nil {
		updates["TRANSP"] = "TRANSP:OPAQUE"
		if strings.EqualFold(strings.TrimSpace(*fields.ShownAs), "free") {
			updates["TRANSP"] = "TRANSP:TRANSPARENT"
		}
	}
	if isSet(fields.Private) {
		updates["CLASS"] = "CLASS:PRIVATE"
	}
	return updates, nil
}

func modifiedTimeLine(name, isoUTC string, allDay bool, target []string, loc *time.Location) (string, error) {
	line, err := formatICalDateProp(name, isoUTC, allDay, loc)
	if err != nil || allDay {
		return line, err
	}
	model, ok := topLevelProp(target, name)
	if !ok {
		model, _ = topLevelProp(target, "DTSTART")
	}
	_, known := knownICalLocation(model.Params["TZID"])
	if !known || isICalDate(strings.TrimSpace(model.Value), model.Params) {
		return line, nil
	}
	parsed, err := core.ParseUTC(isoUTC)
	if err != nil {
		return "", err
	}
	return formatTimeLike(name, model, parsed, loc), nil
}
