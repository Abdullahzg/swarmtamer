// Package state defines the snapshot every view reads (View F, `--json`).
// The schema is versioned: additive changes keep Schema, breaking changes bump it.
package state

import (
	"strconv"
	"time"
)

// Levels of memory pressure.
const (
	Green  = "GREEN"
	Yellow = "YELLOW"
	Orange = "ORANGE"
	Red    = "RED"
)

// Agent states shown in views.
const (
	StateWorking = "working"
	StateIdle    = "idle"
	StateWaiting = "waiting slot"
	StateFrozen  = "frozen"
)

// NowThinking is what the NOW column says for an agent that is in the middle
// of a turn and runs nothing of its own: it waits for the model.
const NowThinking = "thinking"

// NowSubagents is what the NOW column says for an agent in a turn that has
// nothing of its own to name and waits for the subagents it started.
func NowSubagents(n int) string {
	if n == 1 {
		return "1 subagent at work"
	}
	return strconv.Itoa(n) + " subagents at work"
}

// Snapshot is the full published state.
type Snapshot struct {
	Schema  int       `json:"schema"`
	Version string    `json:"version"`
	At      time.Time `json:"at"`
	Host    Host      `json:"host"`
	Mem     Mem       `json:"mem"`
	Level   string    `json:"level"`
	Mode    string    `json:"mode"`

	Slots int `json:"slots"`
	// Pack, when above zero, says heavy jobs of a measured size are let in by
	// memory fit, up to this many at once; Slots then counts only for
	// commands whose size is still a guess.
	Pack    int `json:"pack,omitempty"`
	Running int `json:"running"`
	Queued  int `json:"queued"`
	Frozen  int `json:"frozen"`

	Agents      []Agent `json:"agents"`
	Observed    []Agent `json:"observed"`
	Leftovers   []Proc  `json:"leftovers"`
	LeftoverMem uint64  `json:"leftover_mem"`

	// Others are the largest programs that are not agents, by name, with
	// OtherMem and OtherProcs the totals over every such process. They are
	// filled only when someone asked to see them (`doctor`, a view), and
	// never when the governor looks at a limited part of the machine.
	Others     []Other `json:"others,omitempty"`
	OtherMem   uint64  `json:"other_mem,omitempty"`
	OtherProcs int     `json:"other_procs,omitempty"`

	Jobs  []Job    `json:"jobs"`
	Queue []Ticket `json:"queue"`

	// GPUs are the machine's graphics cards, the largest first, and GPUUsers
	// the programs and agents that use them most. Both are for looking at:
	// nothing is governed by a graphics card. They are missing where the
	// cards cannot be read, and GPUUsers also where the system does not say
	// what each process uses.
	GPUs     []GPU     `json:"gpus,omitempty"`
	GPUUsers []GPUUser `json:"gpu_users,omitempty"`

	Capacity Capacity `json:"capacity"`
	Daemon   *Daemon  `json:"daemon,omitempty"`
	Notes    []string `json:"notes,omitempty"`
}

// Other is every running copy of one program that is not part of an agent.
type Other struct {
	Name  string `json:"name"` // the program's name, nothing of its command line
	Procs int    `json:"procs"`
	Mem   uint64 `json:"mem"`
}

// GPU is one graphics card.
type GPU struct {
	Name string `json:"name"`
	// Total is the card's own memory in bytes (0 when not known), Used the
	// part of it in use, Shared the main memory the card uses besides.
	Total  uint64 `json:"total,omitempty"`
	Used   uint64 `json:"used"`
	Shared uint64 `json:"shared,omitempty"`
	// Busy is the share of time the card's busiest engine was at work, 0 to 100.
	Busy float64 `json:"busy"`
}

// GPUUser is one agent, or every running copy of one program that is not
// part of an agent, with what it uses of the graphics cards.
type GPUUser struct {
	Name   string  `json:"name"`
	Agent  int     `json:"agent,omitempty"` // the agent's number; 0 for a program that is not an agent
	Procs  int     `json:"procs"`
	Mem    uint64  `json:"mem"`
	Shared uint64  `json:"shared,omitempty"`
	Busy   float64 `json:"busy"`
}

