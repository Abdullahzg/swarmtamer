// Package rig is the test safety rig: the memory cage, the independent
// watchdog, the run marker scan and the "nothing left behind" check. It is
// used only by the test harness and by `demo`; nothing here runs in normal use.
package rig

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/Abdullahzg/swarmtamer/internal/brand"
	"github.com/Abdullahzg/swarmtamer/internal/sample"
)

// Safety limits from Section 3 of the spec. They are constants on purpose.
const (
	StressPreflightMB = 6 * 1024 // S2: host available needed before any stress run
	StressCageMaxMB   = 5 * 1024 // S1: stress cage upper bound
	StressHostKeepMB  = 3500     // S1: stress cage <= available - this
	// S1: the one capacity test (T-CAP-01) gets a cage of available - this.
	CapacityHostKeepMB = 2500
	CageHardMaxMB      = 6 * 1024         // S1: never above
	MaxRunLife         = 10 * time.Minute // S6: continuous stress limit
	HeartbeatEvery     = 2 * time.Second
	watchdogStale      = 10 * time.Second // the watchdog acts before sims notice (15 s)
)

// Exit codes of the harness commands.
const (
	ExitOK      = 0
	ExitFail    = 1
	ExitUsage   = 2
	ExitTripped = 3
	ExitUnsafe  = 4 // a preflight refused to start
)

// Aborted is written as ABORTED.json when the watchdog ends a run.
type Aborted struct {
	Run          string    `json:"run"`
	Reason       string    `json:"reason"`
	At           time.Time `json:"at"`
	AvailMB      int       `json:"avail_mb"`
	CommitPct    float64   `json:"commit_pct"`
	SwapGrowthMB int       `json:"swap_growth_mb"`
	Killed       []uint32  `json:"killed"`
	CageClosed   bool      `json:"cage_closed"`
	ReactMs      int64     `json:"react_ms"`
}

// WatchdogStatus is written as watchdog.json when the watchdog exits.
type WatchdogStatus struct {
	Run            string    `json:"run"`
	Started        time.Time `json:"started"`
	Ended          time.Time `json:"ended"`
	Ticks          int       `json:"ticks"`
	MinAvailMB     int       `json:"min_avail_mb"` // trip line
	MaxCommitPct   float64   `json:"max_commit_pct"`
	LowestAvailMB  int       `json:"lowest_avail_mb"`
	HighestCommit  float64   `json:"highest_commit_pct"`
	MaxSwapGrowMB  int       `json:"max_swap_growth_mb"`
	Tripped        bool      `json:"tripped"`
	Reason         string    `json:"reason,omitempty"`
	WorstTickGapMs int64     `json:"worst_tick_gap_ms"`
	// Inside WSL: the Windows host's available memory (last and lowest seen).
	LowestHostAvailMB int `json:"host_avail_mb,omitempty"`
	LowestHostSeenMB  int `json:"lowest_host_avail_mb,omitempty"`
}

// CageInfo is written by the cage process so the runner can find it.
type CageInfo struct {
	Name    string `json:"name"`
	Kind    string `json:"kind"` // job | systemd-scope | soft
	PID     uint32 `json:"pid"`
	Create  int64  `json:"create"`
	LimitMB int    `json:"limit_mb"`
	Procs   int    `json:"procs"`
	Done    bool   `json:"done"`
	Exit    int    `json:"exit"`
	PeakMB  int    `json:"peak_mb"`
	OOMKill int    `json:"oom_kills"`
}

// WriteJSON writes v atomically.
func WriteJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// ReadJSON reads a file written by WriteJSON.
func ReadJSON(path string, v any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

// RepoTmp returns the repository's .tmp directory (safety rule S9: tests
// write only there). It walks up from the working directory to go.mod.
func RepoTmp() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			p := filepath.Join(dir, ".tmp")
			return p, os.MkdirAll(p, 0o755)
		}
		up := filepath.Dir(dir)
		if up == dir {
			return "", fmt.Errorf("no go.mod above %s", dir)
		}
		dir = up
	}
}

// NewRunID returns a short unique run id.
func NewRunID(prefix string) string {
	return fmt.Sprintf("%s-%s-%d", prefix, time.Now().Format("150405"), os.Getpid())
}

// RunDir creates and returns .tmp/runs/<id>.
func RunDir(id string) (string, error) {
	tmp, err := RepoTmp()
	if err != nil {
		return "", err
	}
	p := filepath.Join(tmp, "runs", id)
	return p, os.MkdirAll(p, 0o755)
}

// Heartbeat keeps a file fresh until stop is called. Every sim process exits
// when the file goes stale (S7), so a dead runner cannot leave load behind.
func Heartbeat(path string) (stop func()) {
	touch := func() {
		now := time.Now()
		if err := os.Chtimes(path, now, now); err != nil {
			os.WriteFile(path, []byte(now.Format(time.RFC3339)), 0o644)
		}
	}
	touch()
	done := make(chan struct{})
	go func() {
		t := time.NewTicker(HeartbeatEvery)
		defer t.Stop()
		for {
			select {
			case <-done:
				return
			case <-t.C:
				touch()
			}
		}
	}()
	var once sync.Once
	return func() { once.Do(func() { close(done) }) }
}

