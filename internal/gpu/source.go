package gpu

import (
	"sync"
	"sync/atomic"
	"time"
)

// Source keeps one Reader and its last reading for whoever wants to look.
// It reads only when asked to, so the cards cost nothing while nobody is
// looking. A read runs beside the caller, who waits for it only as long as
// it wants to: where a read runs a program, that program can take seconds
// (waking a sleeping card does). Every method is safe on a nil Source, which
// never has a reading, and safe to call from several goroutines.
type Source struct {
	mu   sync.Mutex
	open func() (Reader, error)
	r    Reader
	last *Reading
	// shown is last again, for Latest: the governor asks Latest on every
	// beat, and a beat must never wait for a read that is under way.
	shown atomic.Pointer[Reading]
	fails int
	retry time.Time // no new attempt before this
	off   bool      // nothing to read on this machine, or it kept failing, or closed
	// busy is there while a read is under way and is closed when it ends.
	// Only that read touches r until then.
	busy chan struct{}
	// every is the least time between two reads, whatever a caller asks
	// for: where a read runs a program (Linux), a view that redraws every
	// second must not run it every second.
	every time.Duration
}

// NewSource returns a Source on this machine's cards. Nothing is opened
// until the first look.
func NewSource() *Source {
	s := NewSourceOf(Open)
	s.every = readEvery
	return s
}

// NewSourceOf is NewSource with another way to open the reader (tests).
func NewSourceOf(open func() (Reader, error)) *Source { return &Source{open: open} }

// Fixed returns a Source that always gives the same reading (tests).
func Fixed(r *Reading) *Source {
	return NewSourceOf(func() (Reader, error) { return fixed{r}, nil })
}

type fixed struct{ r *Reading }

func (f fixed) Read() (*Reading, error) {
	c := *f.r
	c.At = time.Now()
	return &c, nil
}
func (fixed) Close() {}

const (
	retryAfter = 30 * time.Second
	giveUpAt   = 5 // failed reads in a row
)

// shownFor is how old the last reading may be to stand in for one that is
// still under way.
const shownFor = 10 * time.Second

// Fresh returns a reading no older than maxAge, reading the cards when the
// last one is older; with a maxAge of zero it always reads. It waits for
// the read however long it takes, and returns nil when there is nothing to
// read.
func (s *Source) Fresh(maxAge time.Duration) *Reading { return s.Look(maxAge, -1, -1) }

// Look is Fresh for a view that must not be held up. It waits for a read at
// most `first` when it has nothing to show yet, and at most `next` when the
// last reading is recent enough to stand in. A read that takes longer goes
// on by itself and is there for a later look. A negative wait has no limit.
func (s *Source) Look(maxAge, first, next time.Duration) *Reading {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	now := time.Now()
	wait := first
	if s.last != nil {
		age := now.Sub(s.last.At)
		if (maxAge > 0 && age <= maxAge) || age < s.every {
			defer s.mu.Unlock()
			return s.last
		}
		if age <= shownFor {
			wait = next
		}
	}
	if s.busy == nil {
		if s.off || now.Before(s.retry) {
			s.mu.Unlock()
			return nil
		}
		s.busy = make(chan struct{})
		go s.read(s.busy)
	}
	busy := s.busy
	s.mu.Unlock()

	done := true
	if wait < 0 {
		<-busy
	} else {
		t := time.NewTimer(wait)
		defer t.Stop()
		select {
		case <-busy:
		case <-t.C:
			done = false
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.last != nil && (done || time.Since(s.last.At) <= shownFor) {
		return s.last
	}
	return nil
}

// read does one read, apart from whoever asked for it.
func (s *Source) read(busy chan struct{}) {
	s.mu.Lock()
	r := s.r
	s.mu.Unlock()
	var rd *Reading
	var err error
	opened := r != nil
	if !opened {
		if r, err = s.open(); err == nil {
			opened = true
		}
	}
	if opened {
		rd, err = r.Read()
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	defer close(busy)
	s.busy = nil
	switch {
	case !opened:
		// ErrNone or not: a machine where the reader cannot even be opened
		// will not have one a minute later.
		s.off = true
		return
	case err != nil || rd == nil:
		s.last = nil
		s.shown.Store(nil)
		s.fails++
		s.retry = time.Now().Add(retryAfter)
		if s.fails >= giveUpAt {
			s.off = true
		}
	default:
		s.fails = 0
		s.last = rd
		s.shown.Store(rd)
	}
	s.r = r
	if s.off { // gave up, or closed while the read was under way
		r.Close()
		s.r = nil
	}
}

// Prime opens the reader without reading, so that a look a moment later has
// something to measure a busy share against and need not wait for it.
func (s *Source) Prime() {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.r != nil || s.off || s.busy != nil {
		return
	}
	r, err := s.open()
	if err != nil {
		s.off = true
		return
	}
	s.r = r
}

// Latest returns the last reading if it is no older than maxAge, without
// reading anything and without waiting for a read that is under way.
func (s *Source) Latest(maxAge time.Duration) *Reading {
	if s == nil {
		return nil
	}
	if r := s.shown.Load(); r != nil && time.Since(r.At) <= maxAge {
		return r
	}
	return nil
}

// Close lets go of the reader; if a read is under way, when that ends.
func (s *Source) Close() {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.off = true
	if s.r != nil && s.busy == nil {
		s.r.Close()
		s.r = nil
	}
}
