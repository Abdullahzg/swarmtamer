//go:build !windows

package rig

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/Abdullahzg/swarmtamer/internal/brand"
	"github.com/Abdullahzg/swarmtamer/internal/sample"
)

// tripMB is the watchdog's low-memory line on Linux: 1 GB.
func tripMB(int) int { return 1024 }

// raisePriority is a no-op here: raising priority needs privileges.
func raisePriority() {}

// needHost reports whether we run inside WSL, where the VM's memory comes
// out of the Windows host and the host must be checked too.
func needHost() bool {
	if runtime.GOOS != "linux" {
		return false
	}
	b, err := os.ReadFile("/proc/sys/kernel/osrelease")
	if err != nil {
		return false
	}
	s := strings.ToLower(string(b))
	return strings.Contains(s, "microsoft") || strings.Contains(s, "wsl")
}

// readHost asks Windows for its memory through WSL interop: our own Windows
// harness binary when the dev tool points at one (fast), else PowerShell.
func readHost() (HostReading, bool) {
	var hr HostReading
	if exe := os.Getenv(brand.Env("WIN_SIM")); exe != "" {
		if out, err := exec.Command(exe, "mem", "--json").Output(); err == nil &&
			json.Unmarshal(out, &hr) == nil && hr.TotalMB > 0 {
			return hr, true
		}
	}
	ps := "powershell.exe"
	if _, err := exec.LookPath(ps); err != nil {
		ps = "/mnt/c/Windows/System32/WindowsPowerShell/v1.0/powershell.exe"
	}
	out, err := exec.Command(ps, "-NoProfile", "-NonInteractive", "-Command",
		"$o=Get-CimInstance Win32_OperatingSystem; [int]($o.FreePhysicalMemory/1024); [int]($o.TotalVisibleMemorySize/1024); [int](100*($o.TotalVirtualMemorySize-$o.FreeVirtualMemory)/$o.TotalVirtualMemorySize)").Output()
	if err != nil {
		return hr, false
	}
	f := strings.Fields(string(out))
	if len(f) < 3 {
		return hr, false
	}
	hr.AvailMB, _ = strconv.Atoi(f[0])
	hr.TotalMB, _ = strconv.Atoi(f[1])
	c, _ := strconv.Atoi(f[2])
	hr.CommitPct = float64(c)
	return hr, hr.TotalMB > 0
}

// envMarked reports whether a process carries the run marker in its
// environment. Only our own user's processes are readable, which is the point.
func envMarked(pid uint32, run string) bool {
	if runtime.GOOS != "linux" {
		return false
	}
	b, err := os.ReadFile("/proc/" + strconv.Itoa(int(pid)) + "/environ")
	if err != nil {
		return false
	}
	key := []byte(brand.Env("SIM_RUN") + "=")
	for _, kv := range bytes.Split(b, []byte{0}) {
		if bytes.HasPrefix(kv, key) {
			return run == "" || string(kv[len(key):]) == run
		}
	}
	return false
}

// BootTime returns when this boot session started (unix seconds).
func BootTime() int64 {
	b, err := os.ReadFile("/proc/stat")
	if err != nil {
		return 0
	}
	for _, line := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(line, "btime ") {
			n, _ := strconv.ParseInt(strings.TrimSpace(line[6:]), 10, 64)
			return n
		}
	}
	return 0
}

// KillProc ends one process.
func KillProc(id sample.ProcID) error {
	return syscall.Kill(int(id.PID), syscall.SIGKILL)
}

func scopeCgroup(name string) string {
	out, err := exec.Command("systemctl", "--user", "show", "-p", "ControlGroup", "--value", name+".scope").Output()
	if err != nil {
		return ""
	}
	cg := strings.TrimSpace(string(out))
	if cg == "" {
		return ""
	}
	return filepath.Join("/sys/fs/cgroup", cg)
}

