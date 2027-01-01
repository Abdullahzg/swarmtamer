package detect

import (
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/Abdullahzg/swarmtamer/internal/cmdline"
	"github.com/Abdullahzg/swarmtamer/internal/sample"
)

// Options configures a Tracker.
type Options struct {
	// Extra signatures from config, checked before the built-in table.
	Extra []Signature
	// ScopeRoot, when non-zero, limits tracking to that process and its
	// descendants. Tests use it so the daemon can only ever see caged processes.
	ScopeRoot uint32
	// Cwd reads a process working directory. Optional.
	Cwd func(pid uint32) (string, error)
	// Self is the pid of the governor itself. It is never tracked, so the
	// governor can never act on itself whatever started it.
	Self uint32
}

// Member is one process inside an agent tree.
type Member struct {
	ID        sample.ProcID
	Proc      sample.Proc
	Parent    sample.ProcID
	Agent     *Agent
	Cat       Category
	CPUPct    float64
	FirstSeen time.Time
	// Interactive marks a shell a person is typing in. Never acted on.
	Interactive bool
	// Set by the governor.
	Frozen bool
	Heavy  bool
	JobID  int

	norm    normProc
	prevCPU time.Duration
	prevAt  time.Time
	gen     uint64
}

// Agent is one detected agent tree.
type Agent struct {
	N         int
	Sig       *Signature
	Name      string
	Label     string
	Kind      Kind
	Root      sample.ProcID
	RootAlive bool
	Started   time.Time
	DiedAt    time.Time
	Cwd       string
	Session   string
	// Off says its user turned the governor off for this agent's chat
	// (`chat off`): it is still shown, and nothing of it is governed.
	Off     bool
	Parent  *Agent
	Members map[sample.ProcID]*Member

	rootPath   string
	installDir string
	cwdTries   int
	cwdNext    time.Time
}

// Governable reports whether the governor may ever act on this agent's work.
func (a *Agent) Governable() bool { return a.Kind != KindObserve && !a.Off }

// Tracker keeps agent trees across sampler passes.
type Tracker struct {
	opts    Options
	sigs    []Signature
	byExe   map[string][]*Signature
	loose   []*Signature // prefix or exe-less signatures, checked for every new process
	members map[sample.ProcID]*Member
	agents  map[sample.ProcID]*Agent
	seen    map[sample.ProcID]struct{} // processes already judged "not ours"
	scoped  map[sample.ProcID]struct{} // processes inside ScopeRoot's subtree
	byPID   map[uint32]*sample.Proc
	// alias maps a wrapper process that was adopted to the root of the tool
	// it turned out to wrap, so that adopting the wrapper again finds the tool.
	alias map[sample.ProcID]sample.ProcID
	gen   uint64
	now   time.Time
	snap  *sample.Snapshot
	fresh []*sample.Proc
}

// NewTracker builds a tracker with the built-in signatures plus extras.
func NewTracker(opts Options) *Tracker {
	t := &Tracker{
		opts:    opts,
		byExe:   map[string][]*Signature{},
		members: map[sample.ProcID]*Member{},
		agents:  map[sample.ProcID]*Agent{},
		seen:    map[sample.ProcID]struct{}{},
		scoped:  map[sample.ProcID]struct{}{},
		byPID:   map[uint32]*sample.Proc{},
		alias:   map[sample.ProcID]sample.ProcID{},
	}
	t.sigs = append(append([]Signature{}, opts.Extra...), Builtin()...)
	for i := range t.sigs {
		s := &t.sigs[i]
		indexed := len(s.Exe) > 0
		for _, e := range s.Exe {
			if strings.HasSuffix(e, "*") {
				indexed = false
			}
		}
		if !indexed {
			t.loose = append(t.loose, s)
			continue
		}
		for _, e := range s.Exe {
			t.byExe[e] = append(t.byExe[e], s)
		}
	}
	return t
}

// Signatures returns the active signature table.
func (t *Tracker) Signatures() []Signature { return t.sigs }

func (t *Tracker) match(n normProc) *Signature {
	// Preserve table order across the indexed and loose lists: extras first.
	var best *Signature
	consider := func(s *Signature) {
		if s.Match(n) && (best == nil || sigIndex(t.sigs, s) < sigIndex(t.sigs, best)) {
			best = s
		}
	}
	for _, s := range t.byExe[n.exe] {
		consider(s)
	}
	if n.name != n.exe {
		for _, s := range t.byExe[n.name] {
			consider(s)
		}
	}
	for _, s := range t.loose {
		consider(s)
	}
	return best
}

