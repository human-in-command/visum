// How one collection pass answers: written to the call's output (`collect`), or kept for its caller (`watch`, which
// runs a pass per round and reports only the last one). One place decides, so a pass never knows who asked it.
package main

import (
	"context"
	"errors"

	"github.com/human-in-command/visum/internal/connectors/notifier"
	"github.com/human-in-command/visum/internal/core"
)

// collectCapture is the answer of a pass kept instead of written.
type collectCapture struct {
	data core.Value
	err  error
}

// succeed answers the pass: the report, or what the caller keeps of it. A quiet pass (`--quiet`, the units pass it)
// writes one summary line instead of the full report; --json keeps the envelope a caller may parse.
func (c *collectCall) succeed(data core.Value) int {
	if c.capture != nil {
		c.capture.data = data
		return exitOK
	}
	if c.quiet && !c.wantJSON {
		return writeQuietSuccess(c, data)
	}
	return succeed(c.native, c.internal, data, c.warnings, c.wantJSON, c.stdout, c.stderr)
}

// failUsage refuses the pass with a usage reason.
func (c *collectCall) failUsage(reason string) int {
	if c.capture != nil {
		c.capture.err = errors.New(reason)
		return exitUsage
	}
	return failUsage(c.native, c.internal, reason, c.wantJSON, c.stdout, c.stderr)
}

// appFailure refuses the pass with the failure of the application.
func (c *collectCall) appFailure(err error) int {
	if c.capture != nil {
		c.capture.err = err
		return exitUsage
	}
	return writeAppFailure(c.native, c.internal, err, c.wantJSON, c.stdout, c.stderr)
}

// handOver refuses an unported connector or missing notifier natively without delegating to Python.
func (c *collectCall) handOver() int {
	code, detail := core.CollectHandover(c.handoverInput())
	if code == core.HandoverConnectorNotPorted {
		accounts := c.filteredAccounts()
		if len(accounts) > 1 {
			plan, pcode, done := c.plan(context.Background())
			if done {
				return pcode
			}
			return c.execute(context.Background(), plan)
		}
		var account *core.Compte
		if len(accounts) == 1 {
			account = &accounts[0]
		}
		if _, err := openConnector(c.native.db, c.registry, detail, account, c.environment()); err != nil {
			return c.appFailure(err)
		}
	}
	_, err := notifier.New(c.native.conf, notifier.Options{Translator: c.native.rt.tr,
		Host: wakeHost(c.native)})
	if err == nil {
		err = &core.AppError{Code: core.CodeConfigInvalid, Reason: "self-notes notification has no sender"}
	}
	return c.appFailure(err)
}
