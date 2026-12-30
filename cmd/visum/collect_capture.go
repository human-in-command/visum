package main

import (
	"context"
	"errors"
	"strings"

	"github.com/human-in-command/visum/internal/connectors/notifier"
	"github.com/human-in-command/visum/internal/core"
)

type collectCapture struct {
	data core.Value
	err  error
}

// `--quiet` (the units pass it) writes one summary line; --json keeps the envelope a caller may parse.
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

func (c *collectCall) failUsage(reason string) int {
	if c.capture != nil {
		c.capture.err = errors.New(reason)
		return exitUsage
	}
	return failUsage(c.native, c.internal, reason, c.wantJSON, c.stdout, c.stderr)
}

func (c *collectCall) appFailure(err error) int {
	if c.capture != nil {
		c.capture.err = err
		return exitUsage
	}
	return writeAppFailure(c.native, c.internal, err, c.wantJSON, c.stdout, c.stderr)
}

// A pass that read at least one account answers ok, the failed ones in its warnings, so that a timer keeps
// collecting. None read: the exit code of the first account's error (7 connect again, 4 external system).
func (c *collectCall) refusePass(failed []accountFailure) int {
	return c.refuse(noAccountReadError(c.native.rt.tr, failed))
}

func noAccountReadError(tr *core.Translator, failed []accountFailure) *core.AppError {
	code := core.CodeExternal
	names := make([]string, 0, len(failed))
	for i, f := range failed {
		if i == 0 && f.code != "" {
			code = f.code
		}
		names = append(names, f.account+" : "+f.text)
	}
	reason := tr.T("msg.services_collecte.no_account_read",
		core.StringParam("comptes", core.TruncateRunesPrefix(strings.Join(names, "; "), 250))) //nolint:misspell // internal param name
	return &core.AppError{Code: code, Reason: reason}
}

func (c *collectCall) refuse(failure core.Failure) int {
	if c.capture != nil {
		c.capture.err = failure
		return failure.Exit()
	}
	return writeFailure(c.internal, failure, c.native.now, c.native.rt.loc, c.native.rt.tr, c.wantJSON, c.stdout, c.stderr)
}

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

// The text may carry the stored prefix of a failed pass. Unknown text is external.
func passErrorCode(text string) string {
	code, _, _ := strings.Cut(strings.TrimPrefix(text, "ECHEC : "), " (") //nolint:misspell // stored pass error prefix
	if _, known := core.Lookup(strings.TrimSpace(code)); known {
		return strings.TrimSpace(code)
	}
	return core.CodeExternal
}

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
