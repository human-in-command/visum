// How one collection pass answers: written to the call's output (`collect`), or kept for its caller (`watch`, which
// runs a pass per round and reports only the last one). One place decides, so a pass never knows who asked it.
package main

import (
	"errors"

	"github.com/human-in-command/visum/internal/core"
)

// collectCapture is the answer of a pass kept instead of written.
type collectCapture struct {
	data core.Value
	err  error
}

// errPassHandedOver is the failure of a pass that Python would answer, met in the middle of a watch.
var errPassHandedOver = errors.New("the pass is handed over to Python")

// succeed answers the pass: the report, or what the caller keeps of it.
func (c *collectCall) succeed(data core.Value) int {
	if c.capture != nil {
		c.capture.data = data
		return exitOK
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

// handOver gives the whole call to Python; a watch decided that before its first round, so a round never does.
func (c *collectCall) handOver() int {
	if c.capture != nil {
		c.capture.err = errPassHandedOver
		return exitUsage
	}
	return handToPython(c.native, c.v, c.stdout, c.stderr)
}