func baseName(p *sample.Proc) string {
	n := p.Path
	if n == "" {
		n = p.Name
	}
	if i := strings.LastIndexAny(n, `/\`); i >= 0 {
		n = n[i+1:]
	}
	return strings.TrimSuffix(strings.ToLower(n), ".exe")
}

// ours reports whether a process is one of our own binaries.
func ours(p *sample.Proc) bool {
	b := baseName(p)
	if b == brand.Name {
		// The owner's real governor may be running on this machine. Only a
		// copy started by a test (it carries a run label) is ours to end.
		return strings.Contains(p.Cmdline, "--run ") || strings.Contains(p.Cmdline, "__sim")
	}
	// Linux comm is cut at 15 characters.
	return b == brand.SimName || (len(b) == 15 && strings.HasPrefix(brand.SimName, b))
}

// lineage returns this process and all its ancestors.
func lineage(procs []sample.Proc) map[uint32]bool {
	by := make(map[uint32]*sample.Proc, len(procs))
	for i := range procs {
		by[procs[i].PID] = &procs[i]
	}
	out := map[uint32]bool{}
	pid := uint32(os.Getpid())
	for i := 0; i < 64 && pid != 0 && !out[pid]; i++ {
		out[pid] = true
		p := by[pid]
		if p == nil {
			break
		}
		pid = p.PPID
	}
	return out
}

// Marked returns every process carrying the run marker: a sim process whose
// command line has `--run <id>`, or (Linux) whose environment has the marker.
// An empty run matches any marked sim process.
func Marked(snap *sample.Snapshot, run string) []sample.Proc {
	var re *regexp.Regexp
	if run != "" {
		re = regexp.MustCompile(`--run[= ]"?` + regexp.QuoteMeta(run) + `("|\s|$)`)
	} else {
		re = regexp.MustCompile(`--run[= ]`)
	}
	mine := lineage(snap.Procs)
	var out []sample.Proc
	for i := range snap.Procs {
		p := &snap.Procs[i]
		if mine[p.PID] {
			continue
		}
		if (ours(p) && re.MatchString(p.Cmdline)) || envMarked(p.PID, run) {
			out = append(out, *p)
		}
	}
	return out
}

// Survivors returns every process of ours other than the caller and its
// ancestors (safety rule S8). keep lists pids that are allowed to be alive.
func Survivors(snap *sample.Snapshot, keep ...uint32) []sample.Proc {
	bin := ""
	if tmp, err := RepoTmp(); err == nil {
		bin = filepath.Join(filepath.Dir(tmp), "bin")
	}
	return survivors(snap, bin, keep...)
}

func survivors(snap *sample.Snapshot, bin string, keep ...uint32) []sample.Proc {
	mine := lineage(snap.Procs)
	for _, k := range keep {
		mine[k] = true
	}
	by := make(map[uint32]*sample.Proc, len(snap.Procs))
	for i := range snap.Procs {
		by[snap.Procs[i].PID] = &snap.Procs[i]
	}
	var out []sample.Proc
	for i := range snap.Procs {
		p := &snap.Procs[i]
		if !mine[p.PID] && (ours(p) || envMarked(p.PID, "") || stray(p, by, bin)) {
			out = append(out, *p)
		}
	}
	return out
}

var reGovernorCmd = regexp.MustCompile(`(^|["\s])daemon(\s|$)`)

// stray reports a command of the governor binary that a test started and
// never saw return: the binary is the one in this repository's bin folder,
// whatever started it is gone, and it is not a governor. On Windows nothing
// else marks such a process (its run label is in its environment, which
// cannot be read there). On 2026-12-29 a `top --tree` whose test had timed
// out ran on for 35 minutes, unseen by this check.
//
// Left alone on purpose: a governor without a run label (it may be the
// owner's own), a command whose parent is alive (the owner may be trying the
// build in a terminal), and a copy of the binary from anywhere else.
func stray(p *sample.Proc, by map[uint32]*sample.Proc, bin string) bool {
	if bin == "" || baseName(p) != brand.Name {
		return false
	}
	from := p.Path != "" && strings.EqualFold(filepath.Dir(p.Path), bin)
	if !from {
		// The path of a process is not always known; its command line starts
		// with the program it was started as.
		c := strings.ToLower(strings.TrimLeft(p.Cmdline, `"`))
		from = strings.HasPrefix(c, strings.ToLower(bin)+string(filepath.Separator))
	}
	if !from || reGovernorCmd.MatchString(p.Cmdline) {
		return false
	}
	// A parent that is younger than the process is another program that was
	// given the dead parent's pid.
	parent := by[p.PPID]
	return parent == nil || parent.Create > p.Create
}

// WaitClean waits up to d for no survivors, then returns what is left.
func WaitClean(d time.Duration, keep ...uint32) []sample.Proc {
	s := sample.New()
	deadline := time.Now().Add(d)
	for {
		snap, err := s.Sample()
		if err != nil {
			return nil
		}
		left := Survivors(snap, keep...)
		if len(left) == 0 || time.Now().After(deadline) {
			return left
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// KillMarked kills every marked process and returns the pids it killed.
func KillMarked(s sample.Sampler, run string) []uint32 {
	var killed []uint32
	for pass := 0; pass < 3; pass++ {
		snap, err := s.Sample()
		if err != nil {
			break
		}
		list := Marked(snap, run)
		if len(list) == 0 {
			break
		}
		for i := range list {
			if KillProc(list[i].ID()) == nil {
				killed = append(killed, list[i].PID)
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	return killed
}

// HostReading is the memory state of the Windows host as seen from inside
// WSL. The VM's memory comes out of Windows, so both must be safe.
type HostReading struct {
	AvailMB   int     `json:"avail_mb"`
	TotalMB   int     `json:"total_mb"`
	CommitPct float64 `json:"commit_pct"`
}

// LineMB is the Windows watchdog line for that host.
func (h HostReading) LineMB() int { return max(1536, h.TotalMB/10) }

// Headroom is the memory picture a preflight decides on. Inside WSL it is the
// tighter of the VM and the Windows host.
type Headroom struct {
	AvailMB int    // lowest available memory of the machines involved
	RoomMB  int    // lowest distance to a watchdog line
	Note    string // which machine is the tight one
	Host    *HostReading
}

// ReadHeadroom reads this machine and, inside WSL, the Windows host.
func ReadHeadroom() (Headroom, error) {
	m, err := sample.ReadMem()
	if err != nil {
		return Headroom{}, err
	}
	h := Headroom{AvailMB: int(m.Avail >> 20), Note: "this machine"}
	h.RoomMB = h.AvailMB - DefaultTripMB(m)
	if needHost() {
		hr, ok := readHost()
		if !ok {
			return h, fmt.Errorf("inside WSL but the Windows host's memory could not be read; refusing to guess")
		}
		h.Host = &hr
		if hr.AvailMB < h.AvailMB {
			h.AvailMB, h.Note = hr.AvailMB, "the Windows host"
		}
		if room := hr.AvailMB - hr.LineMB(); room < h.RoomMB {
			h.RoomMB, h.Note = room, "the Windows host"
		}
	}
	return h, nil
}

// StressCageMB applies safety rules S1 and S2 to a wanted stress cage size.
// It returns 0 and a reason when a stress run must not start.
func StressCageMB(h Headroom, wantMB int) (int, string) {
	if h.AvailMB < StressPreflightMB {
		return 0, fmt.Sprintf("%s has %d MB available; a stress run needs %d MB (safety rule S2). Close some apps and try again.", h.Note, h.AvailMB, StressPreflightMB)
	}
	limit := min(StressCageMaxMB, h.AvailMB-StressHostKeepMB, CageHardMaxMB)
	if wantMB <= 0 || wantMB > limit {
		wantMB = limit
	}
	return wantMB, ""
}

// CapacityCageMB applies safety rules S1 and S2 to the one capacity test
// (T-CAP-01): its cage is what the machine has available less 2.5 GB, and
// never above the hard maximum. It returns 0 and a reason when the test must
// not start.
func CapacityCageMB(h Headroom) (int, string) {
	if h.AvailMB < StressPreflightMB {
		return 0, fmt.Sprintf("%s has %d MB available; the capacity test needs %d MB (safety rule S2). Close some apps and try again.", h.Note, h.AvailMB, StressPreflightMB)
	}
	return min(h.AvailMB-CapacityHostKeepMB, CageHardMaxMB), ""
}

// Margins between a full functional cage and the watchdog line. Inside WSL
// the VM itself takes memory from the Windows host while a test runs
// (compiling, page cache, everything a test touches outside its cage) and
// keeps it until the VM stops, so the margin there is wider. (Decision D-020,
// after a small test crossed the host's line with a 300 MB margin.)
const (
	cageMarginMB    = 300
	wslCageMarginMB = 700
)

// SmallCageMB sizes a functional (not stress) cage: at most wantMB, and never
// so large that filling it would bring a machine near its watchdog line. It
// returns 0 when even a small cage is not safe right now.
func SmallCageMB(h Headroom, wantMB int) (int, string) {
	// Keep a margin between a completely full cage and the watchdog line.
	margin := cageMarginMB
	if h.Host != nil {
		margin = wslCageMarginMB
	}
	room := h.RoomMB - margin
	if room < 192 {
		return 0, fmt.Sprintf("%s has %d MB available, only %d MB above the watchdog line: no safe room for a test cage. Close some apps and try again.", h.Note, h.AvailMB, h.RoomMB)
	}
	return min(wantMB, room), ""
}

// DefaultTripMB is the watchdog's low-memory line for this machine.
func DefaultTripMB(m sample.SysMem) int {
	return tripMB(int(m.Total >> 20))
}
