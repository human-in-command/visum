//go:build !windows

package bridge

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"testing"
)

func TestConfigureProcessGroup(t *testing.T) {
	cmd := exec.CommandContext(context.Background(), "true")
	ConfigureProcessGroup(cmd)
	if cmd.SysProcAttr == nil || !cmd.SysProcAttr.Setpgid || cmd.Cancel == nil {
		t.Fatalf("process group not configured: %+v", cmd.SysProcAttr)
	}
	if err := cmd.Cancel(); err != nil {
		t.Errorf("cancel before start = %v", err)
	}
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Cancel(); !errors.Is(err, os.ErrProcessDone) {
		t.Errorf("cancel of an ended group = %v", err)
	}
}
