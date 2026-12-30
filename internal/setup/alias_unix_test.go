//go:build !windows

package setup

import (
	"os"
	"testing"
)

// otherSpelling gives a second path to the same folder: a link to it.
func otherSpelling(t *testing.T, dir string) string {
	t.Helper()
	link := dir + "-link"
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	return link
}
