// The `command` channel of the wake-up notifier (ported from `executer_commande` and `Commande` of
// `assistant/notification.py`): it runs the program the owner configured, without a shell and within a time limit, and
// tells what came of it.

package notifier

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/connectors/bridge"
	"github.com/human-in-command/visum/internal/core"
)

// The ways a wake command can fail to produce an exit code.
var (
	ErrCommandNotFound = errors.New("wake command not found")
	ErrCommandTimeout  = errors.New("wake command timed out")
)

// pipeWaitDelay bounds the wait for the pipes of a command that already exited.
const pipeWaitDelay = time.Second

// CommandResult is one finished wake command.
type CommandResult struct {
	Code   int
	Stdout string
	Stderr string
}

// CommandRunner runs argv directly, never through a shell, bounded by timeout. It answers ErrCommandNotFound or
// ErrCommandTimeout for those failures and another error when the process could not start. Tests inject a
// stand-in so no process is launched.
type CommandRunner func(ctx context.Context, argv []string, timeout time.Duration) (CommandResult, error)

// CommandNotifier wakes by running `[notification] commande_reveil` with the wake line as its last argument.
type CommandNotifier struct {
	Conf core.Config
	Run  CommandRunner
	Tr   *core.Translator
}

// WakeArgv is the argv of the wake command: the configured words, parsed the POSIX way, then the line
// (`argv_commande`).
func WakeArgv(conf core.Config, line string, tr *core.Translator) ([]string, error) {
	raw, _ := conf.Value("notification", "commande_reveil")
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, &core.AppError{Code: "config_invalid", Reason: tr.T("msg.notification.wake_command_missing")}
	}
	argv, err := bridge.SplitCommand(raw)
	if err != nil {
		return nil, &core.AppError{Code: "config_invalid",
			Reason: tr.T("msg.notification.wake_command_unreadable", core.StringParam("erreur", err.Error()))}
	}
	return append(argv, line), nil
}

// CommandOutcome is what one waited run of the wake command came to.
type CommandOutcome struct {
	OK       bool
	Exited   bool // the command gave an exit status
	Code     int
	TimedOut bool
	Detail   string
}

// Wake implements core.WakeupNotifier. A configuration error is an error; a command that fails is a fact
// (false and its output).
func (c *CommandNotifier) Wake(ctx context.Context, text string) (bool, string, error) {
	outcome, err := c.Try(ctx, text)
	return outcome.OK, outcome.Detail, err
}

// Try runs the wake command once and tells what came of it.
func (c *CommandNotifier) Try(ctx context.Context, text string) (CommandOutcome, error) {
	line, refused := core.WakeLine(text, c.Tr)
	if refused != "" {
		return CommandOutcome{Detail: refused}, nil
	}
	argv, err := WakeArgv(c.Conf, line, c.Tr)
	if err != nil {
		return CommandOutcome{}, err
	}
	raw, present := c.Conf.Value("notification", "delai_s")
	seconds, err := core.NotificationCommandDelay(raw, present, c.Tr)
	if err != nil {
		return CommandOutcome{}, err
	}
	run := c.Run
	if run == nil {
		run = runReal
	}
	res, err := run(ctx, argv, time.Duration(seconds)*time.Second)
	if err != nil {
		return CommandOutcome{TimedOut: errors.Is(err, ErrCommandTimeout),
			Detail: c.failure(err, argv[0], seconds)}, nil
	}
	out := strings.TrimSpace(res.Stdout + res.Stderr)
	if res.Code != 0 {
		return CommandOutcome{Exited: true, Code: res.Code,
			Detail: strings.TrimSpace(fmt.Sprintf("code %d : %s", res.Code, out))}, nil
	}
	return CommandOutcome{OK: true, Exited: true, Detail: out}, nil
}

// failure is the detail of a command that gave no exit code.
func (c *CommandNotifier) failure(err error, program string, seconds int) string {
	switch {
	case errors.Is(err, ErrCommandNotFound):
		return c.Tr.T("msg.notification.wake_command_not_found", core.StringParam("commande", program))
	case errors.Is(err, ErrCommandTimeout):
		return c.Tr.T("msg.notification.wake_command_timeout", core.IntParam("delai", int64(seconds)))
	}
	return c.Tr.T("msg.notification.wake_command_not_started", core.StringParam("erreur", err.Error()))
}

// runReal runs the command directly with the timeout as its bound.
func runReal(ctx context.Context, argv []string, timeout time.Duration) (CommandResult, error) {
	bounded, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(bounded, argv[0], argv[1:]...) // #nosec G204 -- configured by the owner, no shell
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	// A child the command leaves behind keeps the pipes open: without a wait delay, Run would wait for it with
	// no bound, past the timeout.
	cmd.WaitDelay = pipeWaitDelay
	err := cmd.Run()
	// ErrWaitDelay with a clean exit: the command succeeded and only a leftover child still holds the pipes.
	if err == nil || errors.Is(err, exec.ErrWaitDelay) && bounded.Err() == nil {
		return CommandResult{Stdout: stdout.String(), Stderr: stderr.String()}, nil
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return CommandResult{}, ctxErr
	}
	if bounded.Err() != nil {
		return CommandResult{}, ErrCommandTimeout
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return CommandResult{Code: exitErr.ExitCode(), Stdout: stdout.String(), Stderr: stderr.String()}, nil
	}
	if errors.Is(err, exec.ErrNotFound) || errors.Is(err, os.ErrNotExist) {
		return CommandResult{}, ErrCommandNotFound
	}
	return CommandResult{}, err //nolint:wrapcheck // the original cause is the detail the owner reads
}