// CloseCage ends every process in the named cage. A cage that is already
// gone is not an error. Soft cages have no name to find: the marker kill
// covers them.
func CloseCage(name string) error {
	if dir := scopeCgroup(name); dir != "" {
		if os.WriteFile(filepath.Join(dir, "cgroup.kill"), []byte("1"), 0o644) == nil {
			return nil
		}
	}
	if _, err := exec.LookPath("systemctl"); err == nil {
		exec.Command("systemctl", "--user", "kill", "--signal=SIGKILL", name+".scope").Run()
	}
	return nil
}

// CageAlive reports whether the named cage still has processes.
func CageAlive(name string) bool {
	dir := scopeCgroup(name)
	if dir == "" {
		return false
	}
	b, err := os.ReadFile(filepath.Join(dir, "cgroup.procs"))
	return err == nil && len(bytes.TrimSpace(b)) > 0
}

func selfCreate() int64 {
	snap, err := sample.New().Sample()
	if err != nil {
		return 0
	}
	me := uint32(os.Getpid())
	for i := range snap.Procs {
		if snap.Procs[i].PID == me {
			return snap.Procs[i].Create
		}
	}
	return 0
}

func readInt(path string) (int64, bool) {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0, false
	}
	n, err := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
	return n, err == nil
}

func cgroupOf(pid int) string {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/cgroup")
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(line, "0::") {
			return filepath.Join("/sys/fs/cgroup", strings.TrimSpace(line[3:]))
		}
	}
	return ""
}

func oomKills(dir string) int {
	b, err := os.ReadFile(filepath.Join(dir, "memory.events"))
	if err != nil {
		return 0
	}
	for _, line := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(line, "oom_kill ") {
			n, _ := strconv.Atoi(strings.TrimSpace(line[9:]))
			return n
		}
	}
	return 0
}

// scopeOOMArgs keeps a cage running when one process inside it runs out of
// memory: only that process dies, as inside a Windows job. From systemd 253 a
// scope is stopped as a whole at the first out-of-memory kill unless
// OOMPolicy says otherwise. Older versions do not know the setting and never
// stopped the scope, so they get nothing.
func scopeOOMArgs(version int) []string {
	if version >= 253 {
		return []string{"-p", "OOMPolicy=continue"}
	}
	return nil
}

// systemdVersion is the major version of the systemd on this machine, or 0
// when it cannot be read.
func systemdVersion() int {
	out, err := exec.Command("systemctl", "--version").Output()
	if err != nil {
		return 0
	}
	return parseSystemdVersion(string(out))
}

// parseSystemdVersion reads the first line of `systemctl --version`, which
// looks like "systemd 255 (255.4-1ubuntu8.18)".
func parseSystemdVersion(s string) int {
	line, _, _ := strings.Cut(s, "\n")
	f := strings.Fields(line)
	if len(f) < 2 || f[0] != "systemd" {
		return 0
	}
	digits := f[1]
	for i, r := range digits {
		if r < '0' || r > '9' {
			digits = digits[:i]
			break
		}
	}
	n, _ := strconv.Atoi(digits)
	return n
}

