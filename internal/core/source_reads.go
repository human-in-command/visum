// Pure rules of the on-demand source reads (#646): which accounts a read visits (every active one, narrowed
// only by the filters), what the command answers when some of them fail, how the mail hits of several accounts
// merge, how the history cursors of two accounts stay apart, and what `--space` keeps of the local views.

package core

import (
	"errors"
	"slices"
	"strings"
	"time"
)

// SelectSourceTargets lists the accounts an on-demand source read visits. `--account` and `--connector` name
// one account, as ResolveConnectionTarget reads them; `--space`, `--category` and `--tool` keep every matching
// active account; without a filter every active account is read. A configuration without any active account
// keeps the single default target of ResolveConnectionTarget.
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

// AccountFailure is one account a source read could not read.
type AccountFailure struct {
	Account string
	Err     error
}

// AccountReads counts what happened to the accounts of one source read. An account whose connector lacks the
// ability is neither: it is skipped.
type AccountReads struct {
	Read     int
	Failures []AccountFailure
}

// Succeed counts one account read.
func (r *AccountReads) Succeed() { r.Read++ }

// Fail records one account that could not be read.
func (r *AccountReads) Fail(account string, err error) {
	r.Failures = append(r.Failures, AccountFailure{Account: account, Err: err})
}

// NoneCapable says no account was read nor failed: none has the ability.
func (r *AccountReads) NoneCapable() bool { return r.Read == 0 && len(r.Failures) == 0 }

// Failure is the error of the whole command: nil unless every account that was tried failed. A single failure
// is answered as it is; several keep the code and retry delay of the first and name each account.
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

// SearchHit is one mail found at the source, with the account it was found in.
type SearchHit struct {
	Account  string
	Provider string
	Message  SourceMessage
}

// MergeSearchHits orders the hits of several accounts newest first, the undated ones last, and keeps at most
// limit of them (0 or less: all).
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

// HistoryCursorScope is what sets the history cursors of one account apart: nothing for the first configured
// account of its provider, which keeps the cursors written before several accounts were read, its slug for the
// others.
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

// HistoryScopedKey is the cursor key of a source under a scope.
func HistoryScopedKey(key, scope string) string {
	if scope == "" {
		return key
	}
	return key + "#" + scope
}

// SpaceScope is what `--space` keeps of the local views: the space and its conversations. A nil scope keeps
// everything.
type SpaceScope struct {
	ID       int64
	Channels map[int64]bool
}

// HoldsChannel says the conversation is kept.
func (s *SpaceScope) HoldsChannel(id *int64) bool {
	return s == nil || (id != nil && s.Channels[*id])
}

// HoldsSpace says an item carrying this space id is kept.
func (s *SpaceScope) HoldsSpace(id *int64) bool {
	return s == nil || (id != nil && *id == s.ID)
}