func sigIndex(all []Signature, s *Signature) int {
	for i := range all {
		if &all[i] == s {
			return i
		}
	}
	return len(all)
}

// Update folds one sampler pass into the trees.
func (t *Tracker) Update(snap *sample.Snapshot) {
	t.gen++
	t.now = snap.At
	t.snap = snap
	clear(t.byPID)
	for i := range snap.Procs {
		p := &snap.Procs[i]
		t.byPID[p.PID] = p
	}

	// 1. Refresh known members, collect processes never seen before.
	t.fresh = t.fresh[:0]
	for i := range snap.Procs {
		p := &snap.Procs[i]
		id := p.ID()
		if m := t.members[id]; m != nil {
			if dt := snap.At.Sub(m.prevAt); dt > 0 {
				m.CPUPct = 100 * float64(p.CPU-m.prevCPU) / float64(dt)
				if m.CPUPct < 0 {
					m.CPUPct = 0
				}
			}
			m.prevCPU, m.prevAt = p.CPU, snap.At
			// Keep the details captured when the process was first seen.
			path, cmd := m.Proc.Path, m.Proc.Cmdline
			m.Proc = *p
			if p.Path == "" {
				m.Proc.Path = path
			}
			if p.Cmdline == "" {
				m.Proc.Cmdline = cmd
			}
			m.gen = t.gen
			continue
		}
		if _, ok := t.seen[id]; ok {
			continue
		}
		t.fresh = append(t.fresh, p)
	}

	// 2. Place new processes, oldest first so parents are placed before children.
	if len(t.fresh) > 1 {
		sort.Slice(t.fresh, func(i, j int) bool {
			if t.fresh[i].Create != t.fresh[j].Create {
				return t.fresh[i].Create < t.fresh[j].Create
			}
			return t.fresh[i].PID < t.fresh[j].PID
		})
	}
	for _, p := range t.fresh {
		t.place(p)
	}

	// 3. Remove members that are gone.
	for id, m := range t.members {
		if m.gen == t.gen {
			continue
		}
		delete(t.members, id)
		a := m.Agent
		delete(a.Members, id)
		if id == a.Root && a.RootAlive {
			a.RootAlive = false
			a.DiedAt = snap.At
		}
		if len(a.Members) == 0 {
			delete(t.agents, a.Root)
		}
	}

	// 4. Forget judgements about processes that no longer exist.
	if t.gen%16 == 0 {
		for id := range t.seen {
			if p := t.byPID[id.PID]; p == nil || p.Create != id.Create {
				delete(t.seen, id)
			}
		}
		for id := range t.scoped {
			if p := t.byPID[id.PID]; p == nil || p.Create != id.Create {
				if _, isMember := t.members[id]; !isMember {
					delete(t.scoped, id)
				}
			}
		}
		for id, root := range t.alias {
			if p := t.byPID[id.PID]; p == nil || p.Create != id.Create || t.agents[root] == nil {
				delete(t.alias, id)
			}
		}
	}

	// 5. Working directory of CLI roots, best effort with two retries.
	if t.opts.Cwd != nil {
		for _, a := range t.agents {
			if a.Cwd != "" || !a.RootAlive || a.cwdTries >= 3 || snap.At.Before(a.cwdNext) {
				continue
			}
			if a.Kind == KindDesktop || a.Kind == KindIDE || a.Kind == KindObserve {
				a.cwdTries = 3
				continue
			}
			a.cwdTries++
			a.cwdNext = snap.At.Add(2 * time.Second)
			if d, err := t.opts.Cwd(a.Root.PID); err == nil {
				a.Cwd = d
			}
		}
	}
}

// parentOf returns the parent process when the link is trustworthy: the parent
// must exist and must not be younger than the child (PIDs are reused).
func (t *Tracker) parentOf(p *sample.Proc) *sample.Proc {
	if p.PPID == 0 || p.PPID == p.PID {
		return nil
	}
	pp := t.byPID[p.PPID]
	if pp == nil || pp.Create > p.Create {
		return nil
	}
	return pp
}

