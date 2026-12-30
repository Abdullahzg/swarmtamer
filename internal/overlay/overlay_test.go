package overlay

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/Abdullahzg/swarmtamer/internal/brand"
	"github.com/Abdullahzg/swarmtamer/internal/state"
)

func sample() *state.Snapshot {
	return &state.Snapshot{Schema: 1, At: time.UnixMilli(1_800_000_000_123), Level: state.Yellow, Mode: "background",
		Slots: 3, Running: 1, Queued: 2, Frozen: 1,
		Mem: state.Mem{Total: 16 << 30, Avail: 3 << 30, UsedPct: 81.26},
		Agents: []state.Agent{
			{N: 1, Name: "claude-code", Label: "api", Where: `~\src\clients\acme-api`, State: state.StateWorking, Procs: 9, Mem: 1536 << 20, CPU: 41.6,
				Now: "pytest -q", Subagents: []state.Subagent{{ID: "a"}, {ID: "b"}}},
			{N: 2, Name: "codex", Where: "/home/someone/secret-project/web/", State: state.StateWaiting, Procs: 4, Mem: 400 << 20,
				Now: "queued #1: " + strings.Repeat("x", 200)},
			{N: 3, Name: "claude-code", Where: "(in codex)", State: state.StateIdle, Parent: 2, Mem: 300 << 20, Now: "-"},
		},
		Observed: []state.Agent{{N: 4, Name: "wsl-vm", Kind: "observe", Where: "-", State: state.StateIdle, Mem: 2 << 30}},
		Queue: []state.Ticket{
			{ID: 7, Cmd: "npm test", Agent: 2, Pos: 1, WaitSecs: 14},
			{ID: 8, Cmd: "cargo build", Pos: 2, WaitSecs: 75.4},
		},
		Leftovers: []state.Proc{{PID: 1}, {PID: 2}}, LeftoverMem: 440 << 20,
		Capacity: state.Capacity{Room: -1, Reason: "memory pressure is YELLOW"},
		Daemon:   &state.Daemon{PID: 4242},
	}
}

func TestBuildShowsTheSwarmAndNoPaths(t *testing.T) {
	got := Build(sample())
	want := View{At: 1_800_000_000_123, Title: brand.Title, Level: "YELLOW", Mode: "background", Governor: true,
		UsedPct: 81.3, Free: "3.0 GB", Total: "16.0 GB", Slots: 3, Running: 1, Queued: 2, Frozen: 1,
		Agents: []Row{
			{N: 1, Name: "api", Where: "acme-api", State: "working", Procs: 9, Mem: "1.50 GB", MemMB: 1536, CPU: 42, Now: "pytest -q", Sub: 2},
			{N: 2, Name: "codex", Where: "web", State: "waiting slot", Procs: 4, Mem: "0.39 GB", MemMB: 400,
				Now: "queued #1: " + strings.Repeat("x", maxNow-12) + "…"},
			{N: 3, Name: "claude-code", Where: "", State: "idle", Mem: "0.29 GB", MemMB: 300, Child: true},
			{N: 4, Name: "wsl-vm", Where: "", State: "observe-only", Mem: "2.00 GB", MemMB: 2048},
		},
		Queue:     []Wait{{Pos: 2, Cmd: "cargo build", Wait: "1:15"}},
		Leftovers: 2, LeftoverMem: "0.43 GB", Room: 0, RoomText: "no room for more agents right now"}
	if !reflect.DeepEqual(got, want) {
		g, _ := json.MarshalIndent(got, "", " ")
		w, _ := json.MarshalIndent(want, "", " ")
		t.Errorf("Build:\n--- got\n%s\n--- want\n%s", g, w)
	}
	// A stream must not show where on the disk the work lives.
	data := string(Data(sample()))
	for _, private := range []string{"clients", "someone", "secret-project", "home", "src"} {
		if strings.Contains(data, private) {
			t.Errorf("the data file gives away a folder above the last one (%q):\n%s", private, data)
		}
	}
}

