package govern

import (
	"encoding/json"
	"sort"
	"time"
)

// Estimates learns how much memory each kind of job really uses, keyed by
// repository, class and command signature. It keeps the peaks of the last few
// finished jobs of a kind and counts the next one at the largest of them.
//
// A bigger run counts at once. A smaller run counts only when every larger
// one has left the window. A low estimate is the dangerous direction, and
// more so since jobs of a measured size are let in by memory fit: a run that
// died early has a small peak because it never got far, and it must not make
// the next ones look small. (An average did exactly that on real processes:
// see TestARunThatDiedEarlyDoesNotShrinkTheEstimate.)
type Estimates struct {
	m     map[string]*estEntry
	dirty bool
}

type estEntry struct {
	// PeakMB is what the next job of this kind is counted as, before the
	// margin: the largest of Recent.
	PeakMB  int   `json:"peak_mb"`
	N       int   `json:"n"`
	LastMB  int   `json:"last_mb"`
	Updated int64 `json:"updated"`
	// Recent holds the peaks of the last estWindow finished jobs, oldest first.
	Recent []int `json:"recent"`
}

const (
	estWindow  = 8
	estMargin  = 1.10
	estMinMB   = 32
	estMaxKeys = 500
	// estSchema is the layout of estimates.json. A file of another layout is
	// left alone and the sizes are learned again.
	estSchema = 2
)

// NewEstimates returns an empty table.
func NewEstimates() *Estimates { return &Estimates{m: map[string]*estEntry{}} }

func estKey(repo, class, sig string) string { return repo + "|" + class + "|" + sig }

// Get returns the learned estimate for a job, if there is one. A job seen in
// another repository is the second choice.
func (e *Estimates) Get(repo, class, sig string) (int, bool) {
	for _, k := range []string{estKey(repo, class, sig), estKey("*", class, sig)} {
		if en := e.m[k]; en != nil && en.N > 0 {
			return max(estMinMB, int(float64(en.PeakMB)*estMargin)), true
		}
	}
	return 0, false
}

// Observe records the peak of a finished job.
func (e *Estimates) Observe(repo, class, sig string, peakMB int, now time.Time) {
	if peakMB <= 0 || class == "" {
		return
	}
	for _, k := range []string{estKey(repo, class, sig), estKey("*", class, sig)} {
		en := e.m[k]
		if en == nil {
			en = &estEntry{}
			e.m[k] = en
		}
		en.Recent = append(en.Recent, peakMB)
		if len(en.Recent) > estWindow {
			en.Recent = append([]int(nil), en.Recent[len(en.Recent)-estWindow:]...)
		}
		en.PeakMB = 0
		for _, mb := range en.Recent {
			en.PeakMB = max(en.PeakMB, mb)
		}
		en.N++
		en.LastMB = peakMB
		en.Updated = now.Unix()
	}
	e.dirty = true
	if len(e.m) > estMaxKeys {
		e.prune()
	}
}

func (e *Estimates) prune() {
	keys := make([]string, 0, len(e.m))
	for k := range e.m {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(a, b int) bool { return e.m[keys[a]].Updated > e.m[keys[b]].Updated })
	for _, k := range keys[estMaxKeys*4/5:] {
		delete(e.m, k)
	}
}

// Dirty reports whether there is something new to save, and clears the flag.
func (e *Estimates) Dirty() bool {
	d := e.dirty
	e.dirty = false
	return d
}

// Len returns the number of keys.
func (e *Estimates) Len() int { return len(e.m) }

// Marshal encodes the table for estimates.json.
func (e *Estimates) Marshal() ([]byte, error) {
	return json.MarshalIndent(struct {
		Schema  int                  `json:"schema"`
		Entries map[string]*estEntry `json:"entries"`
	}{estSchema, e.m}, "", " ")
}

// LoadEstimates decodes estimates.json. Bad data gives an empty table and
// the error, so the caller can log it and carry on. A file written in an
// older layout gives an empty table and no error: nothing is wrong with it,
// its numbers just mean something else.
func LoadEstimates(b []byte) (*Estimates, error) {
	var f struct {
		Schema  int                  `json:"schema"`
		Entries map[string]*estEntry `json:"entries"`
	}
	e := NewEstimates()
	if err := json.Unmarshal(b, &f); err != nil {
		return e, err
	}
	if f.Schema != estSchema {
		return e, nil
	}
	for k, v := range f.Entries {
		if v == nil || v.N <= 0 || len(v.Recent) == 0 || len(v.Recent) > estWindow {
			continue
		}
		v.PeakMB = 0
		ok := true
		for _, mb := range v.Recent {
			ok = ok && mb > 0 && mb < 1<<20
			v.PeakMB = max(v.PeakMB, mb)
		}
		if ok {
			e.m[k] = v
		}
	}
	return e, nil
}
