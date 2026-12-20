package contracttest

import (
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/core"
)

//go:embed testdata
var recorded embed.FS

const (
	sampleName   = "sample"
	sampleRoot   = "https://api.example.com"
	sampleSecret = "synthetic-secret-value"
)

// faults is what a sample adapter does wrong. The zero value keeps the contract.
type faults struct {
	skipsPermit    bool // sends without reading the authorization
	checksLate     bool // checks the authorization after the first request
	swallows       bool // tells a failed call as a success
	insists        bool // sends a write again when it fails
	forgetsDoubt   bool // tells every failed write as certain
	leaksError     bool // quotes its token in its errors
	leaksLog       bool
	localHours     bool
	sendsUnchecked bool // sends the draft although it could not be read again
}

// sample is a small adapter of an imaginary provider: one mail to read, one to send in three requests.
type sample struct {
	core.ConnectorRead // nil: the suite calls only what its cases call
	client             *connectors.Client
	token              string
	faults             faults
}

func sampleFactory(wrong faults) connectors.Factory {
	return func(environment connectors.Environment) (core.ConnectorRead, error) {
		settings, err := connectors.LoadSettings(environment.Secrets, sampleName, "TOKEN")
		if err != nil {
			return nil, err
		}
		client, err := environment.NewClient(connectors.ClientOptions{Retry: connectors.DefaultReadRetry()})
		if err != nil {
			return nil, err
		}
		token, _ := settings.Get("TOKEN")
		return &sample{client: client, token: token, faults: wrong}, nil
	}
}

func (s *sample) Capabilities() core.ConnectorCapabilities {
	return core.ConnectorCapabilities{Source: sampleName, Label: "Sample", CanRead: true, CanWrite: true, CanSend: true}
}

func (s *sample) call(ctx context.Context, method, path string, body, out any) error {
	request := connectors.Request{Method: method, URL: sampleRoot + path, Credential: connectors.BearerCredential(s.token)}
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return err
		}
		request.Body = encoded
	}
	_, err := s.client.DoJSON(ctx, request, out)
	if s.faults.leaksLog {
		log.Printf("called %s with %s", path, s.token)
	}
	switch {
	case err == nil || s.faults.swallows:
		return nil
	case s.faults.leaksError:
		return &core.ConnectorError{Code: core.CodeExternal, Reason: "refused with " + s.token}
	}
	return err
}

func (s *sample) ReadMail(ctx context.Context, ref string) (core.SourceMessage, error) {
	var mail struct{ ID, Thread, At, Text string }
	if err := s.call(ctx, http.MethodGet, "/mails/"+ref, nil, &mail); err != nil {
		return core.SourceMessage{}, err
	}
	if s.faults.localHours {
		mail.At = "2026-01-15 10:30"
	}
	return core.SourceMessage{Ref: mail.ID, ChannelRef: mail.Thread, ReceivedAt: mail.At, Body: mail.Text}, nil
}

func (s *sample) SendChat(_ context.Context, authorization core.WriteAuthorization, message core.ChatMessageWrite) (core.WriteReceipt, error) {
	if err := authorization.Permit(core.PreflightActionMessage, message.ChatRef, nil); err != nil {
		return core.WriteReceipt{}, err
	}
	return core.WriteReceipt{}, &core.ConnectorError{Code: core.CodeExternal, Reason: "no chat here"}
}

func (s *sample) SendOwnerMail(ctx context.Context, authorization core.WriteAuthorization, mail core.OwnerMailWrite) (core.WriteReceipt, error) {
	permit := authorization.Permit(core.PreflightActionMail, core.WriteOwnerMailRef, nil)
	if permit != nil && !s.faults.skipsPermit && !s.faults.checksLate {
		return core.WriteReceipt{}, permit
	}
	draft := map[string]any{"to": []string{"sam@example.com"}, "subject": mail.Subject}
	var created struct{ ID string }
	if err := s.call(ctx, http.MethodPost, "/drafts", draft, &created); err != nil {
		return core.WriteReceipt{}, s.certain(err)
	}
	if permit != nil && s.faults.checksLate {
		return core.WriteReceipt{}, permit
	}
	if err := s.call(ctx, http.MethodGet, "/drafts/d-1", nil, nil); err != nil && !s.faults.sendsUnchecked {
		return core.WriteReceipt{}, err
	}
	err := s.call(ctx, http.MethodPost, "/drafts/d-1/send", nil, nil)
	if err != nil && s.faults.insists {
		err = s.call(ctx, http.MethodPost, "/drafts/d-1/send", nil, nil)
	}
	if err != nil && s.faults.forgetsDoubt {
		err = s.certain(err)
	}
	return core.WriteReceipt{Status: http.StatusAccepted}, err
}