func TestFolder(t *testing.T) {
	for in, want := range map[string]string{
		"": "", "-": "", "~": "", "(in claude)": "", `C:\`: "", "C:": "", "/": "",
		"~/code/app": "app", `C:\Users\me\code\app\`: "app", "app": "app", "/srv/www//": "www",
	} {
		if got := folder(in); got != want {
			t.Errorf("folder(%q) = %q, want %q", in, got, want)
		}
	}
}

// The data file is a script. Whatever a process or folder is called, it must
// stay one assignment of one JSON value.
func TestDataIsOneSafeAssignment(t *testing.T) {
	s := sample()
	s.Agents[0].Now = `</script><script>alert(1)</script> "; window.x=1; //` + "\u2028\n"
	s.Agents[0].Label = "<img src=x onerror=alert(1)>"
	data := Data(s)
	const head, tail = "window.__swarm=", ";\n"
	if !bytes.HasPrefix(data, []byte(head)) || !bytes.HasSuffix(data, []byte(tail)) {
		t.Fatalf("unexpected shape: %s", data)
	}
	body := data[len(head) : len(data)-len(tail)]
	var v View
	if err := json.Unmarshal(body, &v); err != nil {
		t.Fatalf("the value is not JSON: %v\n%s", err, body)
	}
	if v.Agents[0].Name != s.Agents[0].Label || !strings.HasPrefix(v.Agents[0].Now, "</script><script>alert(1)") {
		t.Errorf("the text did not survive the round trip: %+v", v.Agents[0])
	}
	for _, bad := range []string{"<", ">", "&", "\u2028", "\u2029", "\n"} {
		if bytes.Contains(body, []byte(bad)) {
			t.Errorf("the value holds a raw %q, which can end or break a script:\n%s", bad, body)
		}
	}
	// An empty swarm is still a complete value: the page reads lists, never null.
	empty := string(Data(&state.Snapshot{Schema: 1, At: time.Now(), Level: state.Green}))
	for _, want := range []string{`"agents":[]`, `"queue":[]`, `"governor":false`} {
		if !strings.Contains(empty, want) {
			t.Errorf("an empty snapshot gives no %s:\n%s", want, empty)
		}
	}
}

// The page is shown on streams and loaded from a local file: it must not
// load, send or run anything from anywhere else, and it must never turn text
// into markup.
func TestPageIsSelfContained(t *testing.T) {
	p := string(Page())
	if len(p) < 2000 || !strings.HasPrefix(p, "<!doctype html>") || !strings.Contains(p, DataFile) {
		t.Fatalf("the page is not embedded as expected (%d bytes)", len(p))
	}
	for _, bad := range []string{"http://", "https://", "//cdn", "@import", "url(", "fetch(", "XMLHttpRequest", "WebSocket",
		"EventSource", "sendBeacon", "innerHTML", "outerHTML", "insertAdjacentHTML", "document.write", "eval(", "new Function",
		"localStorage", "sessionStorage", "document.cookie", "<link", "<iframe", "<img"} {
		if strings.Contains(p, bad) {
			t.Errorf("the page contains %q", bad)
		}
	}
	// One script file is loaded, and it is the data file beside the page.
	srcs := regexp.MustCompile(`\.src\s*=\s*([^;]+);`).FindAllStringSubmatch(p, -1)
	if len(srcs) != 1 || !strings.HasPrefix(strings.TrimSpace(srcs[0][1]), "'"+DataFile+"?'") {
		t.Errorf("the page should load exactly the data file, found %v", srcs)
	}
	if regexp.MustCompile(`<script[^>]+src=`).MatchString(p) {
		t.Errorf("the page has a script tag with a fixed source")
	}
	// The page is in step with the data: every field it reads exists.
	fields := map[string]bool{}
	for _, typ := range []reflect.Type{reflect.TypeOf(View{}), reflect.TypeOf(Row{}), reflect.TypeOf(Wait{})} {
		for i := 0; i < typ.NumField(); i++ {
			fields[strings.Split(typ.Field(i).Tag.Get("json"), ",")[0]] = true
		}
	}
	for _, m := range regexp.MustCompile(`\b(?:d|a|queue\[i\]|agents\[i\])\.([a-z_]+)\b`).FindAllStringSubmatch(p, -1) {
		if name := m[1]; !fields[name] && name != "length" {
			t.Errorf("the page reads %q, which the data does not have", name)
		}
	}
	// The name of the program comes from the data, so the page needs no edit
	// when the name changes.
	if strings.Contains(strings.ToLower(p), brand.Name) {
		t.Errorf("the page spells out the program's name")
	}
}

func TestInstallWriteAndRemove(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	if Installed(dir) {
		t.Fatal("installed before anything was written")
	}
	path, err := Install(dir)
	if err != nil || path != filepath.Join(dir, PageFile) || !Installed(dir) {
		t.Fatalf("Install: %q, %v", path, err)
	}
	if b, _ := os.ReadFile(path); !bytes.Equal(b, Page()) {
		t.Errorf("the installed page differs from the embedded one")
	}
	if err := WriteData(dir, Data(sample())); err != nil {
		t.Fatal(err)
	}
	if err := WriteData(dir, nil); err != nil {
		t.Errorf("no data should be a no-op, got %v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, DataFile)); !bytes.Equal(b, Data(sample())) {
		t.Errorf("the data file does not hold the data")
	}
	os.WriteFile(filepath.Join(dir, "config.toml"), []byte("slots = 2\n"), 0o600)
	had, err := Remove(dir)
	if !had || err != nil || Installed(dir) {
		t.Errorf("Remove: had %v, err %v, still installed %v", had, err, Installed(dir))
	}
	es, _ := os.ReadDir(dir)
	if len(es) != 1 || es[0].Name() != "config.toml" {
		t.Errorf("Remove should take the page and its data and nothing else, left %v", es)
	}
	if had, err = Remove(dir); had || err != nil {
		t.Errorf("a second Remove: had %v, err %v", had, err)
	}
	// A directory of that name is not the page.
	os.Mkdir(filepath.Join(dir, PageFile), 0o700)
	if Installed(dir) {
		t.Errorf("a directory was taken for the page")
	}
}

func TestFileURL(t *testing.T) {
	for in, want := range map[string]string{
		"/home/me/.local/state/x/overlay.html": "file:///home/me/.local/state/x/overlay.html",
		"C:/Users/A B/App Data/overlay.html":   "file:///C:/Users/A%20B/App%20Data/overlay.html",
		"/tmp/a#b?c%d/é.html":                  "file:///tmp/a%23b%3Fc%25d/%C3%A9.html",
	} {
		if got := FileURL(in); got != want {
			t.Errorf("FileURL(%q) = %q, want %q", in, got, want)
		}
	}
}

// By memory fit there is no "running/slots" to show (DECISIONS.md D-062):
// the page is given the ceiling and shows the running count alone.
func TestBuildPassesTheCeilingForMeasuredJobs(t *testing.T) {
	s := sample()
	if v := Build(s); v.Pack != 0 || strings.Contains(string(Data(s)), `"pack"`) {
		t.Errorf("a fixed count: pack %d in the view, data %s", v.Pack, Data(s))
	}
	s.Pack = 12
	if v := Build(s); v.Pack != 12 || !strings.Contains(string(Data(s)), `"pack":12`) {
		t.Errorf("by memory fit: pack %d in the view, data %s", v.Pack, Data(s))
	}
	if p := string(Page()); !strings.Contains(p, "d.pack > 0") {
		t.Error("the page never looks at the ceiling, so it would show running/slots")
	}
}

// The page counts the whole machine as 100%, like every other view: on 12
// processors, 3.72 cores kept busy is 31%.
func TestBuildShowsCPUAsAShareOfTheWholeMachine(t *testing.T) {
	s := sample()
	s.Host = state.Host{NumCPU: 12}
	s.Agents[0].CPU = 372
	if got := Build(s).Agents[0].CPU; got != 31 {
		t.Errorf("372 per core on 12 processors is shown as %v, want 31", got)
	}
}
