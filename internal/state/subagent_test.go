package state

import "testing"

func TestSubagentWithWork(t *testing.T) {
	jobs := []Job{
		{ID: 7, Cmd: "npm test", Subagent: "a", Mem: 400 << 20, CPU: 150},
		{ID: 8, Cmd: "npm run lint", Subagent: "a"}, // a second command of the same subagent
		{ID: 9, Cmd: "go build", Subagent: ""},      // the main agent's own job
	}
	queue := []Ticket{
		{ID: 10, Cmd: "tsc -b", Subagent: "b", Pos: 2},
		{ID: 11, Cmd: "cargo build", Subagent: "a", Pos: 3},
	}
	thinking := Subagent{State: "thinking", Type: "general-purpose"}

	a := thinking
	a.ID = "a"
	a = a.WithWork(jobs, queue)
	if a.State != "running" || a.Now != "npm test" || a.JobID != 7 || a.Mem != 400<<20 || a.CPU != 150 {
		t.Errorf("a subagent whose command holds a slot: %+v, want running npm test as job 7 with the job's numbers", a)
	}
	if a.Pos != 0 {
		t.Errorf("a running subagent has no place in line, got %d", a.Pos)
	}

	b := thinking
	b.ID = "b"
	b = b.WithWork(jobs, queue)
	if b.State != "queued" || b.Now != "tsc -b" || b.Pos != 2 || b.JobID != 0 {
		t.Errorf("a subagent whose command waits: %+v, want queued tsc -b at place 2", b)
	}

	c := thinking
	c.ID = "c"
	c = c.WithWork(jobs, queue)
	if c.State != "thinking" || c.Now != "" || c.JobID != 0 || c.Pos != 0 {
		t.Errorf("a subagent with no heavy command: %+v, want thinking", c)
	}

	// A subagent without an id must not pick up the main agent's work.
	if got := thinking.WithWork(jobs, []Ticket{{ID: 12, Cmd: "make", Pos: 1}}); got.State != "thinking" {
		t.Errorf("a subagent with an empty id took someone else's work: %+v", got)
	}
}
