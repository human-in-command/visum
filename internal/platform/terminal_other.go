// Fallback settings input on platforms without termios or Windows console mode.

//go:build !linux && !darwin && !freebsd && !openbsd && !netbsd && !windows

package platform

import (
	"io"
	"os"

	"github.com/human-in-command/visum/internal/core"
)

// ReadSettingsInput reads KEY=VALUE settings from stdin as a plain stream.
func ReadSettingsInput(stdin *os.File, prompt string, stderr io.Writer) (string, error) {
	if stdin == nil {
		return "", nil
	}
	return core.ReadSettingsLines(stdin, false, prompt, stderr, nil)
}
