// The pure core of the two source backfills (issues #70 and #27, ported from `services_mail.py`):
// which stored rows a refetch visits, and the walk itself — one read at a time, a pause between two,
// a 429 retried once after the delay the provider asked for (a floor otherwise), a stale remote id
// counted as missing, five failures in a row stopping the pass. The walk holds no database and no
// clock: reading, writing and sleeping are injected, which is what the tests replace. The stop
// tokens and the counter names are the internal ones the reference prints, translated at the
// boundary like every datum.

package core

import (
	"context"
	"errors"
	"sort"
	"strings"
	"time"
)

// The pace and the limits of a refetch pass, the ones of the reference.
const (
	RefetchBatchSize   = 20 // mails per write transaction: a resumed pass redoes at most one batch
	RefetchPause       = 250 * time.Millisecond
	RefetchPause429    = 30 * time.Second // the floor of the pause after a 429 the connector layer did not absorb
	RefetchMaxFailures = 5                // failures in a row (network, token) stop the pass
	RefetchBodyMax     = 20000            // characters kept of a mail body (CORPS_MAX)
)

// The stop tokens of a pass, shared with the reference's output.
const (
	RefetchStop429    = "limite_429" //nolint:misspell // internal stop token, printed as the reference prints it
	RefetchStopErrors = "echecs"     //nolint:misspell // internal stop token, printed as the reference prints it
)

// The decisions of the body comparison, the ones of `decision_corps_relu`.
const (
	RefetchRewritten = "reecrit"             //nolint:misspell // internal decision token
	RefetchUnchanged = "inchange"            //nolint:misspell // internal decision token
	RefetchModified  = "modifie_a_la_source" //nolint:misspell // internal decision token
)

// MailBody is the body of one mail as the source gives it, not yet converted to text.
type MailBody struct {
	ContentType string
	Content     string
}

// ConnectorMailBodyRefetch reads the body of a mail again, alone, and says what a stored flat body
// becomes against it (`lire_corps_mail` and `decision_corps_relu`). A read that names a mail that
// no longer exists answers a ConnectorError marked StaleReference (`id_perime`).
type ConnectorMailBodyRefetch interface {
	ReadMailBody(ctx context.Context, messageRef string) (MailBody, error)
	// DecideMailBody gives a Refetch* token, and the text to store when it is RefetchRewritten.
	DecideMailBody(stored string, body MailBody) (string, string)
}

// RefetchBodyLine is one stored mail a body refetch may visit.
type RefetchBodyLine struct {
	ID         int64
	Ref        string
	ReceivedAt string
	Body       string
}

// RefetchClassLine is one stored mail a source-class refetch may visit.
type RefetchClassLine struct {
	ID         int64
	Ref        string
	ReceivedAt string
}

// SelectRefetchBodies is `selection_corps_a_relire` (pure): a body that is not empty, holds no line
// break (stored flattened before #67), is shorter than the storage cut (a cut body proves nothing:
// its end is missing) and, when since is set, was received on or after it. The most recent first,
// at most limit (0: no limit). A restored body holds line breaks: a resumed pass skips it.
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

// SelectRefetchClasses is `selection_classe_a_relire` (pure): a known remote id and, when since is
// set, a receipt on or after it. The most recent first, at most limit (0: no limit). A row already
// filled is never selected again: the caller's query reads the still-empty ones only.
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

// sortRefetchLines orders body lines the most recent first, as the reference's sort does.
func sortRefetchLines(lines []RefetchBodyLine) {
	sort.SliceStable(lines, func(i, j int) bool {
		if lines[i].ReceivedAt != lines[j].ReceivedAt {
			return lines[i].ReceivedAt > lines[j].ReceivedAt
		}
		return lines[i].ID > lines[j].ID
	})
}

// RefetchFailure is one counted failure: the row and the HTTP status the source answered, 0 when
// the call got no answer.
type RefetchFailure struct {
	ID     int64
	Status int
}

// RefetchTally is the counters of a refetch pass, the ones the reference prints.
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

// Add folds the counts of another pass into this one; the first stop is kept.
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

// RefetchTallySeen is the rows a body pass finished with, the difference the `remaining` count
// is made of.
func RefetchTallySeen(t RefetchTally) int {
	return t.Rewritten + t.Unchanged + t.ModifiedAtSource + t.Missing + t.Errors
}

// RefetchBodyBatch is one row to rewrite: the new text, the row, and the text read at selection,
// which the guarded update compares.
type RefetchBodyBatch struct {
	Body     string
	ID       int64
	Previous string
}

// RefetchClassBatch is one row whose source class is written.
type RefetchClassBatch struct {
	Class string
	ID    int64
}

// WalkRefetchBodies is `parcourir_corps` (pure): read reads one body at the source (the reference's
// connector errors carry the HTTP status, the asked delay and the stale-id mark), decide compares
// the stored and the reread text and answers a decision token with the text to store, write receives
// each finished batch, sleep paces the reads. The tally fills as the pass goes; it is also the
// return value, for the caller's summary.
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

// readWithRetry is the inner reading loop of one row: the pause between two reads, the one retry a
// 429 earns, and the classification of a failure (a stale id counts as missing, anything else as an
// error; five errors in a row stop the pass). False says the row was not read.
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

// refetchErrorShape reads the shape of a failed read the way the reference reads its exception
// attributes: the HTTP status, the delay a 429 asked for and whether the id names nothing any more.
// An error another kind is a status-less failure.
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

// RefetchClassTally is the summary of a source-class pass over one account, the counters the
// reference prints.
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

// WalkRefetchClasses is `parcourir_classes` (pure): the walk of `parcourir_corps` over rows without
// bodies, the decision being the class the source gave ("primary" or "other": a row is filled; ""
// or anything else: the source did not classify, nothing is written). The reference prints counts
// and ids only, never message text.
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

// RefetchRemaining is the rows a pass did not reach: the selection less the rows it finished with.
func RefetchRemaining(selected, seen int) int {
	remaining := selected - seen
	if remaining < 0 {
		return 0
	}
	return remaining
}
