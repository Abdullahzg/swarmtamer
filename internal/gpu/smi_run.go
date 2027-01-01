//go:build windows || linux

package gpu

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"time"
)

// smiWait is how long one run of nvidia-smi may take.
const smiWait = 4 * time.Second

// smiTool runs nvidia-smi.
type smiTool struct {
	path string
	pre  []string      // put before what is asked (tests)
	wait time.Duration // how long one run may take; smiWait when zero
}

func (t smiTool) run(args []string) (string, error) {
	wait := t.wait
	if wait <= 0 {
		wait = smiWait
	}
	ctx, cancel := context.WithTimeout(context.Background(), wait)
	defer cancel()
	c := exec.CommandContext(ctx, t.path, append(append([]string{}, t.pre...), args...)...)
	c.Env = append(os.Environ(), "LC_ALL=C")
	hide(c)
	out, err := c.Output()
	return string(out), err
}

// look asks for the cards and, with procs, for the processes on them. A
// failure to name the processes is not a failure of the look.
func (t smiTool) look(procs bool) (*smiLook, error) {
	out, err := t.run(smiCardsArgs)
	if err != nil {
		return nil, err
	}
	l := &smiLook{cards: parseSmiCards(out)}
	if len(l.cards) == 0 {
		return nil, errors.New("nvidia-smi named no card")
	}
	if procs {
		if out, err := t.run(smiProcsArgs); err == nil {
			l.procs, l.procsKnown = parseSmiProcs(out)
		}
		l.procsFailed = !l.procsKnown
	}
	return l, nil
}

// smiReader reads the cards with nvidia-smi alone. It is the reader on
// Linux.
type smiReader struct {
	tool    smiTool
	noProcs time.Time // after a failure to name the processes: not asked for them before this
}

// After a failure to name the processes (a driver that cannot), only the
// cards are asked about for this long.
const procsBackOff = time.Minute

func (s *smiReader) Close() {}

func (s *smiReader) Read() (*Reading, error) {
	at := time.Now()
	l, err := s.tool.look(!at.Before(s.noProcs))
	if err != nil {
		return nil, err
	}
	if l.procsFailed {
		s.noProcs = time.Now().Add(procsBackOff)
	}
	r := fromSmi(l)
	r.At = at
	return r, nil
}
