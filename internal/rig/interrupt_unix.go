//go:build !windows

package rig

import (
	"os/exec"
	"syscall"
)

// InterruptGroup sends Ctrl+C (SIGINT) to every process in group pid, as a
// terminal does when a person presses the keys.
func InterruptGroup(pid int) error { return syscall.Kill(-pid, syscall.SIGINT) }

// OwnConsole makes a command start in its own process group, so an interrupt
// sent to it reaches it and its children only.
func OwnConsole(c *exec.Cmd) { c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} }
