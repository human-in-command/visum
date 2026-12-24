package core

import (
	"context"
	"errors"
	"sort"
	"strings"
	"time"
)

const (
	RefetchBatchSize   = 20 // mails per write transaction: a resumed pass redoes at most one batch
	RefetchPause       = 250 * time.Millisecond
	RefetchPause429    = 30 * time.Second
	RefetchMaxFailures = 5     // failures in a row (network, token) stop the pass
	RefetchBodyMax     = 20000 // characters kept of a mail body (CORPS_MAX)
)

const (
	RefetchStop429    = "limite_429" //nolint:misspell // internal stop token, printed as the reference prints it
	RefetchStopErrors = "echecs"     //nolint:misspell // internal stop token, printed as the reference prints it
)

const (
	RefetchRewritten = "reecrit"             //nolint:misspell // internal decision token
	RefetchUnchanged = "inchange"            //nolint:misspell // internal decision token
	RefetchModified  = "modifie_a_la_source" //nolint:misspell // internal decision token
)

type MailBody struct {
	ContentType string
	Content     string
}

type ConnectorMailBodyRefetch interface {
	ReadMailBody(ctx context.Context, messageRef string) (MailBody, error)
	DecideMailBody(stored string, body MailBody) (string, string)
}

type RefetchBodyLine struct {
	ID         int64
	Ref        string
	ReceivedAt string
	Body       string
}

type RefetchClassLine struct {
	ID         int64
	Ref        string
	ReceivedAt string
}

// A body with no line break (stored flattened before #67), not cut at the storage limit (a cut body
// proves nothing); limit 0 means no limit.
func SelectRefetchBodies(lines []RefetchBodyLine, since string, limit int) []RefetchBodyLine {
	chosen := make([]RefetchBodyLine, 0, len(lines))
	for _, line := range lines {
		if line.Ref == "" || strings.TrimSpace(line.Body) == "" ||
			strings.Contains(line.Body, "\n") || len([]rune(line.Body)) >= RefetchBodyMax ||
			(since != "" && line.ReceivedAt < since) {
			continue
		}
		chosen = append(chosen, line)
	}
	sortRefetchLines(chosen)
	if limit > 0 && len(chosen) > limit {
		chosen = chosen[:limit]
	}
	return chosen
}

func SelectRefetchClasses(lines []RefetchClassLine, since string, limit int) []RefetchClassLine {
	chosen := make([]RefetchClassLine, 0, len(lines))
	for _, line := range lines {
		if line.Ref == "" || (since != "" && line.ReceivedAt < since) {
			continue
		}
		chosen = append(chosen, line)
	}
	sort.SliceStable(chosen, func(i, j int) bool {
		if chosen[i].ReceivedAt != chosen[j].ReceivedAt {
			return chosen[i].ReceivedAt > chosen[j].ReceivedAt
		}
		return chosen[i].ID > chosen[j].ID
	})
	if limit > 0 && len(chosen) > limit {
		chosen = chosen[:limit]
	}
	return chosen
}

func sortRefetchLines(lines []RefetchBodyLine) {
	sort.SliceStable(lines, func(i, j int) bool {
		if lines[i].ReceivedAt != lines[j].ReceivedAt {
			return lines[i].ReceivedAt > lines[j].ReceivedAt
		}
		return lines[i].ID > lines[j].ID
	})
}

// Status 0 when the call got no answer.
type RefetchFailure struct {
	ID     int64
	Status int
}

type RefetchTally struct {
	Rewritten        int
	Unchanged        int
	ModifiedAtSource int
	Missing          int
	Errors           int
	ModifiedIDs      []int64
	MissingIDs       []int64
	Failures         []RefetchFailure
	Stop             string // "", until a pass stops itself
}

func (t *RefetchTally) Add(other RefetchTally) {
	t.Rewritten += other.Rewritten
	t.Unchanged += other.Unchanged
	t.ModifiedAtSource += other.ModifiedAtSource
	t.Missing += other.Missing
	t.Errors += other.Errors
	t.ModifiedIDs = append(t.ModifiedIDs, other.ModifiedIDs...)
	t.MissingIDs = append(t.MissingIDs, other.MissingIDs...)
	t.Failures = append(t.Failures, other.Failures...)
	if t.Stop == "" {
		t.Stop = other.Stop
	}
}

func RefetchTallySeen(t RefetchTally) int {
	return t.Rewritten + t.Unchanged + t.ModifiedAtSource + t.Missing + t.Errors
}

// The guarded update compares the text read at selection, so a concurrent change is not overwritten.
type RefetchBodyBatch struct {
	Body     string
	ID       int64
	Previous string
}

type RefetchClassBatch struct {
	Class string
	ID    int64
}

