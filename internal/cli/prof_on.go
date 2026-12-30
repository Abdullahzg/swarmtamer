//go:build prof

package cli

import (
	"fmt"
	"os"
	"runtime/pprof"

	"github.com/Abdullahzg/swarmtamer/internal/brand"
)

// startProfile writes a CPU profile of this process when the build has the
// "prof" tag and the CPUPROFILE variable names a file. Development only: the
// shipped binary is built without the tag and has none of this in it.
func startProfile() func() {
	path := os.Getenv(brand.Env("CPUPROFILE"))
	if path == "" {
		return func() {}
	}
	f, err := os.Create(fmt.Sprintf("%s.%d.prof", path, os.Getpid()))
	if err != nil {
		return func() {}
	}
	if pprof.StartCPUProfile(f) != nil {
		f.Close()
		return func() {}
	}
	return func() {
		pprof.StopCPUProfile()
		f.Close()
	}
}
