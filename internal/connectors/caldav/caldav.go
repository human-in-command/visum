// CalDAV (RFC 4791) calendar connector: identity, capabilities, registration, and ports.
package caldav

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/core"
)

const (
	maxAnswerBytes     = 16 << 20
	maxRecurrenceCount = 500
	maxRecurrenceSteps = 5000
)

type Connector struct {
	env      connectors.Environment
	settings settings
	http     *connectors.Client
	tr       *core.Translator

	calMu     sync.Mutex
	calendars []caldavCalendar
}

var (
	_ core.ConnectorRead          = (*Connector)(nil)
	_ core.ConnectorWrite         = (*Connector)(nil)
	_ core.ConnectorSendMode      = (*Connector)(nil)
	_ core.ConnectorCalendarRead  = (*Connector)(nil)
	_ core.ConnectorCalendarWrite = (*Connector)(nil)
)

func (*Connector) String() string { return "caldav.Connector(source=" + Name + ")" }

func (c *Connector) GoString() string { return c.String() }

func (c *Connector) Format(state fmt.State, _ rune) { _, _ = io.WriteString(state, c.String()) }

func (c *Connector) MarshalText() ([]byte, error) { return []byte(c.String()), nil }

func Register(registry *connectors.Registry, tr *core.Translator) error {
	return registry.RegisterWithCapabilities(Name, Open, (&Connector{}).Capabilities(), tr)
}

func Open(env connectors.Environment) (core.ConnectorRead, error) {
	loaded, err := loadSettings(env)
	if err != nil {
		return nil, err
	}
	client, err := env.NewClient(connectors.ClientOptions{
		MaxBytes: maxAnswerBytes,
		Retry:    connectors.DefaultReadRetry(),
	})
	if err != nil {
		return nil, &core.ConnectorError{
			Code:   core.CodeExternal,
			Reason: "connector “" + Name + "”: " + err.Error(),
		}
	}
	return &Connector{
		env:      env,
		settings: loaded,
		http:     client,
		tr:       env.Translator,
	}, nil
}

func (*Connector) Capabilities() core.ConnectorCapabilities {
	return core.ConnectorCapabilities{
		Source:            Name,
		Label:             Label,
		CanRead:           true,
		CanWrite:          true,
		CanSend:           true,
		SupportsPreflight: true,
		CalendarFilter:    true,
		RefPrefix:         RefPrefix,
	}
}

func (c *Connector) Rights(_ context.Context) (core.ConnectorRights, error) {
	loaded, err := loadSettings(c.env)
	if err != nil {
		var ce *core.ConnectorError
		if errors.As(err, &ce) && ce.Code == core.CodeAuthRequired {
			return core.ConnectorRights{
				Valid:   false,
				Scopes:  []string{},
				Problem: ce.Reason,
			}, nil //nolint:nilerr // auth/config errors are reported in ConnectorRights.Problem without failing Rights
		}
		return core.ConnectorRights{}, err
	}
	scopes := []string{"caldav:read"}
	if loaded.directSend {
		scopes = append(scopes, "caldav:write")
	}
	return core.ConnectorRights{
		Valid:  true,
		Scopes: scopes,
	}, nil
}

func (c *Connector) DraftOnly(_ context.Context) (bool, error) {
	return !c.settings.directSend, nil
}

func (c *Connector) Owner(_ context.Context) (core.SourceAccount, error) {
	addresses := []string{}
	if c.settings.ownerEmail != "" {
		addresses = []string{c.settings.ownerEmail}
	}
	return core.SourceAccount{
		AccountID: c.settings.user,
		Name:      c.settings.user,
		Mail:      c.settings.ownerEmail,
		Addresses: addresses,
	}, nil
}

func (c *Connector) ownerAddresses() []string {
	if c.settings.ownerEmail != "" {
		return []string{c.settings.ownerEmail}
	}
	return nil
}

func (c *Connector) unsupported() error {
	return &core.ConnectorError{
		Code:   core.CodeExternal,
		Reason: c.tr.M("msg.caldav.unsupported"),
	}
}

func (c *Connector) ReadChat(context.Context, core.ChatQuery) ([]core.SourceMessage, error) {
	return nil, c.unsupported()
}

