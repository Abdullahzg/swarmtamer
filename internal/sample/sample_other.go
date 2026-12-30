//go:build !windows && !linux

package sample

import (
	"bytes"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// The generic sampler shells out to ps. It is used on macOS, which is
// experimental and untested on real hardware (no Mac was available).

type psSampler struct{}

// New returns the platform sampler.
func New() Sampler { return &psSampler{} }

func (s *psSampler) Track([]ProcID) {}

// Memory implements Sampler.
func (s *psSampler) Memory() (SysMem, error) { return ReadMem() }

// Clock is the wall clock. Start stamps come from ps's elapsed time rounded
// to two seconds, so they can be up to three seconds early.
func (s *psSampler) Clock() (now, step int64) { return time.Now().UnixNano(), int64(3 * time.Second) }

func (s *psSampler) Cwd(uint32) (string, error) { return "", ErrUnsupported }

// Same reports whether the pid in id still belongs to the process the
// identity was taken from, and whether a process with that pid is running.
// Start stamps from ps are good to about three seconds, so that is how close
// the two must be.
func Same(id ProcID) (same, running bool) {
	out, err := exec.Command("ps", "-o", "etime=,stat=", "-p", strconv.FormatUint(uint64(id.PID), 10)).Output()
	if err != nil {
		return false, false
	}
	f := strings.Fields(string(out))
	if len(f) == 0 {
		return false, false
	}
	d := time.Now().Add(-parseCPUTime(f[0])).UnixNano() - id.Create
	if d < 0 {
		d = -d
	}
	running = len(f) < 2 || !strings.HasPrefix(f[1], "Z")
	return d <= int64(3*time.Second), running
}

// ReadMem reads system memory through sysctl and vm_stat, best effort.
func ReadMem() (SysMem, error) {
	var m SysMem
	if out, err := exec.Command("sysctl", "-n", "hw.memsize").Output(); err == nil {
		m.Total, _ = strconv.ParseUint(strings.TrimSpace(string(out)), 10, 64)
	}
	if out, err := exec.Command("vm_stat").Output(); err == nil {
		page := uint64(4096)
		var free uint64
		for _, line := range strings.Split(string(out), "\n") {
			if i := strings.Index(line, "page size of "); i >= 0 {
				f := strings.Fields(line[i+13:])
				if len(f) > 0 {
					if v, err := strconv.ParseUint(f[0], 10, 64); err == nil {
						page = v
					}
				}
			}
			for _, key := range []string{"Pages free:", "Pages inactive:", "Pages purgeable:", "Pages speculative:"} {
				if strings.HasPrefix(line, key) {
					v, _ := strconv.ParseUint(strings.TrimSuffix(strings.TrimSpace(line[len(key):]), "."), 10, 64)
					free += v
				}
			}
		}
		m.Avail = free * page
	}
	return m, nil
}

func parseCPUTime(s string) time.Duration {
	// [[dd-]hh:]mm:ss[.cc]
	var days int64
	if i := strings.IndexByte(s, '-'); i >= 0 {
		days, _ = strconv.ParseInt(s[:i], 10, 64)
		s = s[i+1:]
	}
	parts := strings.Split(s, ":")
	var secs float64
	for _, p := range parts {
		v, _ := strconv.ParseFloat(p, 64)
		secs = secs*60 + v
	}
	return time.Duration((float64(days)*86400 + secs) * float64(time.Second))
}

func (s *psSampler) Sample() (*Snapshot, error) {
	now := time.Now()
	mem, _ := ReadMem()
	out, err := exec.Command("ps", "-axo", "pid=,ppid=,rss=,etime=,time=,command=").Output()
	if err != nil {
		return nil, err
	}
	var procs []Proc
	for _, line := range bytes.Split(out, []byte{'\n'}) {
		f := strings.Fields(string(line))
		if len(f) < 6 {
			continue
		}
		pid, err1 := strconv.ParseUint(f[0], 10, 32)
		ppid, err2 := strconv.ParseUint(f[1], 10, 32)
		rss, err3 := strconv.ParseUint(f[2], 10, 64)
		if err1 != nil || err2 != nil || err3 != nil {
			continue
		}
		elapsed := parseCPUTime(f[3])
		// Round the start time to the second so identity is stable across passes.
		create := now.Add(-elapsed).Truncate(2 * time.Second).UnixNano()
		cmd := strings.Join(f[5:], " ")
		path := f[5]
		name := path
		if i := strings.LastIndexByte(name, '/'); i >= 0 {
			name = name[i+1:]
		}
		procs = append(procs, Proc{
			PID: uint32(pid), PPID: uint32(ppid), Create: create,
			Name: name, Path: path, Cmdline: cmd,
			Mem: rss * 1024, CPU: parseCPUTime(f[4]),
		})
	}
	return &Snapshot{At: now, Clock: now.UnixNano(), Procs: procs, Mem: mem}, nil
}

// Uptime is not read on this platform.
func Uptime() time.Duration { return 0 }
