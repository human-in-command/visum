// The no-shell process runner of the external router (ported from `lanceur_reel` of
// `assistant/routeurs/commande.py`): the configured executable runs directly with an explicit argv —
// never through a shell — its stdin closed, both streams captured, a bound on its duration. The
// runner is injectable, so unit tests launch no process at all.

package router

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

// RunResult is one finished router command: its code and both captured streams.
type RunResult struct {
	Code   int
	Stdout string
	Stderr string
}

// Runner runs one router command with an explicit argv under a bound. The real runner is
// exec.CommandContext directly; tests inject a stand-in so no process is launched.
type Runner func(ctx context.Context, argv []string, timeout time.Duration) (RunResult, error)

// runReal runs argv without any shell, stdin from the null device, bounded by timeout.
func runReal(ctx context.Context, argv []string, timeout time.Duration) (RunResult, error) {
	if len(argv) == 0 {
		return RunResult{}, &core.AppError{Code: codeConfigInvalid, Reason: "missing router command setting"}
	}
	bounded, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(bounded, argv[0], argv[1:]...)
	cmd.Stdin = nil
	var stdoutBuf, stderrBuf bytes.Buffer
	cmd.Stdout = &stdoutBuf
	cmd.Stderr = &stderrBuf
	err := cmd.Run()
	if err == nil {
		return RunResult{Code: 0, Stdout: stdoutBuf.String(), Stderr: stderrBuf.String()}, nil
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return RunResult{}, ctxErr
	}
	if bounded.Err() != nil {
		return RunResult{}, &core.AppError{Code: codeExternal,
			Reason: fmt.Sprintf("router command %s timed out after %d s", argv[0], int(timeout.Seconds()))}
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return RunResult{Code: exitErr.ExitCode(), Stdout: stdoutBuf.String(), Stderr: stderrBuf.String()}, nil
	}
	if errors.Is(err, exec.ErrNotFound) || errors.Is(err, os.ErrNotExist) {
		return RunResult{}, &core.AppError{Code: codeExternal,
			Reason: "router command not found: " + argv[0]}
	}
	return RunResult{}, &core.AppError{Code: codeExternal,
		Reason: fmt.Sprintf("router command %s failed: %v", argv[0], err)}
}

var _ core.CommandRunner = commandRunnerAdapter{}

type commandRunnerAdapter struct{ run Runner }

func (a commandRunnerAdapter) Run(ctx context.Context, argv []string) (int, string, string, error) {
	result, err := a.run(ctx, argv, DefaultTimeoutSeconds*time.Second)
	if err != nil {
		return 0, "", "", err
	}
	return result.Code, result.Stdout, result.Stderr, nil
}