func (c *Connector) ReadMail(context.Context, string) (core.SourceMessage, error) {
	return core.SourceMessage{}, c.unsupported()
}

func (c *Connector) ChatMembers(context.Context, string) ([]core.SourcePerson, error) {
	return nil, c.unsupported()
}

func (c *Connector) ListAttachments(context.Context, string) ([]core.SourceFile, error) {
	return nil, c.unsupported()
}

func (c *Connector) ReadAttachment(context.Context, core.AttachmentQuery) (core.AttachmentContent, error) {
	return core.AttachmentContent{}, c.unsupported()
}

func (c *Connector) SendChat(
	_ context.Context,
	authorization core.WriteAuthorization,
	message core.ChatMessageWrite,
) (core.WriteReceipt, error) {
	if err := authorization.Permit(core.PreflightActionMessage, message.ChatRef, c.tr); err != nil {
		return core.WriteReceipt{}, err
	}
	return core.WriteReceipt{}, c.unsupported()
}

func (c *Connector) SendOwnerMail(
	_ context.Context,
	authorization core.WriteAuthorization,
	_ core.OwnerMailWrite,
) (core.WriteReceipt, error) {
	if err := authorization.Permit(core.PreflightActionMail, core.WriteOwnerMailRef, c.tr); err != nil {
		return core.WriteReceipt{}, err
	}
	return core.WriteReceipt{}, c.unsupported()
}

func zone(config core.Config) *time.Location {
	if config == nil {
		return nil
	}
	name, _ := config.Value("general", "fuseau")
	location, err := core.LoadLocation(name)
	if err != nil {
		return nil
	}
	return location
}

func encodeEventRef(calID, uid string) string {
	return calID + "::" + uid
}

func encodeOccurrenceRef(calID, uid string, startUTC time.Time) string {
	return calID + "::" + uid + "::" + startUTC.UTC().Format("20060102T150405Z")
}

func decodeEventRef(ref string) (calID, uid, occID string) {
	parts := strings.SplitN(ref, "::", 3)
	switch len(parts) {
	case 3:
		return parts[0], parts[1], parts[2]
	case 2:
		return parts[0], parts[1], ""
	default:
		return "", ref, ""
	}
}

func hashCalendarSignature(
	ownerAnswer string,
	ownerOrganizes bool,
	shownAs string,
	allDay bool,
	eventType string,
	agendaID string,
	agendaName string,
	attendees []core.SourceAttendee,
) (string, error) {
	attValues := make([]core.Value, len(attendees))
	for i, att := range attendees {
		attValues[i] = core.ListValue([]core.Value{
			textOrNull(att.Mail),
			core.StringValue(att.Answer),
			core.StringValue(att.Role),
		})
	}
	return hashEventValues(
		core.StringValue(ownerAnswer), core.BoolValue(ownerOrganizes), core.StringValue(shownAs),
		core.BoolValue(allDay), core.StringValue(eventType), core.StringValue(agendaID),
		core.StringValue(agendaName), core.ListValue(attValues),
	)
}

func hashEventValues(parts ...core.Value) (string, error) {
	encoded, err := core.PythonJSON(core.ListValue(parts))
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(encoded))
	return hex.EncodeToString(sum[:])[:eventSignatureLength], nil
}

func textOrNull(text string) core.Value {
	if text == "" {
		return core.NullValue()
	}
	return core.StringValue(text)
}

type parsedRRule struct {
	freq       string
	interval   int
	count      int
	until      time.Time
	byDay      []byDayRule
	byMonthDay []int
	byMonth    []int
	supported  bool
}

type byDayRule struct {
	ord     int
	weekday time.Weekday
}

var icalWeekdayMap = map[string]time.Weekday{
	"SU": time.Sunday,
	"MO": time.Monday,
	"TU": time.Tuesday,
	"WE": time.Wednesday,
	"TH": time.Thursday,
	"FR": time.Friday,
	"SA": time.Saturday,
}

