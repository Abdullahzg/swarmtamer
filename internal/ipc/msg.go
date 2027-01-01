package ipc

import "time"

// Event is one line of the governor's log (events.jsonl, `log`).
type Event struct {
	T       time.Time `json:"t"`
	Kind    string    `json:"ev"`
	Job     int       `json:"job,omitempty"`
	Class   string    `json:"class,omitempty"`
	Cmd     string    `json:"cmd,omitempty"`
	Agent   int       `json:"agent,omitempty"`
	Session string    `json:"session,omitempty"`
	Level   string    `json:"level,omitempty"`
	MB      int       `json:"mb,omitempty"`
	WaitMs  int64     `json:"wait_ms,omitempty"`
	RunMs   int64     `json:"run_ms,omitempty"`
	PID     uint32    `json:"pid,omitempty"`
	Note    string    `json:"note,omitempty"`
}

// Pong answers /v1/ping.
type Pong struct {
	Version string `json:"version"`
	PID     int    `json:"pid"`
	Mode    string `json:"mode"`
	Level   string `json:"level"`
}

// Caller identifies the process that is asking, so the daemon can find the
// agent it belongs to. Ancestors lists the caller's parent chain, nearest
// first, as far as the caller could read it.
type Caller struct {
	PID       uint32   `json:"pid,omitempty"`
	Ancestors []uint32 `json:"ancestors,omitempty"`
	Session   string   `json:"session,omitempty"`
	Cwd       string   `json:"cwd,omitempty"`
}

// AcquireReq asks for a slot for one heavy command.
type AcquireReq struct {
	Caller
	Source    string `json:"source"` // hook | run
	ToolUseID string `json:"tool_use_id,omitempty"`
	Subagent  string `json:"subagent,omitempty"`
	Class     string `json:"class"`
	Cmd       string `json:"cmd"` // redacted short form
	Sig       string `json:"sig"`
	EstMB     int    `json:"est_mb"`
	Exclusive bool   `json:"exclusive,omitempty"`
	Server    bool   `json:"server,omitempty"`
	Now       bool   `json:"now,omitempty"`
	// Tokens are words from the command used to recognise its process tree.
	Tokens []string `json:"tokens,omitempty"`
	// Park keeps the ticket in the queue when the caller goes away (gate mode
	// B: the agent is told to retry and finds its place again).
	Park bool `json:"park,omitempty"`
}

// Ticket states on the acquire stream.
const (
	Queued   = "queued"
	Admitted = "admitted"
	Gone     = "gone"
)

// AcquireLine is one line of the /v1/acquire stream.
type AcquireLine struct {
	Ticket  int    `json:"ticket"`
	State   string `json:"state"`
	Pos     int    `json:"pos,omitempty"`
	Reason  string `json:"reason,omitempty"`
	WaitMs  int64  `json:"wait_ms"`
	Forced  bool   `json:"forced,omitempty"`
	Running int    `json:"running"`
	Slots   int    `json:"slots"`
	Level   string `json:"level"`
	Observe bool   `json:"observe,omitempty"` // observe mode: nothing is queued
}

// ReleaseReq ends a job: by ticket, or by session and tool use id.
type ReleaseReq struct {
	Ticket    int    `json:"ticket,omitempty"`
	Session   string `json:"session,omitempty"`
	ToolUseID string `json:"tool_use_id,omitempty"`
	Failed    bool   `json:"failed,omitempty"`
}

// ReleaseResp answers /v1/release. FrozenSecs and Killed say what the
// governor did to the job while it ran, so its caller can tell the agent.
// Each job is reported once.
type ReleaseResp struct {
	OK         bool    `json:"ok"`
	Note       string  `json:"note,omitempty"`
	FrozenSecs float64 `json:"frozen_secs,omitempty"`
	Killed     bool    `json:"killed,omitempty"`
}

// BindReq tells the daemon which process a ticket turned into (`run`).
type BindReq struct {
	Ticket int    `json:"ticket"`
	PID    uint32 `json:"pid"`
	Runner uint32 `json:"runner"` // the `run` process itself
	Label  string `json:"label,omitempty"`
}

// SessionReq reports an agent session starting or ending.
type SessionReq struct {
	Caller
	Event  string `json:"event"` // start | end | turn-start | turn-end
	Source string `json:"source,omitempty"`
}

// SubagentReq reports an in-process subagent starting or stopping.
type SubagentReq struct {
	Caller
	Event string `json:"event"` // start | stop
	ID    string `json:"id"`
	Type  string `json:"type,omitempty"`
}

