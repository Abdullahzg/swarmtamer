package actuate

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"sync"

	"github.com/Abdullahzg/swarmtamer/internal/ipc"
	"github.com/Abdullahzg/swarmtamer/internal/sample"
)

// JournalFile is the freeze journal's name inside the state directory.
const JournalFile = "freeze-journal.json"

// Entry is one frozen process in the freeze journal.
type Entry struct {
	PID    uint32 `json:"pid"`
	Create int64  `json:"create"`
	Name   string `json:"name,omitempty"`
	At     int64  `json:"at,omitempty"` // unix seconds when it was frozen
}

type journalDoc struct {
	V      int     `json:"v"`
	Frozen []Entry `json:"frozen"`
}

// journal is the record of every process the governor has suspended and not
// yet resumed. It is written before a freeze and after a thaw, so whatever
// happens to the governor, the file names everything that may be frozen
// (safety rule S12). An empty journal has no file.
type journal struct {
	path string

	mu sync.Mutex
	m  map[sample.ProcID]Entry
	// damaged is what the file held when it could not be read as written.
	// repair deals with it.
	damaged []byte
}

// A damaged journal is still read for what it holds: each entry starts with
// the same two numbers. A number the damage cut short is not taken for a
// whole one.
var salvage = regexp.MustCompile(`"pid"\s*:\s*(\d+)\s*,\s*"create"\s*:\s*(-?\d+)\s*[,}]`)

func openJournal(path string) *journal {
	j := &journal{path: path, m: map[sample.ProcID]Entry{}}
	if path == "" {
		return j
	}
	b, err := os.ReadFile(path)
	if err != nil || len(b) == 0 {
		return j
	}
	var doc journalDoc
	if json.Unmarshal(b, &doc) == nil {
		for _, e := range doc.Frozen {
			if e.PID != 0 {
				j.m[sample.ProcID{PID: e.PID, Create: e.Create}] = e
			}
		}
		return j
	}
	j.damaged = b
	for _, m := range salvage.FindAllSubmatch(b, -1) {
		pid, err1 := strconv.ParseUint(string(m[1]), 10, 32)
		create, err2 := strconv.ParseInt(string(m[2]), 10, 64)
		if err1 == nil && err2 == nil && pid != 0 {
			j.m[sample.ProcID{PID: uint32(pid), Create: create}] = Entry{PID: uint32(pid), Create: create}
		}
	}
	return j
}

// repair puts a journal that could not be read as written back in order: the
// file is written afresh from what was recovered (or removed when that is
// nothing), and the damaged original is kept beside it for the record. It
// returns a sentence for the log, "" when there was nothing to repair. Only
// the governor, or a command that holds its lock, may call it.
func (j *journal) repair() string {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.damaged == nil {
		return ""
	}
	what := "nothing in it could be recovered"
	switch n := len(j.m); {
	case n == 1:
		what = "1 frozen process was recovered from it"
	case n > 1:
		what = fmt.Sprintf("%d frozen processes were recovered from it", n)
	}
	note := fmt.Sprintf("%s was damaged: %s", JournalFile, what)
	kept := j.path + ".damaged"
	if err := os.WriteFile(kept, j.damaged, 0o600); err == nil {
		note += "; the damaged file is kept as " + filepath.Base(kept)
	}
	if err := j.save(); err != nil {
		return note + fmt.Sprintf("; it could not be written afresh (%v)", err)
	}
	j.damaged = nil
	return note
}

func (j *journal) get(id sample.ProcID) (Entry, bool) {
	j.mu.Lock()
	e, ok := j.m[id]
	j.mu.Unlock()
	return e, ok
}

func (j *journal) len() int {
	j.mu.Lock()
	defer j.mu.Unlock()
	return len(j.m)
}

// entries lists the journal, the oldest process first.
func (j *journal) entries() []Entry {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.sorted()
}

func (j *journal) sorted() []Entry {
	out := make([]Entry, 0, len(j.m))
	for _, e := range j.m {
		out = append(out, e)
	}
	sort.Slice(out, func(a, b int) bool {
		if out[a].Create != out[b].Create {
			return out[a].Create < out[b].Create
		}
		return out[a].PID < out[b].PID
	})
	return out
}

// add records processes that are about to be frozen. When the file cannot be
// written nothing is recorded and the caller must not freeze.
func (j *journal) add(es []Entry) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	var added []sample.ProcID
	for _, e := range es {
		id := sample.ProcID{PID: e.PID, Create: e.Create}
		if _, ok := j.m[id]; !ok {
			j.m[id] = e
			added = append(added, id)
		}
	}
	if err := j.save(); err != nil {
		for _, id := range added {
			delete(j.m, id)
		}
		return err
	}
	return nil
}

// remove drops processes that are running again (or gone).
func (j *journal) remove(ids []sample.ProcID) {
	if len(ids) == 0 {
		return
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	n := len(j.m)
	for _, id := range ids {
		delete(j.m, id)
	}
	if len(j.m) != n {
		// A failed write leaves extra names in the file. That is the safe
		// side: the worst a later thaw does is resume something not frozen.
		_ = j.save()
	}
}

func (j *journal) save() error {
	if j.path == "" {
		return nil
	}
	if len(j.m) == 0 {
		return ipc.RetryFS(func() error { return os.Remove(j.path) })
	}
	b, err := json.Marshal(journalDoc{V: 1, Frozen: j.sorted()})
	if err != nil {
		return err
	}
	tmp := j.path + "." + strconv.Itoa(os.Getpid()) + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	if err := ipc.RetryFS(func() error { return os.Rename(tmp, j.path) }); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}