func parseRRule(raw string) parsedRRule {
	rule := parsedRRule{interval: 1, supported: true}
	for _, part := range strings.Split(strings.TrimSpace(raw), ";") {
		k, v, ok := strings.Cut(part, "=")
		if !ok {
			continue
		}
		key := strings.ToUpper(strings.TrimSpace(k))
		val := strings.ToUpper(strings.TrimSpace(v))
		switch key {
		case "FREQ":
			rule.freq = val
		case "INTERVAL":
			if n, err := strconv.Atoi(val); err == nil && n > 0 {
				rule.interval = n
			}
		case "COUNT":
			if n, err := strconv.Atoi(val); err == nil && n > 0 {
				rule.count = n
			}
		case "UNTIL":
			if t, _, err := parseICalTime(val, map[string]string{"VALUE": "DATE"}, time.UTC); err == nil && len(val) == 8 {
				rule.until = t.Add(24*time.Hour - time.Second)
			} else if t, _, err := parseICalTime(val, nil, time.UTC); err == nil {
				rule.until = t
			}
		case "BYDAY":
			rule.byDay = parseByDayList(val)
		case "BYMONTHDAY":
			rule.byMonthDay = parseIntList(val)
		case "BYMONTH":
			rule.byMonth = parseIntList(val)
		case "WKST":
		default:
			rule.supported = false
		}
	}
	if !slices.Contains([]string{"DAILY", "WEEKLY", "MONTHLY", "YEARLY"}, rule.freq) {
		rule.supported = false
	}
	return rule
}

func parseByDayList(val string) []byDayRule {
	var out []byDayRule
	for _, item := range strings.Split(val, ",") {
		item = strings.TrimSpace(item)
		if len(item) < 2 {
			continue
		}
		wd, ok := icalWeekdayMap[item[len(item)-2:]]
		if !ok {
			continue
		}
		ord := 0
		if len(item) > 2 {
			if n, err := strconv.Atoi(item[:len(item)-2]); err == nil {
				ord = n
			}
		}
		out = append(out, byDayRule{ord: ord, weekday: wd})
	}
	return out
}

func parseIntList(val string) []int {
	var out []int
	for _, item := range strings.Split(val, ",") {
		if n, err := strconv.Atoi(strings.TrimSpace(item)); err == nil {
			out = append(out, n)
		}
	}
	return out
}

func expandMaster(
	master icalVEvent,
	overrides map[string]icalVEvent,
	cal caldavCalendar,
	ownerAddrs []string,
	windowStart, windowEnd time.Time,
) ([]core.SourceEvent, error) {
	rule := parseRRule(master.RRule)
	if !rule.supported {
		if inWindow(master.Start, master.End, windowStart, windowEnd) {
			se, err := buildSourceEvent(master, cal, ownerAddrs, false, time.Time{})
			if err != nil {
				return nil, err
			}
			return []core.SourceEvent{se}, nil
		}
		return nil, nil
	}

	exSet := make(map[string]bool, len(master.ExDates))
	for _, ex := range master.ExDates {
		exSet[core.ToUTCISO(ex)] = true
		if master.AllDay {
			exSet[ex.UTC().Format("2006-01-02")] = true
		}
	}
	dur := master.End.Sub(master.Start)
	baseStart := master.StartLocal
	if baseStart.IsZero() {
		baseStart = master.Start
	}
	candidates := generateOccurrences(baseStart, rule, windowEnd)
	var out []core.SourceEvent
	for _, occStart := range candidates {
		if len(out) >= maxRecurrenceCount {
			break
		}
		if exSet[core.ToUTCISO(occStart)] || (master.AllDay && exSet[occStart.UTC().Format("2006-01-02")]) {
			continue
		}
		ve := master
		ve.Start = occStart
		ve.End = occStart.Add(dur)
		if ov, ok := overrides[master.UID+"|"+core.ToUTCISO(occStart)]; ok {
			ve = ov
		}
		if !inWindow(ve.Start, ve.End, windowStart, windowEnd) {
			continue
		}
		se, err := buildSourceEvent(ve, cal, ownerAddrs, true, occStart)
		if err != nil {
			return nil, err
		}
		out = append(out, se)
	}
	return out, nil
}