func (t *Tracker) place(p *sample.Proc) {
	id := p.ID()
	if t.opts.Self != 0 && p.PID == t.opts.Self {
		t.seen[id] = struct{}{}
		return
	}
	var pm *Member
	pp := t.parentOf(p)
	if pp != nil {
		pm = t.members[pp.ID()]
	}
	if t.opts.ScopeRoot != 0 {
		in := p.PID == t.opts.ScopeRoot
		if !in && pp != nil {
			_, in = t.scoped[pp.ID()]
		}
		if !in {
			t.seen[id] = struct{}{}
			return
		}
		t.scoped[id] = struct{}{}
	}
	n := normalize(p)
	sig := t.match(n)
	switch {
	case sig != nil && pm != nil && pm.Agent.Sig != nil && pm.Agent.Sig.Name == sig.Name &&
		(pm.Cat == CatRoot || pm.Cat == CatHarness) && pm.Agent.RootAlive:
		// The tool started another copy of itself directly: a helper, not a new agent.
		t.addMember(pm.Agent, p, n, pm)
	case sig != nil:
		a := t.newAgent(sig, p, n, pm)
		if pm != nil && t.onlyWraps(pm) {
			// What was adopted is a wrapper around a tool the table knows: the
			// name it was given belongs to the tool, and the wrapper is no agent.
			t.handOver(pm.Agent, a)
		}
	case pm != nil:
		t.addMember(pm.Agent, p, n, pm)
	default:
		t.seen[id] = struct{}{}
	}
}

func (t *Tracker) nextN() int {
	used := map[int]bool{}
	for _, a := range t.agents {
		used[a.N] = true
	}
	for n := 1; ; n++ {
		if !used[n] {
			return n
		}
	}
}

func dirOf(path string) string {
	if i := strings.LastIndexByte(path, '/'); i > 0 {
		return path[:i+1]
	}
	return ""
}

// startTime turns a start stamp into wall-clock time. The stamp is on the
// sampler's process clock, which is not the wall clock on Linux.
func (t *Tracker) startTime(create int64) time.Time {
	if t.snap == nil {
		return time.Unix(0, create)
	}
	return t.snap.StartTime(create)
}

func (t *Tracker) newAgent(sig *Signature, p *sample.Proc, n normProc, pm *Member) *Agent {
	a := &Agent{
		N: t.nextN(), Sig: sig, Name: sig.Name, Kind: sig.Kind,
		Root: p.ID(), RootAlive: true, Started: t.startTime(p.Create),
		Members:  map[sample.ProcID]*Member{},
		rootPath: n.path, installDir: dirOf(n.path),
	}
	if pm != nil {
		a.Parent = pm.Agent
	}
	m := &Member{ID: p.ID(), Proc: *p, Agent: a, Cat: CatRoot, FirstSeen: t.now,
		norm: n, prevCPU: p.CPU, prevAt: t.now, gen: t.gen}
	if pm != nil {
		m.Parent = pm.ID
	}
	a.Members[m.ID] = m
	t.members[m.ID] = m
	t.agents[a.Root] = a
	return a
}

func (t *Tracker) addMember(a *Agent, p *sample.Proc, n normProc, pm *Member) *Member {
	m := &Member{ID: p.ID(), Proc: *p, Parent: pm.ID, Agent: a, FirstSeen: t.now,
		norm: n, prevCPU: p.CPU, prevAt: t.now, gen: t.gen}
	m.Cat = categorize(a, pm, n)
	m.Interactive = m.Cat == CatWork && interactiveShell(n)
	if pm.Cat == CatJob {
		m.JobID = pm.JobID
		m.Heavy = pm.Heavy
	}
	a.Members[m.ID] = m
	t.members[m.ID] = m
	return m
}

// systemHelpers are OS processes that appear under any console program. They
// are never work: freezing a console host would hang whatever shares it.
var systemHelpers = map[string]bool{"conhost": true, "openconsole": true, "werfault": true, "crashpad_handler": true, "wslhost": true, "wslrelay": true}

// runners are programs that exist to start another program.
var runners = map[string]bool{"npx": true, "pnpx": true, "bunx": true, "uvx": true, "pipx": true}

// reRunner finds the same when they run inside an interpreter or take the
// program as a sub-command: `node .../npx-cli.js tool`, `npm exec tool`,
// `pnpm dlx tool`, `uv run tool`.
var reRunner = regexp.MustCompile(`(?i)[\\/](npx|pnpx)(-cli\.c?js|\.cmd|\.exe)?("|\s|$)|\b(npm|pnpm|yarn)(-cli)?(\.c?js|\.cmd|\.exe)?"?\s+(exec|x|dlx)\s|\buv(\.exe)?"?\s+(run|tool\s+run)\s`)

