package main

import (
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/Abdullahzg/swarmtamer/internal/overlay"
	"github.com/Abdullahzg/swarmtamer/internal/state"
)

// previewSnapshot is a made-up swarm that changes with the step number, so
// every colour and every kind of row of the overlay page can be looked at
// without a governor and without any load on the machine.
func previewSnapshot(step int) *state.Snapshot {
	s := sampleSnapshot()
	s.At = time.Now()
	mb := func(n int) uint64 { return uint64(n) << 20 }
	switch (step / 6) % 4 {
	case 0:
		s.Level, s.Mem.Avail, s.Mem.UsedPct = state.Green, mb(6700), 58
		s.Running, s.Queued, s.Capacity.Room = 2, 0, 3
		s.Agents[3].State, s.Agents[3].Now = state.StateWorking, "pytest"
		s.Agents[4].State, s.Agents[4].Now = state.StateIdle, "-"
		s.Leftovers, s.LeftoverMem = nil, 0
	case 1:
		// the sample as the README shows it: YELLOW, two agents waiting
	case 2:
		s.Level, s.Mem.Avail, s.Mem.UsedPct = state.Orange, mb(1700), 89
		s.Capacity.Room = 0
		s.Agents[0].Subagents = []state.Subagent{{ID: "a"}, {ID: "b"}, {ID: "c"}}
		s.Queue = []state.Ticket{{ID: 9, Cmd: "go test ./...", Pos: 3, WaitSecs: 42}}
		s.Queued = 3
	case 3:
		s.Level, s.Mem.Avail, s.Mem.UsedPct = state.Red, mb(700), 96
		s.Mode, s.Capacity.Room, s.Frozen, s.Running = "background", 0, 2, 1
		s.Agents[1].State, s.Agents[1].Now = state.StateFrozen, "next build (frozen)"
		s.Agents[2].State, s.Agents[2].Now = state.StateFrozen, "cargo build (frozen)"
	}
	// a little movement, so the bars can be seen to glide
	s.Mem.UsedPct += float64(step%3) * 0.8
	s.Agents[0].Mem += mb(40 * (step % 4))
	return s
}

// taskOverlayPreview serves the overlay page with made-up data on this
// machine only, and stops by itself.
func taskOverlayPreview(root string, args []string) int {
	fs := flag.NewFlagSet("overlay-preview", flag.ContinueOnError)
	port := fs.Int("port", 8791, "port on 127.0.0.1")
	minutes := fs.Int("minutes", 10, "stop after this many minutes")
	freeze := fs.Int("step", -1, "show one step of the made-up data and do not change it")
	if fs.Parse(args) != nil {
		return 2
	}
	dir := filepath.Join(root, ".tmp", "overlay-preview")
	page, err := overlay.Install(dir)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", *port))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	go func() {
		for step := 0; ; step++ {
			n := step
			if *freeze >= 0 {
				n = *freeze
			}
			overlay.WriteData(dir, overlay.Data(previewSnapshot(n)))
			time.Sleep(time.Second)
		}
	}()
	fmt.Printf("overlay preview with made-up data, for %d minutes:\n  http://127.0.0.1:%d/%s?solid=1\n  %s\n",
		*minutes, *port, overlay.PageFile, overlay.FileURL(page))
	go http.Serve(ln, http.FileServer(http.Dir(dir)))
	time.Sleep(time.Duration(*minutes) * time.Minute)
	ln.Close()
	overlay.Remove(dir)
	return 0
}
