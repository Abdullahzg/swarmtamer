//go:build !windows && !linux

package gpu

const readEvery = 0

// Open reports that nothing can be read on this system.
func Open() (Reader, error) { return nil, ErrNone }
