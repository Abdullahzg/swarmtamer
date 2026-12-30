package cli

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

// `top` on a pipe prints one frame and returns. Found by a real-session test
// that called `top --tree` through a pipe and waited until it was ended: the
// live view is for a person at a terminal, and an agent or a script that runs
// `top` must get an answer.
func TestTopOnAPipePrintsOneFrameAndReturns(t *testing.T) {
	newSandbox(t)
	for _, args := range [][]string{{"top"}, {"top", "--tree"}} {
		var out, errb bytes.Buffer
		done := make(chan int, 1)
		go func() {
			done <- RunEnv(&Env{Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errb}, args)
		}()
		select {
		case code := <-done:
			if code != 0 || out.Len() == 0 || strings.Contains(out.String(), "\x1b[?1049h") {
				t.Errorf("%v on a pipe: exit %d, %d bytes, stderr %q", args, code, out.Len(), errb.String())
			}
		case <-time.After(20 * time.Second):
			t.Fatalf("%v on a pipe did not return: it must print one frame and exit", args)
		}
	}
}
