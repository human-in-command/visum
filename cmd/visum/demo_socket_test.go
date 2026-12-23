// `demo` writes files of whoever runs it: it is not run through the Visum socket, nor in client mode.

package main

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/ipc"
)

func TestDemoIsRefusedThroughTheSocket(t *testing.T) {
	for _, args := range [][]string{{"demo"}, {"--json", "demo"}, {"demo", "--reset"}} {
		var out, errs, log bytes.Buffer
		runner := childRunner{exe: "/bin/false", log: &log}
		code := runner.run(context.Background(), ipc.Request{Args: args}, &out, &errs)
		if code != exitUsage || !strings.Contains(out.String()+errs.String(), "demo") {
			t.Errorf("served %v: code=%d stdout=%q stderr=%q", args, code, out.String(), errs.String())
		}
		out.Reset()
		errs.Reset()
		if code := runClient("/tmp/nonexistent.sock", args, "visum", nil, &out, &errs); code != exitUsage {
			t.Errorf("client %v: code=%d stdout=%q stderr=%q", args, code, out.String(), errs.String())
		}
	}
}
