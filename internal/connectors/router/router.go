// Never through a shell; a failure carries no payload beyond the tool's truncated complaint.

package router

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/human-in-command/visum/internal/core"

	"github.com/human-in-command/visum/internal/connectors/bridge"
)

const (
	codeConfigInvalid = "config_invalide" //nolint:misspell // catalogue internal code
	codeExternal      = "externe"         //nolint:misspell // catalogue internal code
)

// DefaultTimeoutSeconds is the router delay when [routing] timeout_s says nothing.
const DefaultTimeoutSeconds = 15

const QueryPlaceholder = "{query}"

// routingSection is the [routing] configuration section.
const routingSection = core.SectionRouting

type CommandRouter struct {
	name            string
	command         []string
	projectsCommand []string
	timeout         time.Duration
	run             Runner
}

var _ core.ExternalRouter = (*CommandRouter)(nil)

type Option func(*CommandRouter)

// Nil keeps the real runner.
func WithRunner(run Runner) Option {
	return func(r *CommandRouter) {
		if run != nil {
			r.run = run
		}
	}
}

func WithTimeoutSeconds(seconds int) Option {
	return func(r *CommandRouter) {
		if seconds < 1 {
			seconds = 1
		}
		r.timeout = time.Duration(seconds) * time.Second
	}
}

// No shell ever sees the result.
func New(name, commandText, projectsText string, opts ...Option) (*CommandRouter, error) {
	if strings.TrimSpace(name) == "" {
		name = "commande"
	}
	router := &CommandRouter{name: name, timeout: DefaultTimeoutSeconds * time.Second, run: runReal}
	for _, opt := range opts {
		opt(router)
	}
	command, err := splitRouterCommand(commandText, core.KeyCommand)
	if err != nil {
		return nil, err
	}
	router.command = command
	projects, err := splitRouterCommand(projectsText, core.KeyProjectsCommand)
	if err != nil {
		return nil, err
	}
	router.projectsCommand = projects
	return router, nil
}

// NewFromConfig builds the named router from [routing]: `command`, `projects_command`, `timeout_s`.
func NewFromConfig(conf core.Config, name string, opts ...Option) (*CommandRouter, error) {
	commandText, _ := confValue(conf, core.KeyCommand)
	projectsText, _ := confValue(conf, core.KeyProjectsCommand)
	timeoutSeconds := DefaultTimeoutSeconds
	if raw, present := confValue(conf, core.KeyTimeoutS); present && raw != "" {
		seconds, err := strconv.Atoi(raw)
		if err != nil {
			return nil, &core.AppError{Code: codeConfigInvalid,
				Reason: fmt.Sprintf("invalid [routing] timeout_s setting: %q", raw)}
		}
		timeoutSeconds = seconds
	}
	opts = append([]Option{WithTimeoutSeconds(timeoutSeconds)}, opts...)
	return New(name, commandText, projectsText, opts...)
}

func confValue(conf core.Config, key string) (string, bool) {
	if conf == nil {
		return "", false
	}
	value, present := conf.Value(routingSection, key)
	if !present {
		return "", false
	}
	return strings.TrimSpace(value), true
}

func splitRouterCommand(text, key string) ([]string, error) {
	if strings.TrimSpace(text) == "" {
		return nil, nil
	}
	argv, err := bridge.SplitCommand(text)
	if err != nil {
		return nil, &core.AppError{Code: codeConfigInvalid,
			Reason: fmt.Sprintf("invalid [routing] %s setting (%s)", key, err.Error())}
	}
	if len(argv) == 0 {
		return nil, nil
	}
	return argv, nil
}

func (r *CommandRouter) Name() string { return r.name }

func cleanRouterQuery(query string) string {
	return strings.TrimSpace(strings.TrimLeftFunc(query, func(r rune) bool { return r == '-' || unicode.IsSpace(r) }))
}

// No shell quoting is involved anywhere.
func WithQuery(argv []string, query string) []string {
	query = cleanRouterQuery(query)
	out := make([]string, len(argv))
	replaced := false
	for i, arg := range argv {
		if arg == QueryPlaceholder {
			out[i] = query
			replaced = true
		} else {
			out[i] = arg
		}
	}
	if !replaced {
		out = append(out, query)
	}
	return out
}

func truncateRunes(s string, n int) string {
	runes := []rune(s)
	if len(runes) <= n {
		return s
	}
	return string(runes[:n])
}

