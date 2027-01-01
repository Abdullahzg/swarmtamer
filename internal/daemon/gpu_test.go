package daemon_test

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Abdullahzg/swarmtamer/internal/actuate"
	"github.com/Abdullahzg/swarmtamer/internal/config"
	"github.com/Abdullahzg/swarmtamer/internal/daemon"
	"github.com/Abdullahzg/swarmtamer/internal/daemon/daemontest"
	"github.com/Abdullahzg/swarmtamer/internal/gpu"
	"github.com/Abdullahzg/swarmtamer/internal/ipc"
	"github.com/Abdullahzg/swarmtamer/internal/state"
)

// A view that asks the governor for the state gets the graphics cards with
// it: the cards themselves, what each agent uses of them, and who uses them
// most. Nothing about them changes what the governor does.
func TestTheStateSaysWhoUsesTheGraphicsCards(t *testing.T) {
	cards := gpu.Made([]gpu.Adapter{{Name: "NVIDIA GeForce RTX 3050 Laptop GPU", Total: 4 << 30, Used: 3 << 30, Busy: 60}},
		map[uint32]gpu.Use{101: {Busy: 60, Mem: 3 << 30}})
	r := daemontest.Start(t, govCfg(), func(o *daemon.Options) { o.GPU = gpu.Fixed(cards) })
	addAgent(r, 100, "a1")
	r.Table.Add(101, 100, "python", "python train.py", 50)

	s := r.Eventually(3*time.Second, "the agent's use of the card", func(s *state.Snapshot) bool {
		return len(s.Agents) == 1 && s.Agents[0].GPUMem == 3<<30
	})
	if len(s.GPUs) != 1 || s.GPUs[0].Name != "NVIDIA GeForce RTX 3050 Laptop GPU" || s.GPUs[0].Used != 3<<30 || s.GPUs[0].Busy != 60 {
		t.Errorf("the cards: %+v", s.GPUs)
	}
	if a := s.Agents[0]; a.GPU != 60 {
		t.Errorf("the agent: gpu %.0f%%", a.GPU)
	}
	if len(s.GPUUsers) != 1 || s.GPUUsers[0].Agent != s.Agents[0].N || s.GPUUsers[0].Mem != 3<<30 {
		t.Errorf("who uses them: %+v", s.GPUUsers)
	}
	// A card that is full is not the governor's business: no job, nothing
	// queued, nothing paused or ended, the level as memory has it.
	if s.Level != state.Green || s.Running != 0 || s.Queued != 0 || s.Frozen != 0 {
		t.Errorf("level %s, running %d, queued %d, frozen %d", s.Level, s.Running, s.Queued, s.Frozen)
	}
	for _, c := range r.Fake.Calls() {
		if c.Action == actuate.Freeze || c.Action == actuate.Kill || c.Action == actuate.Trim {
			t.Errorf("the governor acted because of a graphics card: %+v", c)
		}
	}
}

// A governor that is given an invented process table (every test) does not
// read the real cards of the machine the test runs on, and one with the
// setting off reads none at all.
func TestAnInventedMachineHasNoRealGraphicsCards(t *testing.T) {
	r := daemontest.Start(t, govCfg(), nil)
	addAgent(r, 100, "a1")
	if s := r.State(); len(s.GPUs) != 0 || len(s.GPUUsers) != 0 {
		t.Errorf("real cards in a test: %+v", s.GPUs)
	}
	if !config.Default().GPU {
		t.Error("the setting is on unless it is turned off")
	}
	if c, problems := config.Parse([]byte("gpu = false\n")); c.GPU || len(problems) != 0 {
		t.Errorf("gpu = false: %v, problems %v", c.GPU, problems)
	}
}

// countingCards counts how often the cards are read.
type countingCards struct {
	r     *gpu.Reading
	reads *atomic.Int32
}

func (c countingCards) Read() (*gpu.Reading, error) {
	c.reads.Add(1)
	r := *c.r
	r.At = time.Now()
	return &r, nil
}
func (countingCards) Close() {}

// The cards are read for a view that shows them and for nothing else: not
// by the governor's own beat, and not for a question such as `status` or
// `capacity`, which would make an agent wait for a reading nobody sees.
func TestTheCardsAreReadOnlyForAViewThatShowsThem(t *testing.T) {
	var reads atomic.Int32
	cards := gpu.Made([]gpu.Adapter{{Name: "Card", Total: 4 << 30, Used: 1 << 30, Busy: 10}}, nil)
	src := gpu.NewSourceOf(func() (gpu.Reader, error) { return countingCards{cards, &reads}, nil })
	r := daemontest.Start(t, govCfg(), func(o *daemon.Options) { o.GPU = src })

	ask := func(q ipc.StateReq) *state.Snapshot {
		t.Helper()
		var s state.Snapshot
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := r.Client.Call(ctx, "/v1/state", q, &s); err != nil {
			t.Fatal(err)
		}
		return &s
	}
	for i := 0; i < 5; i++ {
		r.D.Tick()
	}
	if s := ask(ipc.StateReq{Members: true}); len(s.GPUs) != 0 {
		t.Errorf("a question that shows no cards got them: %+v", s.GPUs)
	}
	if n := reads.Load(); n != 0 {
		t.Fatalf("the cards were read %d times before any view asked for them", n)
	}
	if s := ask(ipc.StateReq{GPU: true}); len(s.GPUs) != 1 || s.GPUs[0].Name != "Card" {
		t.Errorf("a view that shows the cards: %+v", s.GPUs)
	}
	if n := reads.Load(); n != 1 {
		t.Errorf("the cards were read %d times for one view", n)
	}
	// Right after a view, another question is given that reading; it still
	// reads nothing itself.
	if s := ask(ipc.StateReq{}); len(s.GPUs) != 1 {
		t.Errorf("the last reading was not passed on: %+v", s.GPUs)
	}
	if n := reads.Load(); n != 1 {
		t.Errorf("a question that shows no cards read them (%d reads)", n)
	}
}

// stuckCards never answer.
type stuckCards struct{}

func (stuckCards) Read() (*gpu.Reading, error) { select {} }
func (stuckCards) Close()                      {}

// A card that does not answer at all costs a view its lines about the cards
// and nothing else: the governor still answers in the three seconds a view
// gives it, with the agents in the answer. (A view that got no answer would
// say that there is no governor.)
func TestACardThatNeverAnswersDoesNotSilenceTheGovernor(t *testing.T) {
	src := gpu.NewSourceOf(func() (gpu.Reader, error) { return stuckCards{}, nil })
	r := daemontest.Start(t, govCfg(), func(o *daemon.Options) { o.GPU = src })
	r.Table.Add(100, 1, "swarmtamer-sim", "swarmtamer-sim agent --name a1", 20)
	r.D.Tick()
	s := r.State() // fails the test when there is no answer within 3 s
	if len(s.Agents) != 1 || len(s.GPUs) != 0 {
		t.Errorf("agents %+v, cards %+v", s.Agents, s.GPUs)
	}
	// The governor's own beat does not wait for the card either.
	t0 := time.Now()
	for i := 0; i < 5; i++ {
		r.D.Tick()
	}
	if took := time.Since(t0); took > 1500*time.Millisecond {
		t.Errorf("five beats took %v", took)
	}
}
