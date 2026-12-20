// Terminal-aware secret input on Windows (ported from `lire_entree` in `assistant/services_connexion.py`):
// disables console echo when stdin is a console, or reads the full stream otherwise.

//go:build windows

package platform

import (
	"bufio"
	"io"
	"os"
	"strings"

	"github.com/human-in-command/visum/internal/core"
	"golang.org/x/sys/windows"
)

// ReadSettingsInput reads KEY=VALUE settings from stdin, disabling echo when stdin is a console.
func ReadSettingsInput(stdin *os.File, prompt string, stderr io.Writer) (string, error) {
	if stdin == nil {
		return "", nil
	}
	h := windows.Handle(stdin.Fd())
	var mode uint32
	if err := windows.GetConsoleMode(h, &mode); err != nil {
		return core.ReadSettingsLines(stdin, false, prompt, stderr, nil)
	}
	if err := windows.SetConsoleMode(h, mode&^windows.ENABLE_ECHO_INPUT); err != nil {
		return "", err
	}
	defer func() {
		_ = windows.SetConsoleMode(h, mode)
	}()
	reader := bufio.NewReader(stdin)
	return core.ReadSettingsLines(stdin, true, prompt, stderr, func() (string, error) {
		line, rerr := reader.ReadString('\n')
		if stderr != nil {
			_, _ = io.WriteString(stderr, "\n")
		}
		return strings.TrimRight(line, "\r\n"), rerr
	})
}
