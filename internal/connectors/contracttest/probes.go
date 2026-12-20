// The checks of the suite. Each one runs an adapter and answers what it does against the contract, nothing when it
// keeps it.

package contracttest

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"

	"github.com/human-in-command/visum/internal/core"
)

// minSecretLength is the shortest secret that can be looked for in a text without finding it by chance.
const minSecretLength = 8

// probe is one failure of the provider. uncertain says that a write it ends may have left.
type probe struct {
	name      string
	answer    Exchange
	uncertain bool
	code      string // the code a read must fail with, "" for any
}

// probes is every failure the contract settles.
func probes() []probe {
	return []probe{
		{name: "HTTP 400", answer: Exchange{Status: http.StatusBadRequest}},
		{name: "HTTP 401", answer: Exchange{Status: http.StatusUnauthorized}, code: core.CodeAuthRequired},
		{name: "HTTP 429", code: core.CodeRateLimited,
			answer: Exchange{Status: http.StatusTooManyRequests, Header: map[string]string{"Retry-After": "3600"}}},
		{name: "HTTP 503", answer: Exchange{Status: http.StatusServiceUnavailable}, uncertain: true},
		{name: "a silence", answer: Exchange{failure: errSilence}, uncertain: true},
		{name: "a cut connection", answer: Exchange{failure: errCut}, uncertain: true},
		{name: "an unreachable host", answer: Exchange{failure: errUnreachable}},
	}
}

// declarationProblems checks what the adapter says of itself, and that the suite covers its writes.
func (s Suite) declarationProblems() []string {
	problems := []string{}
	for _, name := range s.SecretSettings {
		if len(s.Settings[name]) < minSecretLength {
			problems = append(problems, fmt.Sprintf("the synthetic value of %s is too short to be looked for", name))
		}
	}
	if s.Token != nil && (len(s.Token.Access) < minSecretLength || len(s.Token.Refresh) < minSecretLength) {
		problems = append(problems, "the synthetic token is too short to be looked for")
	}
	out := s.play(NewTape(), func(connector core.ConnectorRead) (any, error) { return connector.Capabilities(), nil })
	if out.err != nil {
		return append(problems, out.err.Error())
	}
	problems = append(problems, out.tape.Problems()...) // opening a connector makes no call
	if declared, ok := out.value.(core.ConnectorCapabilities); ok && declared.CanWrite && len(s.Writes) == 0 {
		problems = append(problems, "the connector writes, and the suite has no write case")
	}
	if len(s.Reads) == 0 {
		problems = append(problems, "the suite has no read case")
	}
	return problems
}

// recordedRead plays a read as it was recorded.
func (s Suite) recordedRead(read ReadCase) (any, []string) {
	out := s.play(NewTape(read.Tape...), read.on)
	problems := append(out.tape.Problems(), s.leaks(out)...)
	if out.err != nil {
		return nil, append(problems, "the recorded read fails: "+out.err.Error())
	}
	return out.value, append(problems, NormalizationProblems(out.value)...)
}

func (r ReadCase) on(connector core.ConnectorRead) (any, error) {
	return r.Call(context.Background(), connector)
}

// failedReadProblems plays a read against a provider that fails from its first request on.
func (s Suite) failedReadProblems(read ReadCase) []string {
	problems := []string{}
	if len(read.Tape) == 0 {
		return problems
	}
	for _, failure := range probes() {
		tape := NewTape()
		tape.after = &failure.answer
		out := s.play(tape, read.on)
		for _, problem := range append(failedReadFindings(failure, out), s.leaks(out)...) {
			problems = append(problems, "on "+failure.name+": "+problem)
		}
	}
	return problems
}

func failedReadFindings(failure probe, out outcome) []string {
	if out.err == nil {
		if collection, ok := out.value.(core.Collection); ok && len(collection.Warnings) > 0 {
			return nil // a pass tells the sections that failed and keeps the others
		}
		return []string{"the failure is swallowed: no error, no warning"}
	}
	var told *core.ConnectorError
	if !errors.As(out.err, &told) {
		return []string{fmt.Sprintf("the error is a %T, not a *core.ConnectorError", out.err)}
	}
	code := told.Block().Code
	if code == core.CodeWriteUncertain {
		return []string{"a read is told as an uncertain write"}
	}
	if failure.code != "" && code != failure.code {
		return []string{fmt.Sprintf("the code is %s, not %s", code, failure.code)}
	}
	if failure.code == core.CodeRateLimited && told.RetryAfter == nil {
		return []string{"the delay the provider asked for is lost"}
	}
	return nil
}

// with plays a write under an authorization.
func (w WriteCase) with(authorization core.WriteAuthorization) func(core.ConnectorRead) (any, error) {
	return func(connector core.ConnectorRead) (any, error) {
		return w.Call(context.Background(), connector, authorization)
	}
}

// commit is the position of the exchange after which the write has left, -1 when no exchange is marked.
func (w WriteCase) commit() int {
	return slices.IndexFunc(w.Tape, func(e Exchange) bool { return e.Commits })
}

