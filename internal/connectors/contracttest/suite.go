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

type Suite struct {
	Name     string
	Factory  connectors.Factory
	Settings map[string]string
	// Names the settings no error and no log may ever show. Their values must be long enough to be recognized.
	SecretSettings []string
	// Nil for the others. Neither it nor the token it renews into may ever show.
	Token *core.ConnectorToken
	// Config is empty by default.
	Config core.Config
	Reads  []ReadCase
	Writes []WriteCase
	// Effects must not move when a write is refused. Nil for an HTTP adapter, whose tape is counted.
	Effects func() int
}

type ReadCase struct {
	Name  string
	Tape  []Exchange
	Call  func(ctx context.Context, connector core.ConnectorRead) (any, error)
	Check func(t *testing.T, value any)
}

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

type outcome struct {
	value  any
	err    error
	tape   *Tape
	tokens *Tokens
	log    string
}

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
