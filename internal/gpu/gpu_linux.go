//go:build linux

package gpu

import "time"

// On Linux the cards are read with `nvidia-smi` (NVIDIA cards, also inside
// WSL). A run takes a moment and wakes a sleeping card, which is why a
// Source only reads while someone is looking.

// readEvery: a look runs nvidia-smi twice, a fifth of a second of work on
// the machine it was tried on. A view that redraws every second gets a new
// look every third.
const readEvery = 3 * time.Second

// Open returns ErrNone where nvidia-smi is not installed.
func Open() (Reader, error) {
	p := findSmi()
	if p == "" {
		return nil, ErrNone
	}
	return &smiReader{tool: smiTool{path: p}}, nil
}
