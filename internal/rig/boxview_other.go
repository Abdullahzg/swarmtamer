//go:build !linux

package rig

import (
	"fmt"
	"io"
)

// BoxViewMain exists on Linux only.
func BoxViewMain(_ []string, _, stderr io.Writer) int {
	fmt.Fprintln(stderr, "boxview: Linux only")
	return ExitUsage
}