// SpawnReq asks whether a new subagent may start now.
type SpawnReq struct {
	Caller
	Type string `json:"type,omitempty"`
}

// SpawnResp is the answer.
type SpawnResp struct {
	Level  string `json:"level"`
	Allow  bool   `json:"allow"`
	Wait   bool   `json:"wait"`  // ORANGE: try again shortly
	Block  bool   `json:"block"` // RED and blocking is on
	Reason string `json:"reason,omitempty"`
	Agents int    `json:"agents"`
}

// ShutdownReq asks the daemon to exit.
type ShutdownReq struct {
	Reason string `json:"reason,omitempty"`
}

// ModeReq switches the running governor to another mode: balanced,
// background or observe.
type ModeReq struct {
	Mode string `json:"mode"`
}

// ChatReq turns the governor off or on for the chat (the agent) the caller
// runs in. An empty Set only asks.
type ChatReq struct {
	Caller
	Set string `json:"set,omitempty"` // off | on
}

// ChatResp says which agent the caller runs in and how its chat stands now.
type ChatResp struct {
	Found bool   `json:"found"`
	Agent int    `json:"agent,omitempty"`
	Name  string `json:"name,omitempty"`
	Off   bool   `json:"off"`
}

// OK is the plain acknowledgement.
type OK struct {
	OK   bool   `json:"ok"`
	Note string `json:"note,omitempty"`
}

// StateReq asks for the snapshot.
type StateReq struct {
	Members bool `json:"members,omitempty"` // include every tracked process
	Args    bool `json:"args,omitempty"`    // show command arguments
	GPU     bool `json:"gpu,omitempty"`     // the answer is for a view that shows the graphics cards: read them
}

// EventsReq asks for the last N events.
type EventsReq struct {
	N int `json:"n,omitempty"`
}

// ThawResp answers /v1/thaw: everything the governor froze runs again.
type ThawResp struct {
	Thawed   int      `json:"thawed"`    // processes resumed
	HoldSecs int      `json:"hold_secs"` // nothing is frozen again for this long
	Errors   []string `json:"errors,omitempty"`
}

// AdoptReq asks the governor to track a process tree as an agent: the tree
// under one pid, or under every running program with a name.
type AdoptReq struct {
	PID   uint32 `json:"pid,omitempty"`
	Exe   string `json:"exe,omitempty"`
	Label string `json:"label,omitempty"` // the name to show it under
}

// Adopted is one tree that is tracked now.
type Adopted struct {
	N int `json:"n"`
	// PID is the root of the agent. It is not the pid that was given when
	// that process was only a wrapper around a tool the governor knows.
	PID  uint32 `json:"pid"`
	Name string `json:"name"`
	// Renamed: it was tracked already and only the name changed.
	Renamed bool `json:"renamed,omitempty"`
}

// AdoptResp answers /v1/adopt.
type AdoptResp struct {
	Agents []Adopted `json:"agents"`
	// Unknown: no such process in the governor's latest look at the machine.
	// One that started a moment ago will be there on the next look.
	Unknown bool `json:"unknown,omitempty"`
	// Refused says, per process, why it was not adopted.
	Refused []string `json:"refused,omitempty"`
}

// ReapReq asks for the leftovers: processes that outlived their agent. With
// Yes they are ended: all of them, or only the ones named in Only, which is
// how a person's yes covers the list they were shown and nothing newer.
type ReapReq struct {
	Yes  bool     `json:"yes,omitempty"`
	Only []ReapID `json:"only,omitempty"`
}

// ReapID names one process by pid and start stamp, so that a newer process
// with a reused pid is never taken for the one that was listed.
type ReapID struct {
	PID    uint32 `json:"pid"`
	Create int64  `json:"create"`
}

// ReapProc is one leftover process.
type ReapProc struct {
	PID    uint32 `json:"pid"`
	Create int64  `json:"create,omitempty"` // start stamp, see ReapID
	Name   string `json:"name"`
	Cmd    string `json:"cmd,omitempty"`
	Agent  string `json:"agent,omitempty"` // the agent it belonged to
	MB     int    `json:"mb"`
	Ended  bool   `json:"ended,omitempty"`
	Reason string `json:"reason,omitempty"` // why it was not ended
}

// ReapResp answers /v1/reap.
type ReapResp struct {
	Procs []ReapProc `json:"procs"`
	Ended int        `json:"ended"`
}
