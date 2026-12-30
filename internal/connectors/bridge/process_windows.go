//go:build windows

package bridge

import "os/exec"

func ConfigureProcessGroup(*exec.Cmd) {}
