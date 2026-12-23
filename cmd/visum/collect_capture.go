// How one collection pass answers: written to the call's output (`collect`), or kept for its caller (`watch`, which
// runs a pass per round and reports only the last one). One place decides, so a pass never knows who asked it.
package main

import (
	"context"
	"errors"
	"strings"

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

// refusePass answers a pass that read no account: a failure, with the exit code of the first account's error (7 for an
// account to connect again, 4 for an external system). A pass that read at least one account answers ok, with the
// accounts that failed in its warnings, so that a timer running it keeps the collection going.
func (c *collectCall) refusePass(failed []accountFailure) int {
	code := core.CodeExternal
	names := make([]string, 0, len(failed))
	for i, f := range failed {
		if i == 0 && f.code != "" {
			code = f.code
		}
		names = append(names, f.account+" : "+f.text)
	}
	reason := c.native.rt.tr.T("msg.services_collecte.no_account_read",
		core.StringParam("comptes", core.TruncateRunesPrefix(strings.Join(names, "; "), 250))) //nolint:misspell // internal param name
	return c.refuse(&core.AppError{Code: code, Reason: reason})
}

// refuse writes the failure of a pass: the envelope with --json, the error lines without.
func (c *collectCall) refuse(failure core.Failure) int {
	if c.capture != nil {
		c.capture.err = failure
		return failure.Exit()
	}
	return writeFailure(c.internal, failure, c.native.now, c.native.rt.loc, c.native.rt.tr, c.wantJSON, c.stdout, c.stderr)
}

// accountErrorCode is the stable code of the error that stopped the pass of an account before it ran.
func accountErrorCode(err error) string {
	var failure core.Failure
	if errors.As(err, &failure) {
		return failure.Block().Code
	}
	var connector *core.ConnectorError
	if errors.As(err, &connector) && connector.Code != "" {
		return connector.Code
	}
	return core.CodeExternal
}

// passErrorCode is the stable code of the error a pass answered, `code (family, exit N)`, with or without the stored
// prefix of a failed pass. Unknown text is external.
func passErrorCode(text string) string {
	code, _, _ := strings.Cut(strings.TrimPrefix(text, "ECHEC : "), " (") //nolint:misspell // stored pass error prefix
	if _, known := core.Lookup(strings.TrimSpace(code)); known {
		return strings.TrimSpace(code)
	}
	return core.CodeExternal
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
