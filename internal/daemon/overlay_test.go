package daemon_test

import (
	"bytes"
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/Abdullahzg/swarmtamer/internal/daemon/daemontest"
	"github.com/Abdullahzg/swarmtamer/internal/overlay"
)

// readOverlay returns the view in the data file, or nil when there is none.
func readOverlay(t *testing.T, path string) *overlay.View {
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

// The stream overlay is opt-in. The governor writes its data while the page
// is installed, keeps it fresh, and stops when the page is removed.
func TestOverlayDataFollowsThePage(t *testing.T) {
	r := daemontest.Start(t, cfgSlots(2), nil)
	data := r.Paths.File(overlay.DataFile)
	until := func(d time.Duration, what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(d); !ok(); time.Sleep(50 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("timed out after %s waiting for: %s", d, what)
			}
			r.State()
		}
	}

	// No page: the state is published and no overlay data is.
	until(4*time.Second, "the first published state", func() bool {
		_, err := os.Stat(r.Paths.File("state.json"))
		return err == nil
	})
	time.Sleep(1200 * time.Millisecond)
	r.State()
	if _, err := os.Stat(data); !os.IsNotExist(err) {
		t.Fatalf("overlay data was written although the page is not installed (%v)", err)
	}

	// The page appears: data follows, and it is current.
	if _, err := overlay.Install(r.Paths.State); err != nil {
		t.Fatal(err)
	}
	var first *overlay.View
	until(5*time.Second, "overlay data after the page was installed", func() bool {
		first = readOverlay(t, data)
		return first != nil
	})
	if age := time.Since(time.UnixMilli(first.At)); age < -time.Second || age > 5*time.Second {
		t.Errorf("the data is stamped %s away from now; the page would call it stale", age)
	}
	if !first.Governor || first.Level != "GREEN" || first.Slots != 2 || first.Agents == nil || first.RoomText == "" {
		t.Errorf("unexpected first view: %+v", first)
	}
	until(5*time.Second, "the data to be refreshed", func() bool {
		v := readOverlay(t, data)
		return v != nil && v.At > first.At
	})

	// The page goes: the data goes with it and is not written again.
	if _, err := overlay.Remove(r.Paths.State); err != nil {
		t.Fatal(err)
	}
	until(5*time.Second, "the data file to be gone for good", func() bool {
		if _, err := os.Stat(data); !os.IsNotExist(err) {
			return false
		}
		time.Sleep(1300 * time.Millisecond) // longer than one publish
		r.State()
		_, err := os.Stat(data)
		return os.IsNotExist(err)
	})
	if _, err := os.Stat(data + ".tmp"); !os.IsNotExist(err) {
		t.Errorf("a temporary data file was left behind")
	}
}