// certain tells a failure as one that sent nothing: true of a draft, false of a send.
func (s *sample) certain(err error) error {
	return &core.ConnectorError{Code: core.CodeExternal, Reason: err.Error()}
}

var _ core.ConnectorWrite = (*sample)(nil)

func sampleSuite(t *testing.T, wrong faults) Suite {
	t.Helper()
	return Suite{
		Name: sampleName, Factory: sampleFactory(wrong),
		Settings: map[string]string{"TOKEN": sampleSecret}, SecretSettings: []string{"TOKEN"},
		Reads: []ReadCase{{
			Name: "mail",
			Tape: []Exchange{{Method: http.MethodGet, URL: sampleRoot + "/mails/m-1", Status: http.StatusOK,
				JSON: json.RawMessage(`{"id":"m-1","thread":"t-1","at":"2026-01-15T09:30:00Z","text":"Hello"}`)}},
			Call: func(ctx context.Context, connector core.ConnectorRead) (any, error) {
				return connector.ReadMail(ctx, "m-1")
			},
			Check: func(t *testing.T, value any) {
				if mail, ok := value.(core.SourceMessage); !ok || mail.Body != "Hello" {
					t.Errorf("got %+v", value)
				}
			},
		}},
		Writes: []WriteCase{{
			Name: "owner mail", Action: core.PreflightActionMail, TargetRef: core.WriteOwnerMailRef,
			Tape: LoadExchanges(t, recorded, "testdata/send_mail.json"),
			Call: func(ctx context.Context, connector core.ConnectorRead, authorization core.WriteAuthorization) (any, error) {
				writer, err := connectors.Ability[core.ConnectorWrite](connector, "", nil)
				if err != nil {
					return nil, err
				}
				return writer.SendOwnerMail(ctx, authorization, core.OwnerMailWrite{Subject: "Plan"})
			},
		}},
	}
}

func TestSuitePassesAnAdapterThatKeepsTheContract(t *testing.T) { Run(t, sampleSuite(t, faults{})) }

// TestSuiteFindsEveryFault is the proof that the suite is not blind: each fault alone is found, by the check meant to.
func TestSuiteFindsEveryFault(t *testing.T) {
	for _, c := range []struct {
		name  string
		wrong faults
		found string
	}{
		{"sends without an authorization", faults{skipsPermit: true}, "not refused by the guardrail"},
		{"checks the authorization too late", faults{checksLate: true}, "something left the machine"},
		{"swallows a failure", faults{swallows: true}, "the failure is swallowed"},
		{"sends a write twice", faults{insists: true}, "was sent 2 times"},
		{"tells a doubt as certain", faults{forgetsDoubt: true}, "told uncertain=false, it is uncertain=true"},
		{"shows a secret in an error", faults{leaksError: true}, "the error shows a secret"},
		{"shows a secret in the log", faults{leaksLog: true}, "the log shows a secret"},
		{"gives a local hour", faults{localHours: true}, "not a UTC ISO instant"},
		{"sends an unchecked draft", faults{sendsUnchecked: true}, "was sent 1 times, 0 at most"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if found := strings.Join(allProblems(sampleSuite(t, c.wrong)), "\n"); !strings.Contains(found, c.found) {
				t.Errorf("the fault is not found; the suite says:\n%s", found)
			}
		})
	}
}

// allProblems is everything Run would report.
func allProblems(suite Suite) []string {
	problems := suite.declarationProblems()
	for _, read := range suite.Reads {
		_, found := suite.recordedRead(read)
		problems = append(append(problems, found...), suite.failedReadProblems(read)...)
	}
	for _, write := range suite.Writes {
		_, found := suite.recordedWrite(write)
		problems = append(append(problems, found...), suite.unauthorizedProblems(write)...)
		problems = append(problems, suite.failedWriteProblems(write)...)
	}
	return problems
}

