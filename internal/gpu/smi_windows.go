//go:build windows

package gpu

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/windows"
)

// findSmi returns where nvidia-smi is, or "". NVIDIA's driver puts it into
// the system folder (older drivers into a folder of their own), and only
// those copies are run: a program of that name elsewhere on the PATH is not.
func findSmi() string {
	var places []string
	if dir, err := windows.GetSystemDirectory(); err == nil {
		places = append(places, filepath.Join(dir, "nvidia-smi.exe"))
	}
	if dir, err := windows.KnownFolderPath(windows.FOLDERID_ProgramFiles, 0); err == nil {
		places = append(places, filepath.Join(dir, "NVIDIA Corporation", "NVSMI", "nvidia-smi.exe"))
	}
	for _, p := range places {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	return ""
}

// hide keeps a console window from flashing up when the governor, which has
// no console of its own, runs a console program.
func hide(c *exec.Cmd) {
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
}
