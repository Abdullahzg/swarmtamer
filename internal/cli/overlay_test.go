package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Abdullahzg/swarmtamer/internal/overlay"
	"github.com/Abdullahzg/swarmtamer/internal/state"
)

func TestOverlayInstallsAndRemovesThePage(t *testing.T) {
	s := newSandbox(t)
	page := filepath.Join(s.state, overlay.PageFile)
	data := filepath.Join(s.state, overlay.DataFile)

	// No governor: the page is written, there is no data, and the command says so.
	code, out, errOut := s.run("", "overlay")
	if code != 0 || errOut != "" {
		t.Fatalf("overlay: exit %d, stderr %q\n%s", code, errOut, out)
	}
	for _, want := range []string{"Overlay page: " + page + "\n", overlay.FileURL(page) + "\n", overlay.FileURL(page) + "?scale=1.5&where=0",
		"The governor is not running", "overlay --off", "never full paths", "Nothing is sent anywhere"} {
		if !strings.Contains(out, want) {
			t.Errorf("the answer does not contain %q:\n%s", want, out)
		}
	}
	if b, err := os.ReadFile(page); err != nil || !bytes.Equal(b, overlay.Page()) {
		t.Errorf("the page was not written as embedded (err %v)", err)
	}
	if _, err := os.Stat(data); !os.IsNotExist(err) {
		t.Errorf("data was written although no governor has published anything")
	}

	// With a governor's fresh state the page has data from the first moment.
	pub, _ := json.Marshal(snap(state.Green, 2, ""))
	os.WriteFile(filepath.Join(s.state, "state.json"), pub, 0o600)
	code, out, errOut = s.run("", "overlay")
	if code != 0 || errOut != "" || !strings.Contains(out, "refreshes it once a second") || strings.Contains(out, "is not running") {
		t.Errorf("overlay with a governor: exit %d, stderr %q\n%s", code, errOut, out)
	}
	if b, err := os.ReadFile(data); err != nil || !bytes.HasPrefix(b, []byte("window.__swarm={")) || !bytes.Contains(b, []byte(`"governor":true`)) {
		t.Errorf("the first data was not written (err %v): %s", err, b)
	}

	// --off takes the page and its data and leaves everything else.
	code, out, errOut = s.run("", "overlay", "--off")
	if code != 0 || errOut != "" || !strings.HasPrefix(out, "The overlay page is removed.") {
		t.Errorf("overlay --off: exit %d, stderr %q\n%s", code, errOut, out)
	}
	if got := ls(t, s.state); len(got) != 1 || got[0] != "state.json" {
		t.Errorf("after --off the folder holds %v, want only state.json", got)
	}
	if code, out, _ = s.run("", "overlay", "--off"); code != 0 || out != "There was no overlay page.\n" {
		t.Errorf("a second --off: exit %d, %q", code, out)
	}

	// `web` is the same command under the name the build spec gave it.
	if code, out, _ = s.run("", "web"); code != 0 || !strings.Contains(out, "Overlay page: "+page+"\n") {
		t.Errorf("web: exit %d\n%s", code, out)
	}
	if code, out, _ = s.run("", "web", "--off"); code != 0 || !strings.HasPrefix(out, "The overlay page is removed.") {
		t.Errorf("web --off: exit %d\n%s", code, out)
	}
	if code, _, errOut = s.run("", "overlay", "now"); code != 2 || !strings.Contains(errOut, "takes no arguments") {
		t.Errorf("overlay with an argument: exit %d, stderr %q", code, errOut)
	}
	if _, err := os.Stat(page); !os.IsNotExist(err) {
		t.Errorf("a refused command still wrote the page")
	}
}