// Host describes the machine.
type Host struct {
	OS     string `json:"os"`
	NumCPU int    `json:"num_cpu"`
	InWSL  bool   `json:"in_wsl,omitempty"`
	// UptimeSecs is how long the system has been running; 0 when not known.
	UptimeSecs int64 `json:"uptime_secs,omitempty"`
}

// Mem is system memory. With an explicit budget, Total and Avail describe the
// budget instead of the machine and Budget is true.
type Mem struct {
	Total     uint64  `json:"total"`
	Avail     uint64  `json:"avail"`
	UsedPct   float64 `json:"used_pct"`
	CommitPct float64 `json:"commit_pct,omitempty"`
	SwapUsed  uint64  `json:"swap_used,omitempty"`
	PSISome   float64 `json:"psi_some,omitempty"`
	PSIFull   float64 `json:"psi_full,omitempty"`
	Budget    bool    `json:"budget,omitempty"`
	// Held is memory that frozen jobs gave up and will take back when they
	// run again. It counts as available on the machine, and the governor
	// treats it as used.
	Held uint64 `json:"held,omitempty"`
	// Kernel is what the operating system itself holds outside any process,
	// KernelFixed the part of it that can never be moved out of memory.
	Kernel      uint64 `json:"kernel,omitempty"`
	KernelFixed uint64 `json:"kernel_fixed,omitempty"`
}

// CatSum is a per-category subtotal inside one agent.
type CatSum struct {
	Procs int     `json:"procs"`
	Mem   uint64  `json:"mem"`
	CPU   float64 `json:"cpu"`
}

// Agent is one detected agent tree.
type Agent struct {
	N     int     `json:"n"`
	Name  string  `json:"name"`
	Label string  `json:"label,omitempty"`
	Kind  string  `json:"kind"`
	Where string  `json:"where"`
	State string  `json:"state"`
	Procs int     `json:"procs"`
	Mem   uint64  `json:"mem"`
	CPU   float64 `json:"cpu"`
	// GPU is the share of time the agent's processes kept a graphics card's
	// busiest engine at work (0 to 100), GPUMem the cards' own memory they
	// hold. Both are zero where the cards cannot be read per process.
	GPU     float64 `json:"gpu,omitempty"`
	GPUMem  uint64  `json:"gpu_mem,omitempty"`
	Now     string  `json:"now"`
	RootPID uint32  `json:"root_pid"`
	Started int64   `json:"started"`
	Parent  int     `json:"parent,omitempty"` // N of the agent this one runs inside
	Session string  `json:"session,omitempty"`
	// Off: its user turned the governor off for this chat (`chat off`).
	Off bool `json:"off,omitempty"`

	Cats      map[string]CatSum `json:"cats"`
	Items     []Item            `json:"items,omitempty"`
	Members   []Proc            `json:"members,omitempty"`
	Subagents []Subagent        `json:"subagents,omitempty"`
	MCP       []string          `json:"mcp,omitempty"`
	Verified  bool              `json:"verified_signature"`

	// IdleMem is the footprint the agent keeps while doing nothing: harness,
	// MCP servers and language servers.
	IdleMem uint64 `json:"idle_mem"`
}

// Item is one row of the tree view: the harness, a top-level piece of work
// with its whole subtree, an MCP server or a language server.
type Item struct {
	Kind   string  `json:"kind"` // harness | job | work | browser | mcp | lsp
	Label  string  `json:"label"`
	PID    uint32  `json:"pid,omitempty"`
	Procs  int     `json:"procs"`
	Mem    uint64  `json:"mem"`
	CPU    float64 `json:"cpu"`
	GPU    float64 `json:"gpu,omitempty"`
	GPUMem uint64  `json:"gpu_mem,omitempty"`
	JobID  int     `json:"job_id,omitempty"`
	Frozen bool    `json:"frozen,omitempty"`
	Heavy  bool    `json:"heavy,omitempty"`
	AgeSec float64 `json:"age_sec,omitempty"`
}

// Subagent is an in-process subagent known from hooks.
type Subagent struct {
	ID    string  `json:"id"`
	Type  string  `json:"type"`
	State string  `json:"state"` // thinking | running | queued | done
	Now   string  `json:"now,omitempty"`
	Mem   uint64  `json:"mem,omitempty"`
	CPU   float64 `json:"cpu,omitempty"`
	JobID int     `json:"job_id,omitempty"`
	Pos   int     `json:"pos,omitempty"`
}

