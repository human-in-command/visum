// The external project-directory router (ported from `assistant/routeurs/commande.py` and the
// registry of `assistant/routeurs/registre.py`): an outer tool is asked who handles a request and
// what its projects are, JSON on stdout, by explicit argv — never a shell. The request replaces a
// `{query}` argument or is appended as one argument. Every failure answers as an external failure
// carrying no payload beyond the tool's own truncated complaint. It implements core.ExternalRouter;
// the store layer injects it optionally, nil keeping the local base alone.

package router

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"

	"github.com/human-in-command/visum/internal/connectors/bridge"
)

// The catalogue codes of a router failure, by their internal names.
const (
	codeConfigInvalid = "config_invalide" //nolint:misspell // catalogue internal code
	codeExternal      = "externe"         //nolint:misspell // catalogue internal code
)

// DefaultTimeoutSeconds is the router delay when [routage] delai_s says nothing. //nolint:misspell // configuration names, shared with Python
const DefaultTimeoutSeconds = 15

// QueryPlaceholder is the argument a routing query replaces (`{query}`).
const QueryPlaceholder = "{query}"

// routingSection is the [routage] configuration section. //nolint:misspell // configuration names, shared with Python
const routingSection = "routage" //nolint:misspell // configuration section name, shared with Python

// CommandRouter is the configured external router. It implements core.ExternalRouter.
type CommandRouter struct {
	name            string
	command         []string
	projectsCommand []string
	timeout         time.Duration
	run             Runner
}

var _ core.ExternalRouter = (*CommandRouter)(nil)

// Option customizes a CommandRouter at construction.
type Option func(*CommandRouter)

// WithRunner injects the process runner (nil keeps the real one).
func WithRunner(run Runner) Option {
	return func(r *CommandRouter) {
		if run != nil {
			r.run = run
		}
	}
}

// WithTimeoutSeconds bounds every call (at least one second).
func WithTimeoutSeconds(seconds int) Option {
	return func(r *CommandRouter) {
		if seconds < 1 {
			seconds = 1
		}
		r.timeout = time.Duration(seconds) * time.Second
	}
}

// New builds a router from its command texts: the who-handles command and the optional project-list
// command, each split POSIX-style into an argv (no shell ever sees the result).
func New(name, commandText, projectsText string, opts ...Option) (*CommandRouter, error) {
	if strings.TrimSpace(name) == "" {
		name = "commande"
	}
	router := &CommandRouter{name: name, timeout: DefaultTimeoutSeconds * time.Second, run: runReal}
	for _, opt := range opts {
		opt(router)
	}
	command, err := splitRouterCommand(commandText, "commande")
	if err != nil {
		return nil, err
	}
	router.command = command
	projects, err := splitRouterCommand(projectsText, "commande_projets")
	if err != nil {
		return nil, err
	}
	router.projectsCommand = projects
	return router, nil
}

// NewFromConfig builds the named router from [routage]: `commande`, `commande_projets`, `delai_s`. //nolint:misspell // configuration names, shared with Python
func NewFromConfig(conf core.Config, name string, opts ...Option) (*CommandRouter, error) {
	commandText, _ := confValue(conf, "commande")
	projectsText, _ := confValue(conf, "commande_projets")
	timeoutSeconds := DefaultTimeoutSeconds
	if raw, present := confValue(conf, "delai_s"); present && raw != "" {
		seconds, err := strconv.Atoi(raw)
		if err != nil {
			return nil, &core.AppError{Code: codeConfigInvalid,
				Reason: fmt.Sprintf("invalid [routage] delai_s setting: %q", raw)}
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
			Reason: fmt.Sprintf("invalid [routage] %s setting (%s)", key, err.Error())}
	}
	if len(argv) == 0 {
		return nil, nil
	}
	return argv, nil
}

// Name is the router name the answers carry.
func (r *CommandRouter) Name() string { return r.name }

// WithQuery puts one query into an argv (`avec_requete`): it replaces `{query}`, or is appended as
// a single argument. No shell quoting is involved anywhere.
func WithQuery(argv []string, query string) []string {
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

// Projects is the outer project list, or (nil, false, nil) when no project command is set.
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

// WhoHandles asks every query the request yields and makes candidates of the answers (the project
// list failure only thins them, as in the reference).
func (r *CommandRouter) WhoHandles(ctx context.Context, request core.RoutingRequest) (core.ExternalOutcome, error) {
	if len(r.command) == 0 {
		return core.ExternalOutcome{}, &core.AppError{Code: codeExternal,
			Reason: fmt.Sprintf("router “%s”: [routage] commande is not set", r.name)}
	}
	queries := core.RoutingQueries(request)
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

// Resolve is the registry read (`registre.actif` + `registre.repli`): the external router the
// configuration names (nil for the local base), the active router name, and the fallback name
// ("" when no fallback stands). A dotted module name is refused: the Go binary loads no router
// module — the named command router is the documented shape.
func Resolve(conf core.Config, run Runner) (core.ExternalRouter, string, string, error) {
	active, _ := confValue(conf, "routeur")
	if active == "" {
		active = "base"
	}
	repli, _ := confValue(conf, "repli")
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
	commandText, hasCommand := confValue(conf, "commande")
	if active == "commande" || hasCommand && commandText != "" {
		router, err := NewFromConfig(conf, active, WithRunner(run))
		if err != nil {
			return nil, active, fallback, err
		}
		return router, active, fallback, nil
	}
	if strings.Contains(active, ".") {
		return nil, active, fallback, &core.AppError{Code: codeConfigInvalid,
			Reason: fmt.Sprintf("router “%s”: module routers are not loaded by this binary; name a command router with [routage] commande set", active)}
	}
	return nil, active, fallback, &core.AppError{Code: codeConfigInvalid,
		Reason: fmt.Sprintf("unknown router “%s”: base, commande, or a name with [routage] commande set", active)}
}
