package cli

import (
	"os"
	"strings"

	"golang.org/x/term"

	"github.com/Abdullahzg/swarmtamer/internal/brand"
	"github.com/Abdullahzg/swarmtamer/internal/ui"
)

// banner returns the start banner (the name in big letters) for a person at
// a terminal, and "" for everything else: a pipe, a file, a script, an agent
// reading our output. Only the help, `up` and `demo` ask for it; a hook never
// does. <NAME>_BANNER=0 turns it off, =1 shows it wherever the output goes.
func banner(e *Env) string {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(brand.Env("BANNER")))) {
	case "0", "off", "no", "false":
		return ""
	case "1", "on", "yes", "true":
		return ui.Logo(ui.Options{Color: useColor(e, false)})
	}
	f, ok := e.Stdout.(*os.File)
	if !ok || !term.IsTerminal(int(f.Fd())) {
		return ""
	}
	o := ui.Options{Color: useColor(e, false)}
	if w, _, err := term.GetSize(int(f.Fd())); err == nil && w > 1 {
		o.Width = w - 1 // a line as wide as the window wraps in some terminals
	}
	return ui.Logo(o)
}
