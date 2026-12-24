package core

import (
	"errors"
	"slices"
	"strings"
	"time"
)

func SelectSourceTargets(conf *INIFile, filter AccountFilter, tr *Translator) ([]ConnectionTarget, error) {
	if conf != nil && strings.TrimSpace(filter.Account) == "" && strings.TrimSpace(filter.Connector) == "" {
		spaces, bySlug, err := readSpacesBySlug(conf)
		if err != nil {
			return nil, err
		}
		matched := FilterAccounts(spaces.Accounts, bySlug, filter, true)
		if len(matched) > 0 {
			hasFilter := filter.Space != "" || filter.Category != "" || filter.Tool != ""
			targets := make([]ConnectionTarget, len(matched))
			for i := range matched {
				account := matched[i]
				targets[i] = ConnectionTarget{Provider: account.Provider, Account: &account, HasFilter: hasFilter}
			}
			return targets, nil
		}
	}
	target, err := ResolveConnectionTarget(conf, filter, tr)
	if err != nil {
		return nil, err
	}
	return []ConnectionTarget{target}, nil
}

type AccountFailure struct {
	Account string
	Err     error
}

type AccountReads struct {
	Read     int
	Failures []AccountFailure
}

func (r *AccountReads) Succeed() { r.Read++ }

func (r *AccountReads) Fail(account string, err error) {
	r.Failures = append(r.Failures, AccountFailure{Account: account, Err: err})
}

func (r *AccountReads) NoneCapable() bool { return r.Read == 0 && len(r.Failures) == 0 }

// nil unless every tried account failed.
func (r *AccountReads) Failure(tr *Translator) error {
	if r.Read > 0 || len(r.Failures) == 0 {
		return nil
	}
	if len(r.Failures) == 1 {
		return r.Failures[0].Err
	}
	details := make([]string, len(r.Failures))
	for i, failure := range r.Failures {
		details[i] = failure.Account + ": " + failure.Err.Error()
	}
	out := &AppError{Code: CodeExternal, Reason: tr.T("msg.connecteurs.all_accounts_failed",
		StringParam("details", strings.Join(details, "; ")))}
	var app *AppError
	var connector *ConnectorError
	switch first := r.Failures[0].Err; {
	case errors.As(first, &connector):
		out.RetryAfter = connector.RetryAfter
		if connector.Code != "" {
			out.Code = connector.Code
		}
	case errors.As(first, &app):
		out.Code, out.RetryAfter = app.Code, app.RetryAfter
	}
	return out
}

type SearchHit struct {
	Account  string
	Provider string
	Message  SourceMessage
}

// A limit of 0 or less keeps every hit.
func MergeSearchHits(hits []SearchHit, limit int) []SearchHit {
	received := func(hit SearchHit) time.Time {
		at, err := ParseUTC(hit.Message.ReceivedAt)
		if err != nil {
			return time.Time{}
		}
		return at
	}
	slices.SortStableFunc(hits, func(a, b SearchHit) int { return received(b).Compare(received(a)) })
	if limit > 0 && len(hits) > limit {
		return hits[:limit]
	}
	return hits
}

// Empty for the first account of its provider, which keeps the cursors written before several accounts;
// the slug for the others.
func HistoryCursorScope(accounts []Compte, slug string) string {
	provider := ""
	for _, account := range accounts {
		if account.Slug == slug {
			provider = account.Provider
		}
	}
	for _, account := range accounts {
		if account.Provider == provider {
			if account.Slug == slug {
				return ""
			}
			return slug
		}
	}
	return ""
}

func HistoryScopedKey(key, scope string) string {
	if scope == "" {
		return key
	}
	return key + "#" + scope
}

// nil keeps everything.
type SpaceScope struct {
	ID       int64
	Channels map[int64]bool
}

func (s *SpaceScope) HoldsChannel(id *int64) bool {
	return s == nil || (id != nil && s.Channels[*id])
}

func (s *SpaceScope) HoldsSpace(id *int64) bool {
	return s == nil || (id != nil && *id == s.ID)
}
