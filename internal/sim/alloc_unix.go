//go:build !windows

package sim

import "syscall"

// allocChunk maps n anonymous bytes outside the Go heap so a failed allocation
// is an error we can report, not a runtime crash.
func allocChunk(n int) ([]byte, error) {
	return syscall.Mmap(-1, 0, n, syscall.PROT_READ|syscall.PROT_WRITE, syscall.MAP_ANON|syscall.MAP_PRIVATE)
}