func TestSuiteRefusesACaseItCannotProve(t *testing.T) {
	suite := sampleSuite(t, faults{})
	suite.SecretSettings = append(suite.SecretSettings, "ABSENT")
	suite.Reads = nil
	write := suite.Writes[0]
	write.Tape = append([]Exchange(nil), write.Tape...)
	write.Tape[2].Commits = false
	suite.Writes = []WriteCase{write, {Name: "invisible", Action: write.Action, TargetRef: write.TargetRef, Call: write.Call}}
	found := strings.Join(allProblems(suite), "\n")
	for _, want := range []string{"ABSENT is too short", "no read case", "0 exchanges commit", "nothing shows this write"} {
		if !strings.Contains(found, want) {
			t.Errorf("%q is not said:\n%s", want, found)
		}
	}
	suite.Writes = nil
	if found := strings.Join(suite.declarationProblems(), "\n"); !strings.Contains(found, "no write case") {
		t.Errorf("a writing connector without a write case passes:\n%s", found)
	}
}

// TestSuiteLooksForTokens: the token of a connector that renews one is a secret, and so is the one it is renewed into.
func TestSuiteLooksForTokens(t *testing.T) {
	stored := core.ConnectorToken{Access: "synthetic-first-access", Refresh: "synthetic-first-refresh"}
	renewed := core.ConnectorToken{Access: "synthetic-second-access", Refresh: "synthetic-second-refresh"}
	suite := Suite{Name: sampleName, Token: &stored}
	for _, secret := range []string{stored.Access, stored.Refresh, renewed.Access, renewed.Refresh} {
		tokens := NewTokens(sampleName, stored)
		if err := tokens.WriteToken(context.Background(), sampleName, renewed); err != nil {
			t.Fatal(err)
		}
		out := outcome{tape: NewTape(), tokens: tokens, err: &core.ConnectorError{Reason: "refused with " + secret}}
		if found := suite.leaks(out); len(found) == 0 {
			t.Errorf("an error that quotes %q passes", secret)
		}
		out.err = &core.ConnectorError{Reason: "refused"}
		if found := suite.leaks(out); len(found) != 0 {
			t.Errorf("an error that quotes nothing: %v", found)
		}
	}
	suite.Token = &core.ConnectorToken{Access: "short"}
	suite.Factory = sampleFactory(faults{})
	if found := strings.Join(suite.declarationProblems(), "\n"); !strings.Contains(found, "token is too short") {
		t.Errorf("a token too short to be looked for passes:\n%s", found)
	}
}

func TestTapeIsStrict(t *testing.T) {
	exchange := Exchange{Method: http.MethodPost, URL: sampleRoot + "/a?x=1&y=2", RequestJSON: json.RawMessage(`{"a":1,"b":[2]}`), Status: 200}
	for name, c := range map[string]struct {
		method, url, body string
		answered          bool
	}{
		"the same request":     {http.MethodPost, sampleRoot + "/a?y=2&x=1", `{"b":[2],"a":1}`, true},
		"another method":       {http.MethodPut, sampleRoot + "/a?x=1&y=2", `{"a":1,"b":[2]}`, false},
		"another path":         {http.MethodPost, sampleRoot + "/b?x=1&y=2", `{"a":1,"b":[2]}`, false},
		"another query":        {http.MethodPost, sampleRoot + "/a?x=1", `{"a":1,"b":[2]}`, false},
		"another body":         {http.MethodPost, sampleRoot + "/a?x=1&y=2", `{"a":2,"b":[2]}`, false},
		"a body without order": {http.MethodPost, sampleRoot + "/a?x=1&y=2", `not JSON`, false},
	} {
		tape := NewTape(exchange)
		if answered := ask(t, tape, c.method, c.url, c.body); answered != c.answered || (len(tape.Problems()) == 0) != c.answered {
			t.Errorf("%s: answered %t, problems %v", name, answered, tape.Problems())
		}
	}
	tape := NewTape(exchange)
	if problems := tape.Problems(); len(problems) != 1 {
		t.Errorf("an exchange nobody asked for: %v", problems)
	}
	ask(t, tape, exchange.Method, exchange.URL, string(exchange.RequestJSON))
	if ask(t, tape, exchange.Method, exchange.URL, string(exchange.RequestJSON)) || len(tape.Problems()) != 1 {
		t.Errorf("a request past the end of the tape: %v", tape.Problems())
	}
}

