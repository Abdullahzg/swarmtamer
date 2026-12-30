package setup

import (
	"os"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

// otherSpelling gives a second path to the same folder: its short name
// (A PROJ~1), which is what the temp folder looks like on machines whose user
// name is longer than eight letters. A drive that makes no short names gets a
// link instead.
func otherSpelling(t *testing.T, dir string) string {
	t.Helper()
	if p, err := windows.UTF16PtrFromString(dir); err == nil {
		buf := make([]uint16, 1024)
		if n, err := windows.GetShortPathName(p, &buf[0], uint32(len(buf))); err == nil && n > 0 && int(n) < len(buf) {
			if short := windows.UTF16ToString(buf[:n]); !strings.EqualFold(short, dir) {
				return short
			}
		}
	}
	link := dir + "-link"
	if err := os.Symlink(dir, link); err != nil {
		t.Skipf("this drive makes no short names and a link cannot be made here: %v", err)
	}
	return link
}
