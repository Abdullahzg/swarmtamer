package daemon_test

import (
	"fmt"
	"runtime"
	"testing"
	"time"

	"github.com/Abdullahzg/swarmtamer/internal/daemon/daemontest"
)

// T-CHA-06, at the level of the governor's own bookkeeping: an agent whose
// work starts and ends 2,000 short-lived processes a minute. Nothing the
// governor keeps may grow with the number of processes that have come and
// gone: not its tables, not its memory.
//
// (The same thing with real processes is an integration test; this one runs
// on a made-up process table, so it can go through hours of churn in a
// second.)
func TestChurnOfShortLivedProcessesLeavesNothingBehind(t *testing.T) {
	r := daemontest.Start(t, cfgSlots(2), nil)
	now := time.Now().UnixNano()
	r.Table.SetClock(func() int64 { return now }, time.Second)
	r.Table.Add(100, 1, "swarmtamer-sim", "swarmtamer-sim agent --name churn", 50)
	r.Table.Add(101, 100, "node.exe", "node build-watcher.js", 80) // a long-lived worker the short ones hang off
	r.State()

	// One round is a second of the agent's life: 34 new processes (2,040 a
	// minute), each gone a second later. Process ids are reused, as they are
	// on a real machine.
	next := uint32(1000)
	var alive []uint32
	round := func() {
		now += int64(time.Second)
		r.Table.Remove(alive...)
		alive = alive[:0]
		for i := 0; i < 34; i++ {
			pid := 1000 + (next-1000)%5000
			next++
			parent := uint32(101)
			if i%3 == 0 {
				parent = 100
			}
			name, cmd := "node.exe", fmt.Sprintf("node worker-%d.js", next)
			if i%5 == 0 {
				name, cmd = "git.exe", "git status --porcelain"
			}
			r.Table.AddAt(now, pid, parent, name, cmd, 20+i)
			alive = append(alive, pid)
		}
		r.D.Tick()
	}
	heap := func() uint64 {
		r.Fake.Clear() // the test double's own record is not the governor's memory
		runtime.GC()
		runtime.GC()
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		return m.HeapAlloc
	}

	// Ten minutes of churn to reach a steady state, then an hour more.
	for i := 0; i < 600; i++ {
		round()
	}
	sizesA, heapA := r.D.Sizes(), heap()
	for i := 0; i < 3600; i++ {
		round()
	}
	sizesB, heapB := r.D.Sizes(), heap()

	t.Logf("after 10 min of churn: %v, heap %d KB", sizesA, heapA>>10)
	t.Logf("after 70 min of churn: %v, heap %d KB (%d processes came and went)", sizesB, heapB>>10, next-1000)

	for k, a := range sizesA {
		// Everything follows what is alive right now. Only the note of whose
		// priority was lowered may run ahead, up to a fixed bound, between
		// two clear-outs.
		slack := 40
		if k == "lowered" {
			slack = 4*36 + 1024 + 34
		}
		if b := sizesB[k]; b > a+slack {
			t.Errorf("table %q grew from %d to %d entries while the number of live processes stayed the same", k, a, b)
		}
	}
	if grow := int64(heapB) - int64(heapA); grow > 1<<20 {
		t.Errorf("the governor's memory grew by %d KB over an hour of churn (%d processes)", grow>>10, 3600*34)
	}
	// And it still sees the agent, with only what is alive.
	s := r.State()
	if len(s.Agents) != 1 || s.Agents[0].Procs > 2+34 {
		t.Errorf("after the churn the agent shows %d processes (36 are alive at most): %+v", s.Agents[0].Procs, s.Agents)
	}
}
