//go:build linux

package sample

import (
	"bytes"
	"os"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

const (
	userHZ       = 100 // clock ticks per second as exposed in /proc on every Linux
	tickNs       = int64(time.Second) / userHZ
	pssInterval  = 5 * time.Second
	pssPerSample = 64 // cap on smaps_rollup reads in one pass
)

type detail struct {
	name, path, cmd string
	gen             uint64
}

// pssEntry is what the last exact reading of a tracked process found: how
// much of its resident memory is counted to other processes (pages it shares
// with them). The exact reading is costly, so it is taken every few seconds;
// resident memory comes free with every sample. A process's memory is its
// resident memory now minus that shared part, so growth shows at once, and
// growth between two exact readings is taken to be the process's own, which
// errs on the high side. (The figure of the last exact reading used to be
// shown unchanged for 5 seconds: a job still growing was measured at what it
// had at the first look. DECISIONS.md D-062.)
type pssEntry struct {
	shared uint64
	at     time.Time
}

type linuxSampler struct {
	cache    map[ProcID]*detail
	gen      uint64
	lastN    int
	pageSize uint64
	track    map[ProcID]struct{}
	pss      map[ProcID]pssEntry
	statBuf  []byte
}

// New returns the platform sampler.
func New() Sampler {
	return &linuxSampler{
		cache:    make(map[ProcID]*detail, 512),
		pageSize: uint64(os.Getpagesize()),
		track:    map[ProcID]struct{}{},
		pss:      map[ProcID]pssEntry{},
		statBuf:  make([]byte, 4096),
	}
}

// bootClock reads the time since boot, the clock the kernel stamps a new
// process with (the starttime field of /proc/<pid>/stat).
//
// The stamps used to be turned into dates by adding the boot time from
// /proc/stat. That value is whole seconds and moves when the wall clock is
// set, so every process looked up to a second older than it was, by an amount
// that changed on every boot (measured in WSL: 953 to 958 ms). See D-021.
func bootClock() int64 {
	var ts unix.Timespec
	if err := unix.ClockGettime(unix.CLOCK_BOOTTIME, &ts); err == nil {
		return ts.Nano()
	}
	// Kernels older than 2.6.39 have no such clock; /proc/uptime is the same
	// reading to a hundredth of a second.
	if b, err := os.ReadFile("/proc/uptime"); err == nil {
		if f := strings.Fields(string(b)); len(f) > 0 {
			if v, err := strconv.ParseFloat(f[0], 64); err == nil {
				return int64(v * float64(time.Second))
			}
		}
	}
	return 1 // never zero: zero means "the wall clock" to a Snapshot
}

// Clock reads the time since boot. Start stamps are whole ticks of 10 ms.
func (s *linuxSampler) Clock() (now, step int64) { return bootClock(), tickNs }

// Same reports whether the pid in id still belongs to the process the
// identity was taken from, and whether a process with that pid is running
// (exists and is not a zombie). Nothing there at all is (false, false).
func Same(id ProcID) (same, running bool) {
	b, err := os.ReadFile("/proc/" + strconv.FormatUint(uint64(id.PID), 10) + "/stat")
	if err != nil {
		return false, false
	}
	rp := bytes.LastIndexByte(b, ')')
	if rp < 0 || rp+2 >= len(b) {
		return false, false
	}
	f := bytes.Fields(b[rp+2:])
	if len(f) < 20 {
		return false, false
	}
	start, err := strconv.ParseInt(string(f[19]), 10, 64)
	if err != nil {
		return false, false
	}
	running = f[0][0] != 'Z' && f[0][0] != 'X'
	return start*tickNs == id.Create, running
}

// Memory implements Sampler.
func (s *linuxSampler) Memory() (SysMem, error) { return ReadMem() }

// Track sets the processes whose shared part is read exactly (every 5 s each).
func (s *linuxSampler) Track(ids []ProcID) {
	next := make(map[ProcID]struct{}, len(ids))
	for _, id := range ids {
		next[id] = struct{}{}
	}
	s.track = next
	for id := range s.pss {
		if _, ok := next[id]; !ok {
			delete(s.pss, id)
		}
	}
}

// ReadMem reads system memory from /proc/meminfo and PSI when present.
func ReadMem() (SysMem, error) {
	b, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return SysMem{}, err
	}
	m := parseMeminfo(b)
	if p, err := os.ReadFile("/proc/pressure/memory"); err == nil {
		m.HasPSI = true
		for _, line := range strings.Split(string(p), "\n") {
			f := strings.Fields(line)
			if len(f) < 2 {
				continue
			}
			val, _ := strconv.ParseFloat(strings.TrimPrefix(f[1], "avg10="), 64)
			switch f[0] {
			case "some":
				m.PSISome10 = val
			case "full":
				m.PSIFull10 = val
			}
		}
	}
	return m, nil
}

func (s *linuxSampler) readStat(pid string) ([]byte, bool) {
	f, err := os.Open("/proc/" + pid + "/stat")
	if err != nil {
		return nil, false
	}
	n, err := f.Read(s.statBuf)
	f.Close()
	if err != nil || n == 0 {
		return nil, false
	}
	return s.statBuf[:n], true
}