// WithWork returns the subagent with what it is doing filled in from the jobs
// and the queue: its command holds a slot (running), waits in line (queued),
// or neither (thinking). An in-process subagent cannot be measured as a
// process, so the numbers of the command it started stand in for its own.
func (sa Subagent) WithWork(jobs []Job, queue []Ticket) Subagent {
	if sa.ID == "" {
		return sa // jobs with no subagent belong to the main agent
	}
	for _, j := range jobs {
		if j.Subagent == sa.ID {
			sa.State, sa.Now, sa.JobID, sa.Mem, sa.CPU = "running", j.Cmd, j.ID, j.Mem, j.CPU
			return sa
		}
	}
	for _, t := range queue {
		if t.Subagent == sa.ID {
			sa.State, sa.Now, sa.Pos = "queued", t.Cmd, t.Pos
			return sa
		}
	}
	return sa
}

// Proc is one process in a view. Cmd is always the redacted short form unless
// the caller opted into arguments.
type Proc struct {
	PID    uint32  `json:"pid"`
	PPID   uint32  `json:"ppid"`
	Create int64   `json:"create"`
	Name   string  `json:"name"`
	Cat    string  `json:"cat"`
	Mem    uint64  `json:"mem"`
	CPU    float64 `json:"cpu"`
	GPU    float64 `json:"gpu,omitempty"`
	GPUMem uint64  `json:"gpu_mem,omitempty"`
	Cmd    string  `json:"cmd"`
	Agent  string  `json:"agent,omitempty"`
	Frozen bool    `json:"frozen,omitempty"`
	Heavy  bool    `json:"heavy,omitempty"`
}

// Job is a heavy job that holds (or held) a slot.
type Job struct {
	ID         int     `json:"id"`
	Class      string  `json:"class"`
	Cmd        string  `json:"cmd"`
	Agent      int     `json:"agent,omitempty"`
	Subagent   string  `json:"subagent,omitempty"`
	Session    string  `json:"session,omitempty"`
	State      string  `json:"state"` // running | frozen | soft | warm
	Detected   bool    `json:"detected,omitempty"`
	Mem        uint64  `json:"mem"`
	CPU        float64 `json:"cpu"`
	Procs      int     `json:"procs"`
	RunSecs    float64 `json:"run_secs"`
	FrozenSecs float64 `json:"frozen_secs,omitempty"`
	EstMB      int     `json:"est_mb"`
}

// Ticket is a queued request for a slot.
type Ticket struct {
	ID       int     `json:"id"`
	Class    string  `json:"class"`
	Cmd      string  `json:"cmd"`
	Agent    int     `json:"agent,omitempty"`
	Subagent string  `json:"subagent,omitempty"`
	Session  string  `json:"session,omitempty"`
	Pos      int     `json:"pos"`
	WaitSecs float64 `json:"wait_secs"`
	Reason   string  `json:"reason"`
	EstMB    int     `json:"est_mb"`
}

// Capacity is the advice shown as "room for about N more agents".
type Capacity struct {
	Room       int    `json:"room"`
	PerAgentMB int    `json:"per_agent_mb"`
	HeadroomMB int    `json:"headroom_mb"`
	Reason     string `json:"reason"`
}

// Daemon reports the governor's own cost.
type Daemon struct {
	PID        int     `json:"pid"`
	UptimeSecs float64 `json:"uptime_secs"`
	CPUPct     float64 `json:"cpu_pct"`
	RSS        uint64  `json:"rss"`
	TickMs     float64 `json:"tick_ms"`
	Hz         int     `json:"hz"`
	ProcsSeen  int     `json:"procs_seen"`
	// Walks counts the times the whole process table was read since the
	// governor started, Glances the times memory alone was.
	Walks   uint64 `json:"walks"`
	Glances uint64 `json:"glances"`
	// BusyPct is the share of the last second or two that the governor's loop
	// spent working, by its own stopwatch. CPUPct is the operating system's
	// count, which is coarse (see the governor's worked).
	BusyPct float64 `json:"busy_pct"`
}
