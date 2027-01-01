//go:build linux

package gpu

import (
	"os"
	"os/exec"
)

// findSmi returns where nvidia-smi is, or "".
func findSmi() string {
	if p, err := exec.LookPath("nvidia-smi"); err == nil {
		return p
	}
	// Inside WSL the tool is not always on the PATH.
	for _, p := range []string{"/usr/lib/wsl/lib/nvidia-smi", "/usr/bin/nvidia-smi"} {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	return ""
}

func hide(*exec.Cmd) {}
