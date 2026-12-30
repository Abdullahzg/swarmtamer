// Package overlay is the web page for stream overlays. There is no server and
// no port: the page is one self-contained local file, and while it is
// installed the governor writes a small data file beside it once a second.
// The page loads that file with a script tag, which works from a file:// URL
// (a browser source in a streaming program) where reading files any other way
// is blocked.
//
// The page is shown to an audience, so the data file carries less than the
// terminal views do: the last folder name only, never a path.
package overlay

import (
	_ "embed"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/Abdullahzg/swarmtamer/internal/brand"
	"github.com/Abdullahzg/swarmtamer/internal/state"
	"github.com/Abdullahzg/swarmtamer/internal/ui"
)

const (
	// PageFile is the page. While it exists in the state directory the
	// governor keeps DataFile fresh.
	PageFile = "overlay.html"
	// DataFile is a script that sets window.__swarm to a View.
	DataFile = "overlay.js"

	maxNow  = 64 // characters of "what it is doing now" worth showing on a stream
	maxRows = 40 // more agent rows than any overlay can show
)

//go:embed overlay.html
var page []byte

// Page returns the page.
func Page() []byte { return page }

// View is what the page draws.
type View struct {
	At       int64   `json:"at"` // Unix milliseconds, on the governor's clock
	Title    string  `json:"title"`
	Level    string  `json:"level"`
	Mode     string  `json:"mode"`
	Governor bool    `json:"governor"`
	Budget   bool    `json:"budget,omitempty"`
	UsedPct  float64 `json:"used_pct"`
	Free     string  `json:"free"`
	Total    string  `json:"total"`

	Slots   int `json:"slots"`
	Pack    int `json:"pack,omitempty"` // above zero: heavy jobs go by memory fit, not by a count
	Running int `json:"running"`
	Queued  int `json:"queued"`
	Frozen  int `json:"frozen"`

	Agents []Row  `json:"agents"`
	More   int    `json:"more,omitempty"` // agents left out of Agents
	Queue  []Wait `json:"queue"`

	Leftovers   int    `json:"leftovers"`
	LeftoverMem string `json:"leftover_mem,omitempty"`
	Room        int    `json:"room"`
	RoomText    string `json:"room_text"`
}

// Row is one agent.
type Row struct {
	N     int     `json:"n"`
	Name  string  `json:"name"`
	Where string  `json:"where"` // the last folder name, or empty
	State string  `json:"state"`
	Procs int     `json:"procs"`
	Mem   string  `json:"mem"`
	MemMB int     `json:"mem_mb"`
	CPU   float64 `json:"cpu"`
	Now   string  `json:"now"`
	Sub   int     `json:"sub,omitempty"`   // subagents
	Child bool    `json:"child,omitempty"` // runs inside another agent
}

// Wait is a queued job that belongs to no agent row.
type Wait struct {
	Pos  int    `json:"pos"`
	Cmd  string `json:"cmd"`
	Wait string `json:"wait"`
}

// folder keeps the last folder name of a place and drops the rest: a stream
// should not show where on the disk someone's work lives.
func folder(where string) string {
	if where == "" || where == "-" || where == "~" || strings.HasPrefix(where, "(") {
		return ""
	}
	where = strings.TrimRight(where, `/\`)
	if i := strings.LastIndexAny(where, `/\`); i >= 0 {
		where = where[i+1:]
	}
	if strings.HasSuffix(where, ":") { // a bare drive
		return ""
	}
	return where
}

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

// Build turns a snapshot into what the page draws.
func Build(s *state.Snapshot) View {
	v := View{At: s.At.UnixMilli(), Title: brand.Title, Level: s.Level, Mode: s.Mode, Governor: s.Daemon != nil,
		Budget: s.Mem.Budget, UsedPct: float64(int(s.Mem.UsedPct*10+0.5)) / 10, Free: ui.GB1(s.Mem.Avail), Total: ui.GB1(s.Mem.Total),
		Slots: s.Slots, Pack: s.Pack, Running: s.Running, Queued: s.Queued, Frozen: s.Frozen,
		Agents: []Row{}, Queue: []Wait{},
		Leftovers: len(s.Leftovers), Room: max(0, s.Capacity.Room), RoomText: ui.CapacityLine(s)}
	if v.Leftovers > 0 {
		v.LeftoverMem = ui.GB(s.LeftoverMem)
	}
	for _, list := range [][]state.Agent{s.Agents, s.Observed} {
		for _, a := range list {
			if len(v.Agents) == maxRows {
				v.More++
				continue
			}
			r := Row{N: a.N, Name: a.Name, Where: folder(a.Where), State: a.State, Procs: a.Procs, Mem: ui.GB(a.Mem),
				MemMB: int(a.Mem >> 20), CPU: float64(int(ui.Share(a.CPU, s) + 0.5)), Now: clip(a.Now, maxNow), Sub: len(a.Subagents), Child: a.Parent != 0}
			if a.Label != "" && a.Label != a.Name {
				r.Name = a.Label
			}
			if a.Kind == "observe" {
				r.State = "observe-only"
			}
			if r.Now == "-" { // the terminal's sign for "nothing"; a blank reads better here
				r.Now = ""
			}
			v.Agents = append(v.Agents, r)
		}
	}
	for _, q := range s.Queue {
		if q.Agent != 0 {
			continue // shown in the agent's own row
		}
		v.Queue = append(v.Queue, Wait{Pos: q.Pos, Cmd: clip(q.Cmd, maxNow), Wait: ui.Clock(q.WaitSecs)})
	}
	return v
}

// Data returns the contents of DataFile for a snapshot. encoding/json escapes
// <, > and &, so nothing a process is named can end the script early.
func Data(s *state.Snapshot) []byte {
	b, err := json.Marshal(Build(s))
	if err != nil {
		return nil
	}
	return append(append([]byte("window.__swarm="), b...), ";\n"...)
}

func write(path string, b []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

// Install writes the page into dir and returns its path.
func Install(dir string) (string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	path := filepath.Join(dir, PageFile)
	return path, write(path, page)
}

// Installed reports whether the page is in dir.
func Installed(dir string) bool {
	fi, err := os.Stat(filepath.Join(dir, PageFile))
	return err == nil && fi.Mode().IsRegular()
}

// WriteData replaces the data file in dir. A browser that is reading the old
// file at that instant can make the replacement fail; the next one, a second
// later, goes through.
func WriteData(dir string, data []byte) error {
	if len(data) == 0 {
		return nil
	}
	return write(filepath.Join(dir, DataFile), data)
}

// Remove takes the page and its data out of dir. It reports whether there
// was anything to remove.
func Remove(dir string) (bool, error) {
	had := false
	var first error
	for _, name := range []string{PageFile, DataFile, PageFile + ".tmp", DataFile + ".tmp"} {
		err := os.Remove(filepath.Join(dir, name))
		if err == nil {
			had = true
		} else if !os.IsNotExist(err) && first == nil {
			first = err
		}
	}
	return had, first
}

// FileURL is the address of a local file for a browser.
func FileURL(path string) string {
	p := filepath.ToSlash(path)
	var b strings.Builder
	b.WriteString("file://")
	if !strings.HasPrefix(p, "/") {
		b.WriteByte('/') // C:/x becomes file:///C:/x
	}
	const hex = "0123456789ABCDEF"
	for i := 0; i < len(p); i++ {
		c := p[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', strings.IndexByte("/-_.~:", c) >= 0:
			b.WriteByte(c)
		default:
			b.WriteByte('%')
			b.WriteByte(hex[c>>4])
			b.WriteByte(hex[c&15])
		}
	}
	return b.String()
}