// oneCommand reports whether a shell was started to run one command line
// (`cmd /c tool.cmd`, `sh -c tool`) rather than a script file or a person.
func oneCommand(n normProc) bool {
	args := cmdline.Split(n.cmd)
	if len(args) < 2 {
		return false
	}
	for _, a := range args[1:] {
		switch strings.ToLower(a) {
		case "-c", "/c", "-command", "-lc", "-encodedcommand", "-ec":
			return true
		case "-noexit", "/k", "-i", "--interactive":
			return false
		}
		if !strings.HasPrefix(a, "-") && !strings.HasPrefix(a, "/") {
			return false // a script file
		}
	}
	return false
}

// shellValueFlags are shell options that take a value, which is therefore
// neither a command nor a script.
var shellValueFlags = map[string]bool{
	"-executionpolicy": true, "-ep": true, "-ex": true, "-workingdirectory": true, "-wd": true,
	"-windowstyle": true, "-w": true, "-version": true, "-configurationname": true,
	"-inputformat": true, "-outputformat": true, "-settingsfile": true, "-o": true, "+o": true, "-rcfile": true, "--rcfile": true, "--init-file": true,
}

// reSwitch is a Windows-style option (`/c`, `/d`, `/e:on`), as opposed to a
// path that starts with a slash.
var reSwitch = regexp.MustCompile(`^/[A-Za-z?](:.*)?$`)

// typedInto reports whether a shell is one a person types into: started with
// no command and no script to run, or told to stay open after one. A shell
// whose command line cannot be read counts as typed into.
func typedInto(n normProc) bool {
	if !cmdline.IsShell(n.exe) {
		return false
	}
	args := cmdline.Split(n.cmd)
	for i := 1; i < len(args); i++ {
		a := strings.ToLower(args[i])
		switch a {
		case "-noexit", "/k", "-i", "--interactive":
			return true
		case "-c", "/c", "-command", "-lc", "-encodedcommand", "-ec", "-file", "-f":
			return false
		}
		if shellValueFlags[a] {
			i++
			continue
		}
		if strings.HasPrefix(a, "-") || strings.HasPrefix(a, "+") || reSwitch.MatchString(a) {
			continue
		}
		return false // a script file
	}
	return true
}

// TypedInto reports whether p is a shell a person types into (see typedInto).
// Everything started from such a shell is the person's own work, so it must
// never become an agent.
func TypedInto(p *sample.Proc) bool { return typedInto(normalize(p)) }

// IsShell reports whether a program name is a command shell.
func IsShell(name string) bool {
	return cmdline.IsShell(strings.TrimSuffix(strings.ToLower(cmdline.Base(strings.TrimSpace(name))), ".exe"))
}

// wrapsTool reports whether a process only exists to start another one: a
// shell running one command, or a package runner. Under an adopted root such
// a process is not the tool; what it starts is.
func wrapsTool(n normProc) bool {
	if cmdline.IsShell(n.exe) {
		return oneCommand(n)
	}
	return runners[n.exe] || reRunner.MatchString(n.cmd)
}

// onlyWraps reports whether pm belongs to an adopted tree that so far is
// nothing but wrappers, pm included.
func (t *Tracker) onlyWraps(pm *Member) bool {
	a := pm.Agent
	if a.Kind != KindAdopted || !a.RootAlive || (pm.Cat != CatRoot && pm.Cat != CatHarness) || !wrapsTool(pm.norm) {
		return false
	}
	if root := a.Members[a.Root]; root == nil || !wrapsTool(root.norm) {
		return false
	}
	for _, m := range a.Members {
		if m.Cat != CatRoot && m.Cat != CatHarness {
			return false
		}
	}
	return true
}

// handOver gives the name and number of an adopted wrapper to the tool it
// wraps and stops tracking the wrapper.
func (t *Tracker) handOver(from, to *Agent) {
	to.Label, to.N, to.Parent = from.Label, from.N, from.Parent
	for id := range from.Members {
		delete(t.members, id)
		t.seen[id] = struct{}{}
	}
	delete(t.agents, from.Root)
	t.alias[from.Root] = to.Root
}

// wrapped returns the agent the table already found under the wrapper p, if
// any: its root hangs below p with nothing but wrappers in between.
func (t *Tracker) wrapped(p *sample.Proc) *Agent {
	var found *Agent
	for _, a := range t.agents {
		if !a.RootAlive || a.Kind == KindAdopted {
			continue
		}
		q := t.byPID[a.Root.PID]
		if q == nil || q.ID() != a.Root {
			continue
		}
		for hops := 0; hops < 6; hops++ {
			pp := t.parentOf(q)
			if pp == nil {
				break
			}
			if pp.ID() == p.ID() {
				if found == nil || a.Started.Before(found.Started) {
					found = a
				}
				break
			}
			if !wrapsTool(normalize(pp)) {
				break
			}
			q = pp
		}
	}
	return found
}

