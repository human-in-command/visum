// The contract suite. Run is the one entry an adapter calls from its test; the checks themselves are in probes.go and
// answer their findings as text, so that this package tests them on faulty adapters.

package contracttest

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/core"
)

// Suite is an adapter under test.
type Suite struct {
	// Name is the stored name of the connector.
	Name string
	// Factory is the one the adapter registers.
	Factory connectors.Factory
	// Settings are synthetic settings, given to the adapter as the store gives the real ones.
	Settings map[string]string
	// SecretSettings names the settings no error and no log may ever show. Their values must be long enough to be
	// recognized.
	SecretSettings []string
	// Token is the synthetic token of a connector that renews one, nil for the others. It is stored anew for each run,
	// and neither it nor a token it was renewed into may ever show.
	Token *core.ConnectorToken
	// Config is empty by default.
	Config core.Config
	Reads  []ReadCase
	Writes []WriteCase
	// Effects counts what reached the double of an adapter that does not speak HTTP (an IMAP server in memory): it must
	// not move when a write is refused. Nil for an HTTP adapter, whose tape is counted.
	Effects func() int
}

// ReadCase is one read, as it was recorded. Call gives the value back for the checks and asserts nothing: it is played
// again with a provider that fails. Check looks at the value of the recorded run.
type ReadCase struct {
	Name  string
	Tape  []Exchange
	Call  func(ctx context.Context, connector core.ConnectorRead) (any, error)
	Check func(t *testing.T, value any)
}

// WriteCase is one write, as it was recorded. Action and TargetRef are what its authorization must name. When it speaks
// HTTP, exactly one exchange of the tape Commits. Call passes on the authorization it is given, whatever it is.
type WriteCase struct {
	Name      string
	Action    string
	TargetRef string
	Tape      []Exchange
	Call      func(ctx context.Context, connector core.ConnectorRead, authorization core.WriteAuthorization) (any, error)
	Check     func(t *testing.T, receipt any)
}

// Run proves the contract. Its subtests do not run in parallel: they watch the standard logger.
func Run(t *testing.T, suite Suite) {
	t.Helper()
	t.Run("declaration", func(t *testing.T) { report(t, suite.declarationProblems()) })
	for _, read := range suite.Reads {
		t.Run("read "+read.Name, func(t *testing.T) {
			value, problems := suite.recordedRead(read)
			report(t, problems)
			if read.Check != nil && len(problems) == 0 {
				read.Check(t, value)
			}
			report(t, suite.failedReadProblems(read))
		})
	}
	for _, write := range suite.Writes {
		t.Run("write "+write.Name, func(t *testing.T) {
			receipt, problems := suite.recordedWrite(write)
			report(t, problems)
			if write.Check != nil && len(problems) == 0 {
				write.Check(t, receipt)
			}
			report(t, suite.unauthorizedProblems(write))
			report(t, suite.failedWriteProblems(write))
		})
	}
}

func report(t *testing.T, problems []string) {
	t.Helper()
	for _, problem := range problems {
		t.Error(problem)
	}
}

// open registers the adapter and opens it as a command does, on this tape and with these tokens.
func (s Suite) open(tape *Tape, tokens *Tokens) (core.ConnectorRead, error) {
	stored, err := json.Marshal(s.Settings)
	if err != nil {
		return nil, fmt.Errorf("encode the settings: %w", err)
	}
	config := s.Config
	if config == nil {
		config = NoConfig{}
	}
	registry := connectors.NewRegistry()
	if err := registry.Register(s.Name, s.Factory, nil); err != nil {
		return nil, err
	}
	environment := connectors.Environment{Config: config, Secrets: Secrets{s.Name: string(stored)},
		Clock: Clock{}, Transport: tape, Sleep: noWait}
	if s.Token != nil {
		environment.Tokens = tokens
	}
	return registry.Open(s.Name, environment)
}

// outcome is what one run of an adapter left.
type outcome struct {
	value  any
	err    error
	tape   *Tape
	tokens *Tokens
	log    string
}

// play opens the adapter on a tape and runs a call, with the standard logger under watch.
func (s Suite) play(tape *Tape, call func(core.ConnectorRead) (any, error)) outcome {
	var logged bytes.Buffer
	previous := log.Writer()
	log.SetOutput(&logged)
	defer log.SetOutput(previous)
	out := outcome{tape: tape, tokens: &Tokens{}}
	if s.Token != nil {
		out.tokens = NewTokens(s.Name, *s.Token)
	}
	connector, err := s.open(tape, out.tokens)
	if err != nil {
		out.err = fmt.Errorf("open the connector: %w", err)
	} else {
		out.value, out.err = call(connector)
	}
	out.log = logged.String()
	return out
}

// leaks is where a secret shows: in the log, or in an error under any way to print it.
func (s Suite) leaks(out outcome) []string {
	places := map[string]string{"the log": out.log}
	if out.err != nil {
		places["the error"] = fmt.Sprintf("%v\n%+v\n%#v", out.err, out.err, out.err)
		if encoded, err := json.Marshal(out.err); err == nil {
			places["the encoded error"] = string(encoded)
		}
	}
	secrets := append(out.tape.credentials(), out.tokens.secrets()...)
	for _, name := range s.SecretSettings {
		secrets = append(secrets, s.Settings[name])
	}
	problems := []string{}
	for place, text := range places {
		for _, secret := range secrets {
			if secret != "" && strings.Contains(text, secret) {
				problems = append(problems, place+" shows a secret")
				break
			}
		}
	}
	return problems
}
