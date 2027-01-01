package router

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

type fakeRunner struct {
	calls   [][]string
	timeout time.Duration
	answers map[string]RunResult
	err     error
}

func (f *fakeRunner) run(_ context.Context, argv []string, timeout time.Duration) (RunResult, error) {
	f.calls = append(f.calls, append([]string{}, argv...))
	f.timeout = timeout
	if f.err != nil {
		return RunResult{}, f.err
	}
	for key, answer := range f.answers {
		if strings.Contains(strings.Join(argv, " "), key) {
			return answer, nil
		}
	}
	return RunResult{Code: 0, Stdout: `{"results": []}`}, nil
}

func testConf(pairs ...string) *core.INIFile {
	f := core.NewINI()
	for i := 0; i+1 < len(pairs); i += 2 {
		_ = f.Set(core.SectionRouting, pairs[i], pairs[i+1])
	}
	return f
}

func TestWhoHandlesWithQueryPlaceholder(t *testing.T) {
	fake := &fakeRunner{answers: map[string]RunResult{
		"who": {Code: 0, Stdout: `{"results": [{"display_name": "repo-a", "score": 4, "machines": [{"machine": "box", "online": true}]}]}`},
	}}
	router, err := New("outer-tool", "dirtool who {query} --json", "", WithRunner(fake.run))
	if err != nil {
		t.Fatal(err)
	}
	text := "river topic"
	outcome, err := router.WhoHandles(context.Background(), core.RoutingRequest{FreeText: &text})
	if err != nil {
		t.Fatal(err)
	}
	if len(fake.calls) != 1 || len(fake.calls[0]) != 4 || fake.calls[0][2] != "river topic" {
		t.Fatalf("argv with the query in place: %v", fake.calls)
	}
	if len(outcome.Candidates) != 1 || outcome.Candidates[0].Repo != "repo-a" || outcome.RouterName != "outer-tool" {
		t.Fatalf("outcome: %+v", outcome)
	}
	if len(outcome.Queries) != 1 || outcome.Queries[0] != "river topic" {
		t.Fatalf("queries: %v", outcome.Queries)
	}
}

func TestWhoHandlesAppendsQueryAndReadsProjects(t *testing.T) {
	fake := &fakeRunner{answers: map[string]RunResult{
		"projects": {Code: 0, Stdout: `{"items": [{"display_name": "repo-a", "id": 7,
			"presences": [{"machine": "box", "path": "/srv/r", "machine_online": true}],
			"active_agents": [{"handle": "agent@box", "machine": "box"}]}]}`},
		"who": {Code: 0, Stdout: `[{"display_name": "repo-a", "repository_id": 7, "score": 3}]`},
	}}
	router, err := New("outer-tool", "dirtool who", "dirtool projects", WithRunner(fake.run), WithTimeoutSeconds(9))
	if err != nil {
		t.Fatal(err)
	}
	topic := core.RoutingTopicRef{Slug: "river", Label: "River"}
	outcome, err := router.WhoHandles(context.Background(), core.RoutingRequest{Topic: &topic})
	if err != nil {
		t.Fatal(err)
	}
	if len(fake.calls) != 2 || fake.calls[0][2] != "River" {
		t.Fatalf("the query is appended as one argument, then projects: %v", fake.calls)
	}
	if fake.timeout != 9*time.Second {
		t.Fatalf("the bound travels: %v", fake.timeout)
	}
	if len(outcome.Candidates) != 1 || !outcome.Candidates[0].Qualified {
		t.Fatalf("made whole by the project list: %+v", outcome.Candidates)
	}
	if outcome.Candidates[0].Agent == nil || outcome.Candidates[0].Agent.Address == nil || *outcome.Candidates[0].Agent.Address != "agent@box" {
		t.Fatalf("agent from the directory: %+v", outcome.Candidates[0].Agent)
	}
}

