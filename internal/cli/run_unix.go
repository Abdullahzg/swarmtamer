//go:build !windows

package cli

import (
	"fmt"
	"os/exec"
	"syscall"
)

func childCommand(argv []string) (*exec.Cmd, error) {
	path, err := exec.LookPath(argv[0])
	if err != nil {
		return nil, fmt.Errorf("%s: command not found", argv[0])
	}
	return exec.Command(path, argv[1:]...), nil
}

// signalOf returns the signal that ended the command, so the exit code can
// follow the shell convention (128 + signal).
func signalOf(ee *exec.ExitError) int {
	if ws, ok := ee.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
		return int(ws.Signal())
	}
	return 0
}
