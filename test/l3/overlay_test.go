//go:build l3

package l3

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Abdullahzg/swarmtamer/internal/overlay"
)

func overlayView(t *testing.T, path string) *overlay.View {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	b = bytes.TrimSuffix(bytes.TrimPrefix(b, []byte("window.__swarm=")), []byte(";\n"))
	var v overlay.View
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatalf("the overlay data is not one JSON value: %v\n%s", err, b)
	}
	return &v
}

// The stream overlay with the real program: `overlay` writes the page, the
// running governor keeps its data fresh, `overlay --off` ends that, and after
// `down` the data stops moving, which the page shows as "governor not
// running". No memory load: a light session.
func TestOverlayWithARunningGovernor(t *testing.T) {
	s := startLight(t, "ovl1")
	env := outsideEnv(s)
	t.Cleanup(func() { stopGovernor(t, s, env) })
	page, data := filepath.Join(s.Home, overlay.PageFile), filepath.Join(s.Home, overlay.DataFile)
	wait := func(d time.Duration, what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(d); !ok(); time.Sleep(100 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("timed out after %s waiting for: %s", d, what)
			}
		}
	}
	gone := func(path string) bool {
		_, err := os.Stat(path)
		return os.IsNotExist(err)
	}

	if r := runGov(t, env, s.GovExe, "", "up"); r.code != 0 {
		t.Fatalf("up: exit %d: %s%s", r.code, r.stdout, r.stderr)
	}
	time.Sleep(1500 * time.Millisecond)
	if !gone(data) {
		t.Fatalf("the governor writes overlay data although nobody asked for the page")
	}

	r := runGov(t, env, s.GovExe, "", "overlay")
	if r.code != 0 || r.stderr != "" || !strings.Contains(r.stdout, "Overlay page: "+page) || !strings.Contains(r.stdout, overlay.FileURL(page)) {
		t.Fatalf("overlay: exit %d, stderr %q\n%s", r.code, r.stderr, r.stdout)
	}
	if b, err := os.ReadFile(page); err != nil || !bytes.Equal(b, overlay.Page()) {
		t.Fatalf("the page on disk is not the page in the program (err %v)", err)
	}
	var first *overlay.View
	wait(5*time.Second, "the first overlay data", func() bool {
		first = overlayView(t, data)
		return first != nil
	})
	if age := time.Since(time.UnixMilli(first.At)); age < -time.Second || age > 5*time.Second {
		t.Errorf("the data is stamped %s away from now; the page would call it stale", age)
	}
	if !first.Governor || first.Level == "" || first.Total == "" || first.RoomText == "" || first.Agents == nil {
		t.Errorf("unexpected first view: %+v", first)
	}
	// Refreshed about once a second: three more stamps within five seconds.
	stamps := map[int64]bool{first.At: true}
	wait(6*time.Second, "three refreshes of the data", func() bool {
		if v := overlayView(t, data); v != nil {
			stamps[v.At] = true
		}
		return len(stamps) >= 4
	})

	if r = runGov(t, env, s.GovExe, "", "overlay", "--off"); r.code != 0 || !strings.Contains(r.stdout, "removed") {
		t.Fatalf("overlay --off: exit %d: %s%s", r.code, r.stdout, r.stderr)
	}
	wait(6*time.Second, "the data to be gone for good after --off", func() bool {
		if !gone(data) {
			return false
		}
		time.Sleep(2200 * time.Millisecond) // two publishes
		return gone(data)
	})
	if !gone(page) || !gone(data+".tmp") {
		t.Errorf("--off left the page or a temporary file behind")
	}

	// Back on, then the governor goes: the last data stays where it is and
	// stops moving. The page calls data older than five seconds stale.
	if r = runGov(t, env, s.GovExe, "", "overlay"); r.code != 0 {
		t.Fatalf("overlay again: exit %d: %s%s", r.code, r.stdout, r.stderr)
	}
	wait(5*time.Second, "overlay data after the page came back", func() bool { return overlayView(t, data) != nil })
	if r = runGov(t, env, s.GovExe, "", "down"); r.code != 0 {
		t.Fatalf("down: exit %d: %s%s", r.code, r.stdout, r.stderr)
	}
	last := overlayView(t, data)
	time.Sleep(2500 * time.Millisecond)
	if after := overlayView(t, data); last == nil || after == nil || after.At != last.At {
		t.Errorf("the data kept moving after the governor stopped: %+v then %+v", last, after)
	}
}
