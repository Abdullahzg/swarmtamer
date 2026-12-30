package govern

import (
	"fmt"
	"sort"

	"github.com/Abdullahzg/swarmtamer/internal/state"
)

// Capacity inputs.
const (
	// DefaultIdleAgent is used when no agent is running to measure.
	DefaultIdleAgent = 700 * mb
	// MinIdleAgent keeps one tiny agent from making the estimate silly.
	MinIdleAgent = 300 * mb
	// WorkAllowance is added per agent for shells and small tools.
	WorkAllowance = 150 * mb
)

// EstimateCapacity answers "room for about N more agents right now".
//
// The model: with the governor on, heavy work queues for a fixed number of
// slots, so one more agent costs roughly its idle footprint (harness, MCP and
// language servers) plus a small allowance. Headroom is available memory above
// the GREEN line, minus one heavy job's worth kept in reserve when no heavy
// job is running yet.
func EstimateCapacity(avail uint64, th Thresholds, agents []state.Agent, heavyRunning int, heavyReserve uint64) state.Capacity {
	var idle []uint64
	for _, a := range agents {
		if a.Kind == "cli" || a.Kind == "sim" || a.Kind == "adopted" {
			idle = append(idle, a.IdleMem)
		}
	}
	per := DefaultIdleAgent
	basis := "default footprint"
	if len(idle) > 0 {
		sort.Slice(idle, func(i, j int) bool { return idle[i] < idle[j] })
		per = idle[len(idle)/2]
		basis = "median of running agents"
	}
	per = max(per, MinIdleAgent) + WorkAllowance

	var head uint64
	if avail > th.GreenFree {
		head = avail - th.GreenFree
	}
	if heavyRunning == 0 {
		if head > heavyReserve {
			head -= heavyReserve
		} else {
			head = 0
		}
	}
	room := int(head / per)
	c := state.Capacity{Room: room, PerAgentMB: int(per / mb), HeadroomMB: int(head / mb)}
	switch {
	case avail <= th.GreenFree:
		c.Reason = "available memory is already below the GREEN line"
	case room == 0:
		c.Reason = "headroom is smaller than one agent"
	default:
		c.Reason = fmt.Sprintf("%d MB headroom / %d MB per agent (%s)", c.HeadroomMB, c.PerAgentMB, basis)
	}
	return c
}

// AtLevel turns the estimate into advice. Under any pressure the answer is
// "none", whatever the arithmetic says: the level steps down later than the
// reading that raised it, and that delay is the point of it.
func AtLevel(c state.Capacity, level string) state.Capacity {
	if level != state.Green && level != "" {
		c.Room = 0
		c.Reason = "memory pressure is " + level
	}
	return c
}
