package cli

import (
	"os"

	"golang.org/x/term"
)

// keyReader delivers single key presses while the live view runs. When stdin
// is not a terminal it delivers nothing and the view just refreshes.
type keyReader struct {
	ch    chan byte
	fd    int
	state *term.State
}

func startKeys(e *Env) *keyReader {
	k := &keyReader{fd: -1}
	f, ok := e.Stdin.(*os.File)
	if !ok || !term.IsTerminal(int(f.Fd())) {
		return k
	}
	st, err := term.MakeRaw(int(f.Fd()))
	if err != nil {
		return k
	}
	k.fd, k.state = int(f.Fd()), st
	k.ch = make(chan byte, 8)
	go func() {
		buf := make([]byte, 1)
		for {
			n, err := f.Read(buf)
			if err != nil || n == 0 {
				close(k.ch)
				return
			}
			k.ch <- buf[0]
		}
	}()
	return k
}

func (k *keyReader) stop() {
	if k.state != nil {
		_ = term.Restore(k.fd, k.state)
	}
}