// Named returns the running processes with this executable name, oldest
// first. Of a program that runs as several processes only the top one is
// returned.
func (t *Tracker) Named(exe string) []*sample.Proc {
	want := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(exe)), ".exe")
	if want == "" {
		return nil
	}
	is := func(p *sample.Proc) bool {
		n := normalize(p)
		return n.exe == want || n.name == want
	}
	var out []*sample.Proc
	for _, p := range t.byPID {
		if !is(p) || (t.opts.Self != 0 && p.PID == t.opts.Self) {
			continue
		}
		if pp := t.parentOf(p); pp != nil && is(pp) {
			continue
		}
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Create != out[j].Create {
			return out[i].Create < out[j].Create
		}
		return out[i].PID < out[j].PID
	})
	return out
}

func categorize(a *Agent, parent *Member, n normProc) Category {
	if systemHelpers[n.exe] {
		return CatHarness
	}
	inHarness := parent.Cat == CatRoot || parent.Cat == CatHarness
	// An adopted process that only wraps the tool (a .cmd shim, `sh -c`, npx):
	// what it starts is the tool itself, never work. Work can be frozen.
	if inHarness && a.Kind == KindAdopted && wrapsTool(parent.norm) {
		return CatHarness
	}
	// An Electron helper (--type=renderer and friends) of the app itself is
	// always harness, whatever words its long command line happens to contain.
	if inHarness && n.path != "" && n.path == a.rootPath && reHelper.MatchString(n.cmd) {
		return CatHarness
	}
	// Subtree categories are inherited: everything under an MCP server is MCP.
	switch parent.Cat {
	case CatMCP, CatLSP, CatBrowser, CatJob:
		return parent.Cat
	}
	if isLSP(n) {
		return CatLSP
	}
	if isMCP(n) {
		return CatMCP
	}
	if isBrowser(n) {
		return CatBrowser
	}
	if inHarness {
		// A tool that starts another copy of its own binary is starting a
		// helper. The fake agent is the exception: its fake jobs are the same
		// binary only because it is a test tool.
		if n.path != "" && n.path == a.rootPath && a.Kind != KindSim && a.Kind != KindAdopted {
			return CatHarness
		}
		if (a.Kind == KindDesktop || a.Kind == KindIDE) && a.installDir != "" && strings.HasPrefix(n.path, a.installDir) {
			return CatHarness
		}
	}
	return CatWork
}

// interactiveShell reports whether the process is a shell a person types in
// (an IDE terminal, for example) rather than a shell running one command.
// Such shells are never acted on; what they start still is.
func interactiveShell(n normProc) bool {
	if !cmdline.IsShell(n.exe) && n.exe != "nu" && n.exe != "wsl" {
		return false
	}
	args := cmdline.Split(n.cmd)
	if len(args) <= 1 {
		return true
	}
	for _, a := range args[1:] {
		la := strings.ToLower(a)
		switch la {
		case "-noexit", "/k", "-i", "--interactive":
			return true
		case "-c", "/c", "-command", "-file", "-f", "-encodedcommand", "-e", "-ec", "-lc":
			return false
		}
		if !strings.HasPrefix(a, "-") && !strings.HasPrefix(a, "/") {
			return false // a script file
		}
	}
	return true
}

// Agents returns live agents ordered by display number. Trees whose root died
// are not included; their survivors are reported by Leftovers.
func (t *Tracker) Agents() []*Agent {
	out := make([]*Agent, 0, len(t.agents))
	for _, a := range t.agents {
		if a.RootAlive {
			out = append(out, a)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].N < out[j].N })
	return out
}

// LeftoverGrace is how long after an agent exits its survivors are given to
// exit on their own before they are reported as leftovers.
const LeftoverGrace = 3 * time.Second

// Leftovers returns members that outlived their agent root.
func (t *Tracker) Leftovers() []*Member {
	var out []*Member
	for _, a := range t.agents {
		if a.RootAlive || t.now.Sub(a.DiedAt) < LeftoverGrace {
			continue
		}
		for _, m := range a.Members {
			if m.Cat == CatRoot || m.Cat == CatHarness {
				continue
			}
			out = append(out, m)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Proc.Mem > out[j].Proc.Mem })
	return out
}

