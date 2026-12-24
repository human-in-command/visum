package core

import (
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	SettingAutoCapHourly = "auto_cap_hourly"
	SettingAutoCapDaily  = "auto_cap_daily"
)

const (
	AutoCapWindowHourly = time.Hour
	AutoCapWindowDaily  = 24 * time.Hour
)

func IsAutoCapSetting(name string) bool {
	return name == SettingAutoCapHourly || name == SettingAutoCapDaily
}

// Raising a cap or clearing it to off needs the owner's approval; setting or lowering one does not.
func CapChangeRequiresApproval(oldCap, newCap int) bool {
	if oldCap <= 0 {
		return false
	}
	if newCap <= 0 {
		return true
	}
	return newCap > oldCap
}

// Absent, blank, non-positive or invalid reads as 0 (off).
func ParseAutoCapValue(raw string, present bool) int {
	if !present {
		return 0
	}
	n, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || n <= 0 {
		return 0
	}
	return n
}

// 0 means off.
type AutoSendCaps struct {
	Hourly int
	Daily  int
}

func (c AutoSendCaps) Active() bool {
	return c.Hourly > 0 || c.Daily > 0
}

type AutoSendWindowStatus struct {
	Cap       int
	Used      int
	Remaining int
	NextFree  *time.Time
}

type AutoSendCapStatus struct {
	Hourly AutoSendWindowStatus
	Daily  AutoSendWindowStatus
}

// Rolling 1-hour and 24-hour windows over UTC send times, ending at now.
func ComputeAutoSendCapStatus(caps AutoSendCaps, sendTimesUTC []string, now time.Time) AutoSendCapStatus {
	nowUTC := now.UTC()
	hourlyCutoff := nowUTC.Add(-AutoCapWindowHourly)
	dailyCutoff := nowUTC.Add(-AutoCapWindowDaily)

	var hourlyTimes, dailyTimes []time.Time
	for _, raw := range sendTimesUTC {
		at, err := ParseUTC(raw)
		if err != nil {
			continue
		}
		if at.After(dailyCutoff) {
			dailyTimes = append(dailyTimes, at)
		}
		if at.After(hourlyCutoff) {
			hourlyTimes = append(hourlyTimes, at)
		}
	}
	return AutoSendCapStatus{
		Hourly: computeWindowStatus(caps.Hourly, hourlyTimes, AutoCapWindowHourly),
		Daily:  computeWindowStatus(caps.Daily, dailyTimes, AutoCapWindowDaily),
	}
}

func computeWindowStatus(capLimit int, times []time.Time, window time.Duration) AutoSendWindowStatus {
	sort.Slice(times, func(i, j int) bool { return times[i].Before(times[j]) })
	used := len(times)
	status := AutoSendWindowStatus{Cap: capLimit, Used: used}
	if capLimit <= 0 {
		return status
	}
	if used < capLimit {
		status.Remaining = capLimit - used
		return status
	}
	freeAt := times[used-capLimit].Add(window)
	status.NextFree = &freeAt
	return status
}

// Nil when both caps are off or below cap.
func EvaluateAutoSendCaps(caps AutoSendCaps, sendTimesUTC []string, now time.Time, loc *time.Location,
	tr *Translator) []Refusal {
	return evaluateCaps(caps, sendTimesUTC, now, loc, tr, globalCapTexts)
}

type capTexts struct {
	hourly, hourlyRule, daily, dailyRule string
}

var (
	globalCapTexts = capTexts{"regles.auto_send_cap_hourly", "rule_label.setting_auto_cap_hourly",
		"regles.auto_send_cap_daily", "rule_label.setting_auto_cap_daily"}
	keyCapTexts = capTexts{"regles.auto_send_cap_key_hourly", "rule_label.client_key_caps",
		"regles.auto_send_cap_key_daily", "rule_label.client_key_caps"}
)

func evaluateCaps(caps AutoSendCaps, sendTimesUTC []string, now time.Time, loc *time.Location, tr *Translator,
	texts capTexts) []Refusal {
	if !caps.Active() {
		return nil
	}
	if loc == nil {
		loc = time.UTC
	}
	status := ComputeAutoSendCapStatus(caps, sendTimesUTC, now)
	var refusals []Refusal
	if caps.Hourly > 0 && status.Hourly.Used >= caps.Hourly {
		refusals = append(refusals, capRefusal(tr, texts.hourly, texts.hourlyRule, status.Hourly, loc))
	}
	if caps.Daily > 0 && status.Daily.Used >= caps.Daily {
		refusals = append(refusals, capRefusal(tr, texts.daily, texts.dailyRule, status.Daily, loc))
	}
	return refusals
}

func capRefusal(tr *Translator, msgKey, ruleKey string, status AutoSendWindowStatus, loc *time.Location) Refusal {
	nextFree := ""
	if status.NextFree != nil {
		nextFree = LocalISO(*status.NextFree, loc)
	}
	reason := msgKey
	if tr != nil {
		reason = tr.T(msgKey, IntParam("count", int64(status.Used)), IntParam("cap", int64(status.Cap)),
			StringParam("libre", nextFree)) //nolint:misspell // locale parameter name
	}
	return Refusal{Code: CodeAutoSendCapReached, Reason: reason, Rule: tr.T(ruleKey)}
}

func AutoSendCapsValue(caps AutoSendCaps, status AutoSendCapStatus, loc *time.Location) Value {
	if loc == nil {
		loc = time.UTC
	}
	return ObjectValue(NewOrderedObject(
		Field{Key: "hourly", Value: capWindowValue(caps.Hourly, status.Hourly, loc)},
		Field{Key: "daily", Value: capWindowValue(caps.Daily, status.Daily, loc)},
	))
}

func capWindowValue(capLimit int, status AutoSendWindowStatus, loc *time.Location) Value {
	capVal := NullValue()
	remVal := NullValue()
	if capLimit > 0 {
		capVal = IntValue(int64(capLimit))
		remVal = IntValue(int64(status.Remaining))
	}
	obj := NewOrderedObject(
		Field{Key: "cap", Value: capVal},
		Field{Key: "used", Value: IntValue(int64(status.Used))},
		Field{Key: "remaining", Value: remVal},
	)
	if status.NextFree != nil {
		obj.Set("next_slot_local", StringValue(LocalISO(*status.NextFree, loc)))
	}
	return ObjectValue(obj)
}