// Sample walks /proc once. Path and command line are read once per new process.
func (s *linuxSampler) Sample() (*Snapshot, error) {
	now, clock := time.Now(), bootClock()
	mem, err := ReadMem()
	if err != nil {
		return nil, err
	}
	d, err := os.Open("/proc")
	if err != nil {
		return nil, err
	}
	names, err := d.Readdirnames(-1)
	d.Close()
	if err != nil {
		return nil, err
	}
	s.gen++
	out := make([]Proc, 0, s.lastN+32)
	pssReads := 0
	for _, name := range names {
		if name[0] < '0' || name[0] > '9' {
			continue
		}
		pid64, err := strconv.ParseUint(name, 10, 32)
		if err != nil {
			continue
		}
		st, ok := s.readStat(name)
		if !ok {
			continue
		}
		// Format: pid (comm) state ppid ... ; comm may contain spaces and ')'.
		lp := bytes.IndexByte(st, '(')
		rp := bytes.LastIndexByte(st, ')')
		if lp < 0 || rp < lp || rp+2 >= len(st) {
			continue
		}
		comm := string(st[lp+1 : rp])
		f := bytes.Fields(st[rp+2:])
		// f[0]=state f[1]=ppid f[11]=utime f[12]=stime f[17]=threads f[19]=starttime f[21]=rss
		if len(f) < 22 {
			continue
		}
		ppid, _ := strconv.ParseUint(string(f[1]), 10, 32)
		utime, _ := strconv.ParseInt(string(f[11]), 10, 64)
		stime, _ := strconv.ParseInt(string(f[12]), 10, 64)
		threads, _ := strconv.ParseUint(string(f[17]), 10, 32)
		start, _ := strconv.ParseInt(string(f[19]), 10, 64)
		rss, _ := strconv.ParseUint(string(f[21]), 10, 64)
		create := start * tickNs // since boot: the same for every observer
		id := ProcID{PID: uint32(pid64), Create: create}
		dt := s.cache[id]
		if dt == nil {
			dt = &detail{name: comm}
			// Name stays the kernel's comm: tools that set their process title
			// (node-based CLIs) are recognisable by it even when exe is "node".
			dt.path, dt.cmd = readDetails(name)
			s.cache[id] = dt
		}
		dt.gen = s.gen
		memBytes := rss * s.pageSize
		if _, tracked := s.track[id]; tracked {
			e, have := s.pss[id]
			if (!have || now.Sub(e.at) >= pssInterval) && pssReads < pssPerSample {
				if v, ok := readPSS(name); ok {
					e = pssEntry{at: now}
					if memBytes > v {
						e.shared = memBytes - v
					}
					s.pss[id] = e
					have = true
				}
				pssReads++
			}
			if have {
				memBytes -= min(memBytes, e.shared)
			}
		}
		out = append(out, Proc{
			PID:     uint32(pid64),
			PPID:    uint32(ppid),
			Create:  create,
			Name:    dt.name,
			Path:    dt.path,
			Cmdline: dt.cmd,
			Mem:     memBytes,
			CPU:     time.Duration(utime+stime) * (time.Second / userHZ),
			Threads: uint32(threads),
		})
	}
	if len(s.cache) > len(out) {
		for id, dt := range s.cache {
			if dt.gen != s.gen {
				delete(s.cache, id)
			}
		}
	}
	s.lastN = len(out)
	return &Snapshot{At: now, Clock: clock, Procs: out, Mem: mem}, nil
}

func readDetails(pid string) (path, cmd string) {
	path, _ = os.Readlink("/proc/" + pid + "/exe")
	path = strings.TrimSuffix(path, " (deleted)")
	b, err := os.ReadFile("/proc/" + pid + "/cmdline")
	if err != nil || len(b) == 0 {
		return path, ""
	}
	b = bytes.TrimRight(b, "\x00")
	args := strings.Split(string(b), "\x00")
	for i, a := range args {
		if a == "" || strings.ContainsAny(a, " \t\n\"") {
			args[i] = strconv.Quote(a)
		}
	}
	return path, strings.Join(args, " ")
}

func readPSS(pid string) (uint64, bool) {
	b, err := os.ReadFile("/proc/" + pid + "/smaps_rollup")
	if err != nil {
		return 0, false
	}
	for _, line := range bytes.Split(b, []byte{'\n'}) {
		if bytes.HasPrefix(line, []byte("Pss:")) {
			f := bytes.Fields(line[4:])
			if len(f) > 0 {
				v, err := strconv.ParseUint(string(f[0]), 10, 64)
				if err == nil {
					return v * 1024, true
				}
			}
		}
	}
	return 0, false
}

// Cwd reads the working directory link.
func (s *linuxSampler) Cwd(pid uint32) (string, error) {
	return os.Readlink("/proc/" + strconv.FormatUint(uint64(pid), 10) + "/cwd")
}

// Uptime is how long the system has been running.
func Uptime() time.Duration {
	b, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return 0
	}
	return parseUptime(b)
}