// AgentByRoot returns the live agent whose root process is id, or nil.
func (t *Tracker) AgentByRoot(id sample.ProcID) *Agent {
	if a := t.agents[id]; a != nil && a.RootAlive {
		return a
	}
	return nil
}

// Now returns the time of the latest pass.
func (t *Tracker) Now() time.Time { return t.now }

// EachMember calls fn for every tracked process, including the survivors of
// agents that have exited.
func (t *Tracker) EachMember(fn func(m *Member)) {
	for _, m := range t.members {
		fn(m)
	}
}

// TotalMem is the memory of every tracked process.
func (t *Tracker) TotalMem() uint64 {
	var sum uint64
	for _, m := range t.members {
		sum += m.Proc.Mem
	}
	return sum
}

// Member returns the tracked member with this identity, or nil.
func (t *Tracker) Member(id sample.ProcID) *Member { return t.members[id] }

// Scoped reports whether the tracker looks at one process tree only (tests,
// cages) instead of the whole machine.
func (t *Tracker) Scoped() bool { return t.opts.ScopeRoot != 0 }

// MemberByPID returns the live tracked member with this pid, or nil.
func (t *Tracker) MemberByPID(pid uint32) *Member {
	p := t.byPID[pid]
	if p == nil {
		return nil
	}
	return t.members[p.ID()]
}

// Proc returns the process with this pid from the latest pass, or nil.
func (t *Tracker) Proc(pid uint32) *sample.Proc { return t.byPID[pid] }

// MemberCount returns how many processes are tracked.
func (t *Tracker) MemberCount() int { return len(t.members) }

// TrackedIDs lists every tracked member (for PSS sampling on Linux).
func (t *Tracker) TrackedIDs() []sample.ProcID {
	out := make([]sample.ProcID, 0, len(t.members))
	for id := range t.members {
		out = append(out, id)
	}
	return out
}

// Subtree returns m and all its tracked descendants in the same agent,
// parents before children.
func (t *Tracker) Subtree(m *Member) []*Member {
	if m == nil {
		return nil
	}
	kids := map[sample.ProcID][]*Member{}
	for _, x := range m.Agent.Members {
		kids[x.Parent] = append(kids[x.Parent], x)
	}
	out := []*Member{m}
	for i := 0; i < len(out); i++ {
		ch := kids[out[i].ID]
		sort.Slice(ch, func(a, b int) bool { return ch[a].Proc.Create < ch[b].Proc.Create })
		out = append(out, ch...)
	}
	return out
}

// MarkJob labels m and its subtree as a heavy job. Children that appear later
// inherit the label through categorize.
func (t *Tracker) MarkJob(m *Member, jobID int, heavy bool) {
	for _, x := range t.Subtree(m) {
		if x.Cat == CatRoot || x.Cat == CatHarness {
			continue
		}
		x.Cat = CatJob
		x.JobID = jobID
		x.Heavy = heavy
	}
}

// Adopt starts tracking the tree rooted at pid as an agent named label.
func (t *Tracker) Adopt(pid uint32, label string) (*Agent, bool) {
	p := t.byPID[pid]
	if p == nil {
		return nil, false
	}
	if m := t.members[p.ID()]; m != nil && m.Cat == CatRoot {
		m.Agent.Label = label
		return m.Agent, true
	}
	if root, ok := t.alias[p.ID()]; ok {
		if a := t.AgentByRoot(root); a != nil {
			a.Label = label
			return a, true
		}
		delete(t.alias, p.ID())
	}
	if wrapsTool(normalize(p)) {
		// The process only wraps a tool the table already found: name that.
		if a := t.wrapped(p); a != nil {
			a.Label = label
			t.alias[p.ID()] = a.Root
			return a, true
		}
	}
	sig := &Signature{Name: label, Kind: KindAdopted}
	var pm *Member
	if pp := t.parentOf(p); pp != nil {
		pm = t.members[pp.ID()]
	}
	if old := t.members[p.ID()]; old != nil {
		delete(old.Agent.Members, old.ID)
		delete(t.members, old.ID)
	}
	delete(t.seen, p.ID())
	if t.opts.ScopeRoot != 0 {
		t.scoped[p.ID()] = struct{}{} // an adopted tree is in scope by request
	}
	a := t.newAgent(sig, p, normalize(p), pm)
	a.Label = label
	// Existing descendants were already judged "not ours": judge them again.
	clear(t.seen)
	return a, true
}
