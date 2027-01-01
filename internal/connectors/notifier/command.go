// Runs the owner's program without a shell, within a time limit.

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
	"github.com/human-in-command/visum/internal/platform"
)

var (
	ErrCommandNotFound = errors.New("wake command not found")
	ErrCommandTimeout  = errors.New("wake command timed out")
)

const pipeWaitDelay = time.Second

type CommandResult struct {
	Code   int
	Stdout string
	Stderr string
}

type CommandRunner func(ctx context.Context, argv []string, timeout time.Duration) (CommandResult, error)

type CommandNotifier struct {
	Conf core.Config
	Run  CommandRunner
	Tr   *core.Translator

	StripClientEnv bool
}

func (c *CommandNotifier) runner() CommandRunner {
	if c.Run != nil {
		return c.Run
	}
	return func(ctx context.Context, argv []string, timeout time.Duration) (CommandResult, error) {
		return runIn(ctx, c.env(os.Environ()), argv, timeout)
	}
}

func (c *CommandNotifier) env(environ []string) []string {
	if !c.StripClientEnv {
		return nil
	}
	return platform.KeyWakeEnv(environ)
}

func WakeArgv(conf core.Config, line string, tr *core.Translator) ([]string, error) {
	raw, _ := conf.Value("notification", core.KeyWakeupCommand)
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

type CommandOutcome struct {
	OK       bool
	Exited   bool
	Code     int
	TimedOut bool
	Detail   string
}

// A command that fails is a fact: false and its output, not an error.
func (c *CommandNotifier) Wake(ctx context.Context, text string) (bool, string, error) {
	outcome, err := c.Try(ctx, text)
	return outcome.OK, outcome.Detail, err
}

func (c *CommandNotifier) Try(ctx context.Context, text string) (CommandOutcome, error) {
	line, refused := core.WakeLine(text, c.Tr)
	if refused != "" {
		return CommandOutcome{Detail: refused}, nil
	}
	argv, err := WakeArgv(c.Conf, line, c.Tr)
	if err != nil {
		return CommandOutcome{}, err
	}
	raw, present := c.Conf.Value("notification", core.KeyTimeoutS)
	seconds, err := core.NotificationCommandDelay(raw, present, c.Tr)
	if err != nil {
		return CommandOutcome{}, err
	}
	res, err := c.runner()(ctx, argv, time.Duration(seconds)*time.Second)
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

func (c *CommandNotifier) failure(err error, program string, seconds int) string {
	switch {
	case errors.Is(err, ErrCommandNotFound):
		return c.Tr.T("msg.notification.wake_command_not_found", core.StringParam("commande", program))
	case errors.Is(err, ErrCommandTimeout):
		return c.Tr.T("msg.notification.wake_command_timeout", core.IntParam("delai", int64(seconds)))
	}
	return c.Tr.T("msg.notification.wake_command_not_started", core.StringParam("erreur", err.Error()))
}

func runIn(ctx context.Context, env, argv []string, timeout time.Duration) (CommandResult, error) {
	bounded, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(bounded, argv[0], argv[1:]...) // #nosec G204 -- configured by the owner, no shell
	bridge.ConfigureProcessGroup(cmd)
	cmd.Env = env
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