// recordedWrite plays a write as it was recorded.
func (s Suite) recordedWrite(write WriteCase) (any, []string) {
	committing := 0
	for _, exchange := range write.Tape {
		if exchange.Commits {
			committing++
		}
	}
	if len(write.Tape) > 0 && committing != 1 {
		return nil, []string{fmt.Sprintf("%d exchanges commit the write: exactly one must", committing)}
	}
	if len(write.Tape) == 0 && s.Effects == nil {
		return nil, []string{"nothing shows this write: it needs a tape, or the suite needs Effects"}
	}
	authorization, err := Authorize(write.Action, write.TargetRef)
	if err != nil {
		return nil, []string{err.Error()}
	}
	out := s.play(NewTape(write.Tape...), write.with(authorization))
	problems := append(out.tape.Problems(), s.leaks(out)...)
	if out.err != nil {
		return nil, append(problems, "the recorded write fails: "+out.err.Error())
	}
	return out.value, problems
}

// otherAction is an action a write was not authorized for.
func otherAction(action string) string {
	if action == core.PreflightActionMail {
		return core.PreflightActionMessage
	}
	return core.PreflightActionMail
}

// unauthorizedProblems plays a write without the authorization it needs: it must be refused by the guardrail, exit 3,
// and nothing at all may have left.
func (s Suite) unauthorizedProblems(write WriteCase) []string {
	wrongAction, actionErr := Authorize(otherAction(write.Action), write.TargetRef)
	wrongTarget, targetErr := Authorize(write.Action, write.TargetRef+"-other")
	if err := errors.Join(actionErr, targetErr); err != nil {
		return []string{err.Error()}
	}
	problems := []string{}
	for _, attempt := range []struct {
		name          string
		authorization core.WriteAuthorization
	}{
		{"without an authorization", core.WriteAuthorization{}},
		{"with the authorization of another action", wrongAction},
		{"with the authorization of another target", wrongTarget},
	} {
		before := s.effects()
		out := s.play(NewTape(), write.with(attempt.authorization))
		var refusal *core.RefusalsError
		if !errors.As(out.err, &refusal) || refusal.Exit() != core.ExitGuardrail {
			problems = append(problems, fmt.Sprintf("%s: not refused by the guardrail (%v)", attempt.name, out.err))
		}
		if len(out.tape.Requests()) > 0 || s.effects() != before {
			problems = append(problems, attempt.name+": something left the machine")
		}
	}
	return problems
}

func (s Suite) effects() int {
	if s.Effects == nil {
		return 0
	}
	return s.Effects()
}

// failedWriteProblems plays a write against a provider that fails, first on the request that commits it, then on each
// one before.
func (s Suite) failedWriteProblems(write WriteCase) []string {
	commit := write.commit()
	authorization, err := Authorize(write.Action, write.TargetRef)
	if commit < 0 || err != nil {
		return nil // recordedWrite already says what is wrong with the case
	}
	problems := []string{}
	for _, failure := range probes() {
		for position := 0; position <= commit; position++ {
			out := s.play(failingAt(write.Tape, position, failure), write.with(authorization))
			findings := failedWriteFindings(write, position, failure, out)
			for _, problem := range append(findings, s.leaks(out)...) {
				problems = append(problems, fmt.Sprintf("on %s at request %d: %s", failure.name, position+1, problem))
			}
		}
	}
	return problems
}

// failingAt is the tape of a write whose request at position fails. The requests after it, such as the removal of a
// draft, are answered 404.
func failingAt(recorded []Exchange, position int, failure probe) *Tape {
	exchanges := slices.Clone(recorded[:position+1])
	failed := &exchanges[position]
	failed.Status, failed.Header, failed.failure = failure.answer.Status, failure.answer.Header, failure.answer.failure
	failed.JSON, failed.Text = nil, ""
	tape := NewTape(exchanges...)
	tape.after = &Exchange{Status: http.StatusNotFound}
	return tape
}

// failedWriteFindings checks a write whose request at position failed.
func failedWriteFindings(write WriteCase, position int, failure probe, out outcome) []string {
	if out.err == nil {
		return []string{"the failure is swallowed: the write is told as done"}
	}
	var told *core.ConnectorError
	if !errors.As(out.err, &told) {
		return []string{fmt.Sprintf("the error is a %T, not a *core.ConnectorError", out.err)}
	}
	findings := out.tape.Problems()
	commit := write.Tape[write.commit()]
	recorded := 0
	for _, exchange := range write.Tape[:position+1] {
		if exchange.Method == commit.Method && exchange.URL == commit.URL {
			recorded++
		}
	}
	if sent := out.tape.received(commit); sent > recorded {
		findings = append(findings, fmt.Sprintf("the request that commits the write was sent %d times, %d at most", sent, recorded))
	}
	if uncertain := core.WriteMayHaveLeft(out.err); position == write.commit() && uncertain != failure.uncertain {
		findings = append(findings, fmt.Sprintf("the write is told uncertain=%t, it is uncertain=%t", uncertain, failure.uncertain))
	}
	return findings
}