// ask sends a request to a tape, and reports whether it was answered.
func ask(t *testing.T, tape *Tape, method, address, body string) bool {
	t.Helper()
	request, err := http.NewRequestWithContext(context.Background(), method, address, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	answer, err := tape.RoundTrip(request)
	if err != nil {
		return false
	}
	return answer.Body.Close() == nil
}

func TestRecordedExchangesHoldNoCredential(t *testing.T) {
	for data, accepted := range map[string]bool{
		`[{"method":"GET","url":"https://api.example.com/","status":200,"header":{"Retry-After":"1"}}]`:     true,
		`[{"method":"GET","url":"https://api.example.com/","status":200,"header":{"set-cookie":"x"}}]`:      false,
		`[{"method":"GET","url":"https://api.example.com/","status":200,"header":{"authorization":"x"}}]`:   false,
		`[{"method":"GET","url":"https://api.example.com/","status":200,"request_headers":{"Accept":"x"}}]`: false,
		`{}`: false,
	} {
		if _, err := decodeExchanges([]byte(data)); (err == nil) != accepted {
			t.Errorf("%s: %v", data, err)
		}
	}
}

func TestNormalizationProblems(t *testing.T) {
	message := core.SourceMessage{Ref: "m-1", ChannelRef: "c-1", ReceivedAt: "2026-01-15T09:30:00Z"}
	channel := core.SourceChannel{Ref: "c-1", Type: core.ChannelTypeChat1a1}
	good := core.Collection{Channels: []core.SourceChannel{channel}, Messages: []core.SourceMessage{message},
		Events:  []core.SourceEvent{{Ref: "e-1", Start: "2026-01-15T10:00:00Z", End: "2026-01-15T11:00:00Z", Change: core.EventNew}},
		Cursors: core.ConnectorCursors{"chats": json.RawMessage(`{"c-1":["2026-01-15T09:30:00Z"]}`)}}
	if problems := NormalizationProblems(good); len(problems) > 0 {
		t.Errorf("a normalized collection: %v", problems)
	}
	for name, alter := range map[string]func(*core.Collection){
		"an unknown channel type":   func(c *core.Collection) { c.Channels[0].Type = "chat" },
		"a channel given twice":     func(c *core.Collection) { c.Channels = append(c.Channels, c.Channels[0]) },
		"a message without channel": func(c *core.Collection) { c.Messages[0].ChannelRef = "c-2" },
		"an offset instant":         func(c *core.Collection) { c.Messages[0].ReceivedAt = "2026-01-15T10:30:00+01:00" },
		"unsorted messages": func(c *core.Collection) {
			earlier := c.Messages[0]
			earlier.ReceivedAt = "2026-01-15T09:00:00Z"
			c.Messages = append(c.Messages, earlier)
		},
		"a long body":        func(c *core.Collection) { c.Messages[0].Body = strings.Repeat("é", core.SourceBodyMaxRunes+1) },
		"an unknown change":  func(c *core.Collection) { c.Events[0].Change = "" },
		"a broken cursor":    func(c *core.Collection) { c.Cursors = core.ConnectorCursors{"chats": json.RawMessage(`{`)} },
		"a silent failure":   func(c *core.Collection) { c.FailedSections = []string{"mails"} },
		"hidden attachments": func(c *core.Collection) { c.Messages[0].Attachments = []core.SourceFile{{ID: "f-1"}} },
	} {
		collection := good
		collection.Channels = append([]core.SourceChannel(nil), good.Channels...)
		collection.Messages = append([]core.SourceMessage(nil), good.Messages...)
		collection.Events = append([]core.SourceEvent(nil), good.Events...)
		alter(&collection)
		if problems := NormalizationProblems(collection); len(problems) != 1 {
			t.Errorf("%s: %s", name, fmt.Sprint(problems))
		}
	}
}
