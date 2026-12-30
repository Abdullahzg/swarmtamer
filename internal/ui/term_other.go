//go:build !windows

package ui

import (
	"os"

	"golang.org/x/term"
)

// EnableANSI reports whether the file is a terminal that takes escape sequences.
func EnableANSI(f *os.File) bool {
	return term.IsTerminal(int(f.Fd())) && os.Getenv("TERM") != "dumb"
}
