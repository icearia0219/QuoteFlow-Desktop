// Package localinput reads local console input without echoing credentials.
package localinput

import (
	"io"
	"os"
	"strings"

	"golang.org/x/sys/windows"
)

// Do not accept redirected credentials or fall back to visible input.
func HiddenLine() (string, error) {
	handle := windows.Handle(os.Stdin.Fd())
	var old uint32
	if err := windows.GetConsoleMode(handle, &old); err != nil {
		return "", err
	}
	mode := (old | windows.ENABLE_LINE_INPUT | windows.ENABLE_PROCESSED_INPUT) &^ windows.ENABLE_ECHO_INPUT
	if err := windows.SetConsoleMode(handle, mode); err != nil {
		return "", err
	}
	defer windows.SetConsoleMode(handle, old)
	var buf [1024]uint16
	defer clear(buf[:])
	var n uint32
	if err := windows.ReadConsole(handle, &buf[0], uint32(len(buf)), &n, nil); err != nil {
		return "", err
	}
	if n == 0 || buf[n-1] != '\n' {
		return "", io.ErrUnexpectedEOF
	}
	return strings.TrimSuffix(strings.TrimSuffix(windows.UTF16ToString(buf[:n]), "\n"), "\r"), nil
}
