//go:build windows

package sample

import (
	"testing"
	"time"
)

// The real machine: the system's own memory is read, the fixed part is a
// part of it, and both are plausible against the machine's size.
func TestReadMemHasKernelMemory(t *testing.T) {
	m, err := ReadMem()
	if err != nil {
		t.Fatal(err)
	}
	if m.Kernel == 0 || m.KernelFixed == 0 || m.KernelFixed > m.Kernel || m.Kernel >= m.Total {
		t.Errorf("kernel %d MB, fixed %d MB, total %d MB", m.Kernel>>20, m.KernelFixed>>20, m.Total>>20)
	}
}

func TestUptime(t *testing.T) {
	if up := Uptime(); up < time.Second || up > 5*365*24*time.Hour {
		t.Errorf("uptime %s", up)
	}
}