func TestRouterFailures(t *testing.T) {
	ctx := context.Background()
	empty := core.RoutingRequest{}
	router, err := New("outer-tool", "", "", WithRunner((&fakeRunner{}).run))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := router.WhoHandles(ctx, empty); err == nil {
		t.Fatal("a missing command fails as external")
	}
	fake := &fakeRunner{answers: map[string]RunResult{"who": {Code: 3, Stderr: "boom happened"}}}
	router, err = New("outer-tool", "dirtool who", "", WithRunner(fake.run))
	if err != nil {
		t.Fatal(err)
	}
	text := "q"
	if _, err := router.WhoHandles(ctx, core.RoutingRequest{FreeText: &text}); err == nil || !strings.Contains(err.Error(), "boom happened") {
		t.Fatalf("a nonzero exit carries its complaint: %v", err)
	}
	if _, err := router.WhoHandles(ctx, core.RoutingRequest{}); err == nil {
		t.Fatal("nothing to ask fails as external")
	}
	broken := &fakeRunner{err: errors.New("launch refused")}
	router, err = New("outer-tool", "dirtool who", "", WithRunner(broken.run))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := router.WhoHandles(ctx, core.RoutingRequest{FreeText: &text}); err == nil {
		t.Fatal("a runner failure surfaces")
	}
	badJSON := &fakeRunner{answers: map[string]RunResult{"who": {Code: 0, Stdout: "not json"}}}
	router, err = New("outer-tool", "dirtool who", "", WithRunner(badJSON.run))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := router.WhoHandles(ctx, core.RoutingRequest{FreeText: &text}); err == nil {
		t.Fatal("unreadable output fails as external")
	}
	if _, err := New("x", "dirtool 'unterminated", ""); err == nil {
		t.Fatal("a malformed command setting is a config error")
	}
}

func TestWithQueryDropsLeadingDashes(t *testing.T) {
	for query, want := range map[string]string{
		"--config=/x": "config=/x",
		"-v":          "v",
		" - - topic":  "topic",
		"- \t-foo":    "foo",
		"river-topic": "river-topic",
	} {
		if argv := WithQuery([]string{"tool", "{query}"}, query); argv[1] != want {
			t.Errorf("%q: got %q, want %q", query, argv[1], want)
		}
	}
}

func TestWhoHandlesAsksNothingForDashes(t *testing.T) {
	fake := &fakeRunner{}
	router, err := New("outer-tool", "dirtool who", "", WithRunner(fake.run))
	if err != nil {
		t.Fatal(err)
	}
	text := "---"
	_, err = router.WhoHandles(context.Background(), core.RoutingRequest{FreeText: &text})
	if err == nil || !strings.Contains(err.Error(), "nothing to ask") {
		t.Fatalf("got %v", err)
	}
	if len(fake.calls) != 0 {
		t.Fatalf("the command is called: %v", fake.calls)
	}
}

func TestWithQueryAndResolve(t *testing.T) {
	argv := WithQuery([]string{"tool", "{query}", "--json"}, "two words")
	if len(argv) != 3 || argv[1] != "two words" {
		t.Fatalf("placeholder replaced whole: %v", argv)
	}
	argv = WithQuery([]string{"tool"}, "a;b $(rm) `x`")
	if len(argv) != 2 || argv[1] != "a;b $(rm) `x`" {
		t.Fatalf("a hostile query stays one inert argument: %v", argv)
	}
	fake := &fakeRunner{}
	external, active, fallback, err := Resolve(testConf("router", "mytool", "command", "dirtool who", "fallback", "base"), fake.run)
	if err != nil || external == nil || active != "mytool" || fallback != "base" {
		t.Fatalf("resolve named command router: %v %q %q (%v)", external, active, fallback, err)
	}
	external, active, _, err = Resolve(testConf(), fake.run)
	if err != nil || external != nil || active != "base" {
		t.Fatalf("default is the base: %v %q (%v)", external, active, err)
	}
	if _, _, _, err := Resolve(testConf("router", "some.module"), fake.run); err == nil {
		t.Fatal("a module router is refused, never imported")
	}
	if _, _, _, err := Resolve(testConf("router", "unknown-name"), fake.run); err == nil {
		t.Fatal("an unknown router is a config error")
	}
}