func generateOccurrences(start time.Time, rule parsedRRule, windowEnd time.Time) []time.Time {
	var out []time.Time
	generated := 0
	for step := 0; step < maxRecurrenceSteps; step++ {
		batch := stepCandidates(start, rule, step)
		for _, candLocal := range batch {
			cand := candLocal.UTC()
			if cand.Before(start.UTC()) {
				continue
			}
			if !rule.until.IsZero() && cand.After(rule.until) {
				return out
			}
			if !windowEnd.IsZero() && cand.After(windowEnd) {
				return out
			}
			generated++
			out = append(out, cand)
			if rule.count > 0 && generated >= rule.count {
				return out
			}
			if len(out) >= maxRecurrenceCount*4 {
				return out
			}
		}
	}
	return out
}

func stepCandidates(start time.Time, rule parsedRRule, step int) []time.Time {
	offset := step * rule.interval
	switch rule.freq {
	case "DAILY":
		return []time.Time{start.AddDate(0, 0, offset)}
	case "WEEKLY":
		if len(rule.byDay) == 0 {
			return []time.Time{start.AddDate(0, 0, offset*7)}
		}
		daysSinceMonday := (int(start.Weekday()) + 6) % 7
		monday := start.AddDate(0, 0, -daysSinceMonday+offset*7)
		return matchWeekDays(monday, rule.byDay)
	case "MONTHLY":
		base := time.Date(start.Year(), start.Month()+time.Month(offset), 1,
			start.Hour(), start.Minute(), start.Second(), 0, start.Location())
		return matchMonthDays(base, start.Day(), rule)
	case "YEARLY":
		year := start.Year() + offset
		months := rule.byMonth
		if len(months) == 0 {
			months = []int{int(start.Month())}
		}
		var out []time.Time
		for _, m := range months {
			base := time.Date(year, time.Month(m), 1,
				start.Hour(), start.Minute(), start.Second(), 0, start.Location())
			out = append(out, matchMonthDays(base, start.Day(), rule)...)
		}
		return out
	default:
		return nil
	}
}

func matchWeekDays(anchor time.Time, byDay []byDayRule) []time.Time {
	var out []time.Time
	for i := range 7 {
		d := anchor.AddDate(0, 0, i)
		for _, bd := range byDay {
			if d.Weekday() == bd.weekday {
				out = append(out, d)
				break
			}
		}
	}
	return out
}

func matchMonthDays(monthStart time.Time, defaultDay int, rule parsedRRule) []time.Time {
	daysInMonth := time.Date(monthStart.Year(), monthStart.Month()+1, 0, 0, 0, 0, 0, monthStart.Location()).Day()
	if len(rule.byMonthDay) > 0 {
		var out []time.Time
		for _, md := range rule.byMonthDay {
			day := md
			if md < 0 {
				day = daysInMonth + 1 + md
			}
			if day >= 1 && day <= daysInMonth {
				out = append(out, time.Date(monthStart.Year(), monthStart.Month(), day,
					monthStart.Hour(), monthStart.Minute(), monthStart.Second(), 0, monthStart.Location()))
			}
		}
		return out
	}
	if len(rule.byDay) > 0 {
		return matchMonthByDay(monthStart, daysInMonth, rule.byDay)
	}
	if defaultDay > daysInMonth {
		return nil
	}
	return []time.Time{time.Date(monthStart.Year(), monthStart.Month(), defaultDay,
		monthStart.Hour(), monthStart.Minute(), monthStart.Second(), 0, monthStart.Location())}
}

func matchMonthByDay(monthStart time.Time, daysInMonth int, byDay []byDayRule) []time.Time {
	var out []time.Time
	for _, bd := range byDay {
		var matches []time.Time
		for d := 1; d <= daysInMonth; d++ {
			cand := time.Date(monthStart.Year(), monthStart.Month(), d,
				monthStart.Hour(), monthStart.Minute(), monthStart.Second(), 0, monthStart.Location())
			if cand.Weekday() == bd.weekday {
				matches = append(matches, cand)
			}
		}
		switch {
		case bd.ord == 0:
			out = append(out, matches...)
		case bd.ord > 0 && bd.ord <= len(matches):
			out = append(out, matches[bd.ord-1])
		case bd.ord < 0 && -bd.ord <= len(matches):
			out = append(out, matches[len(matches)+bd.ord])
		}
	}
	slices.SortFunc(out, time.Time.Compare)
	return out
}
