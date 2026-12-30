package rig

import (
	"fmt"
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
)

var (
	kernel32          = windows.NewLazySystemDLL("kernel32.dll")
	procFreeConsole   = kernel32.NewProc("FreeConsole")
	procAttachConsole = kernel32.NewProc("AttachConsole")
)

// InterruptGroup presses "interrupt" on the console of process group pid, the
// way a person does with the keyboard. Windows only lets a program do that
// from inside the same console, so the caller must be a throwaway helper
// process: it leaves its own console and joins the target's. The event is
// Ctrl+Break, because Windows does not deliver a generated Ctrl+C to another
// process group; programs receive both the same way.
func InterruptGroup(pid int) error {
	procFreeConsole.Call()
	if r, _, err := procAttachConsole.Call(uintptr(pid)); r == 0 {
		return fmt.Errorf("cannot join the console of pid %d: %v", pid, err)
	}
	return windows.GenerateConsoleCtrlEvent(windows.CTRL_BREAK_EVENT, uint32(pid))
}

// OwnConsole makes a command start in its own hidden console and process
// group, so an interrupt sent to it reaches it and its children only.
func OwnConsole(c *exec.Cmd) {
	const createNewConsole = 0x00000010
	c.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createNewConsole | syscall.CREATE_NEW_PROCESS_GROUP, HideWindow: true}
}
