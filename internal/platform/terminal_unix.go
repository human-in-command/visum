//go:build linux || darwin || freebsd || openbsd || netbsd

package platform

import (
	"bufio"
	"io"
	"os"
	"strings"

	"github.com/human-in-command/visum/internal/core"
	"golang.org/x/sys/unix"
)

func ReadSettingsInput(stdin *os.File, prompt string, stderr io.Writer) (string, error) {
	if stdin == nil {
		return "", nil
	}
	fd := int(stdin.Fd())
	old, err := unix.IoctlGetTermios(fd, ioctlReadTermios)
	if err != nil {
		return core.ReadSettingsLines(stdin, false, prompt, stderr, nil)
	}
	noEcho := *old
	noEcho.Lflag &^= unix.ECHO
	noEcho.Lflag |= unix.ICANON | unix.ISIG
	noEcho.Iflag |= unix.ICRNL
	if err := unix.IoctlSetTermios(fd, ioctlWriteTermios, &noEcho); err != nil {
		return "", err
	}
	defer func() {
		_ = unix.IoctlSetTermios(fd, ioctlWriteTermios, old)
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