func (r *CommandRouter) call(ctx context.Context, argv []string) (string, error) {
	result, err := r.run(ctx, argv, r.timeout)
	if err != nil {
		return "", err
	}
	if result.Code != 0 {
		detail := strings.TrimSpace(result.Stderr)
		if detail == "" {
			detail = strings.TrimSpace(result.Stdout)
		}
		detail = truncateRunes(detail, 200)
		if detail == "" {
			detail = fmt.Sprintf("exit %d", result.Code)
		}
		return "", &core.AppError{Code: codeExternal,
			Reason: fmt.Sprintf("router command %s failed: %s", argv[0], detail)}
	}
	return result.Stdout, nil
}

// (nil, false, nil) when no project command is set.
func (r *CommandRouter) Projects(ctx context.Context) ([]core.ExternalProject, bool, error) {
	if len(r.projectsCommand) == 0 {
		return nil, false, nil
	}
	output, err := r.call(ctx, r.projectsCommand)
	if err != nil {
		return nil, false, err
	}
	projects, err := core.ParseProjects(output)
	if err != nil {
		return nil, false, &core.AppError{Code: codeExternal,
			Reason: fmt.Sprintf("unreadable output from router command %s: %s", r.projectsCommand[0], truncateRunes(err.Error(), 200))}
	}
	return projects, true, nil
}

// A project-list failure only thins the candidates, as in the reference.
func (r *CommandRouter) WhoHandles(ctx context.Context, request core.RoutingRequest) (core.ExternalOutcome, error) {
	if len(r.command) == 0 {
		return core.ExternalOutcome{}, &core.AppError{Code: codeExternal,
			Reason: fmt.Sprintf("router “%s”: [routing] command is not set", r.name)}
	}
	var queries []string
	for _, query := range core.RoutingQueries(request) {
		if cleaned := cleanRouterQuery(query); cleaned != "" {
			queries = append(queries, cleaned)
		}
	}
	if len(queries) == 0 {
		return core.ExternalOutcome{}, &core.AppError{Code: codeExternal,
			Reason: fmt.Sprintf("router “%s”: nothing to ask (no topic label, message subject, text or topic of the person)", r.name)}
	}
	responses := make([]core.RoutingQueryAnswer, 0, len(queries))
	for _, query := range queries {
		argv := WithQuery(r.command, query)
		output, err := r.call(ctx, argv)
		if err != nil {
			return core.ExternalOutcome{}, err
		}
		matches, err := core.ParseWhoHandles(output)
		if err != nil {
			return core.ExternalOutcome{}, &core.AppError{Code: codeExternal,
				Reason: fmt.Sprintf("unreadable output from router command %s: %s", argv[0], truncateRunes(err.Error(), 200))}
		}
		responses = append(responses, core.RoutingQueryAnswer{Query: query, Matches: matches})
	}
	var projects []core.ExternalProject
	if listed, present, err := r.Projects(ctx); err == nil && present {
		projects = listed
	}
	outcome, _ := core.ExternalCandidates(responses, projects, r.name)
	outcome.Queries = queries
	outcome.RouterName = r.name
	return outcome, nil
}

// nil for the local base; the fallback name is "" when none stands.
// A dotted module name is refused: the Go binary loads no router module.
func Resolve(conf core.Config, run Runner) (core.ExternalRouter, string, string, error) {
	active, _ := confValue(conf, core.KeyRouter)
	if active == "" {
		active = "base"
	}
	repli, _ := confValue(conf, core.KeyFallback)
	if repli == "" {
		repli = "base"
	}
	fallback := repli
	if fallback == active {
		fallback = ""
	}
	if active == "base" {
		return nil, active, fallback, nil
	}
	commandText, hasCommand := confValue(conf, core.KeyCommand)
	if active == "commande" || hasCommand && commandText != "" {
		router, err := NewFromConfig(conf, active, WithRunner(run))
		if err != nil {
			return nil, active, fallback, err
		}
		return router, active, fallback, nil
	}
	if strings.Contains(active, ".") {
		return nil, active, fallback, &core.AppError{Code: codeConfigInvalid,
			Reason: fmt.Sprintf("router “%s”: module routers are not loaded by this binary; name a command router with [routing] command set", active)}
	}
	return nil, active, fallback, &core.AppError{Code: codeConfigInvalid,
		Reason: fmt.Sprintf("unknown router “%s”: base, commande, or a name with [routing] command set", active)}
}
