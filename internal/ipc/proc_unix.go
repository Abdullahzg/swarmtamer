//go:build !windows

package ipc

import (
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
)

// parentOf reads the parent pid from /proc (Linux). Elsewhere only the direct
// parent is known.
func parentOf(pid int) int {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return 0
	}
	// "pid (comm) state ppid ...": comm may contain spaces and brackets.
	s := string(b)
	i := strings.LastIndexByte(s, ')')
	if i < 0 {
		return 0
	}
	f := strings.Fields(s[i+1:])
	if len(f) < 2 {
		return 0
	}
	pp, _ := strconv.Atoi(f[1])
	return pp
}

// Ancestors returns the parent chain of this process, nearest first.
func Ancestors(limit int) []uint32 {
	var out []uint32
	pid := os.Getppid()
	for pid > 1 && len(out) < limit {
		out = append(out, uint32(pid))
		next := parentOf(pid)
		if next == pid {
			break
		}
		pid = next
	}
	return out
}

// SpawnDetached starts a background process in its own session, with output
// appended to logPath.
func SpawnDetached(exe string, args []string, logPath string) error {
	c := exec.Command(exe, args...)
	if f, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600); err == nil {
		defer f.Close()
		c.Stdout, c.Stderr = f, f
	}
	c.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := c.Start(); err != nil {
		return err
	}
	return c.Process.Release()
}

// Lock takes an exclusive lock on a file for the life of the returned handle.
// It fails at once when another process holds it.
func Lock(path string) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

// osRandom fills b from the operating system's random generator. (Not
// crypto/rand: see the package comment.)
func osRandom(b []byte) error {
	f, err := os.Open("/dev/urandom")
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = io.ReadFull(f, b)
	return err
}