func WalkRefetchBodies[B any](chosen []RefetchBodyLine,
	read func(ref string) (B, error),
	decide func(stored string, body B) (string, string),
	tally *RefetchTally,
	write func(batch []RefetchBodyBatch),
	sleep func(time.Duration)) {
	retried429, failuresInRow, reads := false, 0, 0
	for start := 0; start < len(chosen); start += RefetchBatchSize {
		end := start + RefetchBatchSize
		if end > len(chosen) {
			end = len(chosen)
		}
		batch := []RefetchBodyBatch{}
		for _, line := range chosen[start:end] {
			if tally.Stop != "" {
				break
			}
			body, ok := readWithRetry(line, read, tally, &retried429, &failuresInRow, &reads, sleep)
			if !ok {
				continue
			}
			retried429, failuresInRow = false, 0
			decision, text := decide(line.Body, body)
			switch decision {
			case RefetchRewritten:
				tally.Rewritten++
				batch = append(batch, RefetchBodyBatch{Body: text, ID: line.ID, Previous: line.Body})
			case RefetchUnchanged:
				tally.Unchanged++
			default:
				tally.ModifiedAtSource++
				tally.ModifiedIDs = append(tally.ModifiedIDs, line.ID)
			}
		}
		write(batch)
		if tally.Stop != "" {
			break
		}
	}
}

func readWithRetry[B any](line RefetchBodyLine, read func(string) (B, error), tally *RefetchTally,
	retried429 *bool, failuresInRow, reads *int, sleep func(time.Duration)) (B, bool) {
	var none B
	for {
		if *reads > 0 {
			sleep(RefetchPause)
		}
		*reads++
		body, err := read(line.Ref)
		if err == nil {
			return body, true
		}
		status, retryAfter, stale := refetchErrorShape(err)
		if status == 429 && !*retried429 {
			*retried429 = true
			delay := RefetchPause429
			if retryAfter > RefetchPause429.Seconds() {
				delay = time.Duration(retryAfter * float64(time.Second))
			}
			sleep(delay)
			continue
		}
		if status == 429 {
			tally.Stop = RefetchStop429
		} else if stale {
			tally.Missing++
			tally.MissingIDs = append(tally.MissingIDs, line.ID)
		} else {
			tally.Errors++
			tally.Failures = append(tally.Failures, RefetchFailure{ID: line.ID, Status: status})
			*failuresInRow++
			if *failuresInRow >= RefetchMaxFailures {
				tally.Stop = RefetchStopErrors
			}
		}
		return none, false
	}
}

// Status is 0 for an error of another kind.
func refetchErrorShape(err error) (status int, retryAfter float64, stale bool) {
	var failure *ConnectorError
	if !errors.As(err, &failure) {
		return 0, 0, false
	}
	if failure.RetryAfter != nil {
		retryAfter = *failure.RetryAfter
	}
	return failure.Status, retryAfter, failure.StaleReference
}

type RefetchClassTally struct {
	Filled     int
	ByClass    map[string]int
	NoClass    int
	Missing    int
	MissingIDs []int64
	Errors     int
	Failures   []RefetchFailure
	Stop       string
	Selected   int
}

// Only counts and ids are reported, never message text.
func WalkRefetchClasses(chosen []RefetchClassLine,
	read func(ref string) (string, error),
	write func(batch []RefetchClassBatch),
	sleep func(time.Duration)) RefetchClassTally {
	tally := RefetchClassTally{ByClass: map[string]int{SourceClassPrimary: 0, SourceClassOther: 0}, Selected: len(chosen)}
	bodies := make([]RefetchBodyLine, len(chosen))
	for i, line := range chosen {
		bodies[i] = RefetchBodyLine{ID: line.ID, Ref: line.Ref, ReceivedAt: line.ReceivedAt}
	}
	walk := RefetchTally{}
	decide := func(_, class string) (string, string) {
		if _, known := tally.ByClass[class]; known {
			tally.ByClass[class]++
			return RefetchRewritten, class
		}
		tally.NoClass++
		return RefetchUnchanged, ""
	}
	WalkRefetchBodies(bodies, read, decide, &walk,
		func(batch []RefetchBodyBatch) {
			classes := make([]RefetchClassBatch, 0, len(batch))
			for _, row := range batch {
				classes = append(classes, RefetchClassBatch{Class: row.Body, ID: row.ID})
			}
			write(classes)
		}, sleep)
	tally.Filled, tally.Missing, tally.Errors = walk.Rewritten, walk.Missing, walk.Errors
	tally.MissingIDs, tally.Failures, tally.Stop = walk.MissingIDs, walk.Failures, walk.Stop
	return tally
}

func RefetchRemaining(selected, seen int) int {
	remaining := selected - seen
	if remaining < 0 {
		return 0
	}
	return remaining
}