// RunCage runs argv under a hard memory limit. On Linux with a systemd user
// session that is a transient scope with MemoryMax and no swap. Elsewhere (or
// with forceSoft) this process polices its descendants itself: when their
// total memory passes the limit it kills the largest one, the way the kernel
// would. This process stays outside the limit and is the scope root.
func RunCage(name string, limitMB, procs int, infoPath string, forceSoft bool, argv []string, stdout, stderr io.Writer) int {
	info := CageInfo{Name: name, Kind: "soft", PID: uint32(os.Getpid()), Create: selfCreate(), LimitMB: limitMB, Procs: procs}
	var c *exec.Cmd
	if _, err := exec.LookPath("systemd-run"); err == nil && runtime.GOOS == "linux" && !forceSoft {
		args := []string{"--user", "--scope", "--quiet", "--collect", "--unit=" + name,
			"-p", fmt.Sprintf("MemoryMax=%dM", limitMB), "-p", "MemorySwapMax=0",
			"-p", fmt.Sprintf("TasksMax=%d", procs*64)}
		args = append(args, scopeOOMArgs(systemdVersion())...)
		args = append(args, "--")
		c = exec.Command("systemd-run", append(args, argv...)...)
		info.Kind = "systemd-scope"
	} else {
		c = exec.Command(argv[0], argv[1:]...)
	}
	c.Stdin, c.Stdout, c.Stderr = os.Stdin, stdout, stderr
	if err := c.Start(); err != nil {
		fmt.Fprintln(stderr, "cage:", err)
		return ExitFail
	}
	done := make(chan error, 1)
	go func() { done <- c.Wait() }()

	var cg string
	if info.Kind == "systemd-scope" {
		// Prove the limit is really on. systemd-run moves itself into the
		// scope and then becomes the command.
		want := int64(limitMB) << 20
		ok := false
		for i := 0; i < 100 && !ok; i++ {
			cg = cgroupOf(c.Process.Pid)
			if strings.HasSuffix(cg, name+".scope") {
				if got, yes := readInt(filepath.Join(cg, "memory.max")); yes && got == want {
					ok = true
					break
				}
			}
			select {
			case err := <-done:
				// The command finished before we could look (or systemd-run failed).
				info.Done, info.Exit = true, exitCode(err)
				if infoPath != "" {
					WriteJSON(infoPath, info)
				}
				if info.Exit != 0 {
					fmt.Fprintln(stderr, "cage: command ended before the limit could be checked")
				}
				return info.Exit
			case <-time.After(20 * time.Millisecond):
			}
		}
		if !ok {
			c.Process.Kill()
			CloseCage(name)
			fmt.Fprintln(stderr, "cage: the memory limit did not take; refusing to run")
			return ExitUnsafe
		}
	}
	if infoPath != "" {
		if err := WriteJSON(infoPath, info); err != nil {
			c.Process.Kill()
			fmt.Fprintln(stderr, "cage:", err)
			return ExitFail
		}
	}

	var smp sample.Sampler
	if info.Kind == "soft" {
		smp = sample.New()
	}
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	var runErr error
loop:
	for {
		select {
		case runErr = <-done:
			break loop
		case <-tick.C:
			if cg != "" {
				if n, ok := readInt(filepath.Join(cg, "memory.peak")); ok {
					info.PeakMB = max(info.PeakMB, int(n>>20))
				} else if n, ok := readInt(filepath.Join(cg, "memory.current")); ok {
					info.PeakMB = max(info.PeakMB, int(n>>20))
				}
				info.OOMKill = max(info.OOMKill, oomKills(cg))
				continue
			}
			used, biggest := softUsage(smp, info.PID)
			info.PeakMB = max(info.PeakMB, int(used>>20))
			if used > uint64(limitMB)<<20 && biggest != nil {
				KillProc(biggest.ID())
				info.OOMKill++
			}
		}
	}
	info.Exit = exitCode(runErr)
	info.Done = true
	if infoPath != "" {
		WriteJSON(infoPath, info)
	}
	return info.Exit
}

// softUsage sums the memory of every descendant of root and finds the largest.
func softUsage(s sample.Sampler, root uint32) (uint64, *sample.Proc) {
	snap, err := s.Sample()
	if err != nil {
		return 0, nil
	}
	kids := map[uint32][]*sample.Proc{}
	for i := range snap.Procs {
		p := &snap.Procs[i]
		kids[p.PPID] = append(kids[p.PPID], p)
	}
	var total uint64
	var biggest *sample.Proc
	seen := map[uint32]bool{root: true}
	queue := []uint32{root}
	for len(queue) > 0 {
		pid := queue[0]
		queue = queue[1:]
		for _, p := range kids[pid] {
			if seen[p.PID] {
				continue
			}
			seen[p.PID] = true
			total += p.Mem
			if biggest == nil || p.Mem > biggest.Mem {
				biggest = p
			}
			queue = append(queue, p.PID)
		}
	}
	return total, biggest
}

func exitCode(err error) int {
	if err == nil {
		return 0
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return ee.ExitCode()
	}
	return -2
}
