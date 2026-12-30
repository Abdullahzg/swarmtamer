package cli

import (
	"fmt"

	"github.com/Abdullahzg/swarmtamer/internal/brand"
	"github.com/Abdullahzg/swarmtamer/internal/config"
	"github.com/Abdullahzg/swarmtamer/internal/overlay"
)

func init() {
	register(command{name: "overlay", short: "a local web page of the swarm for stream overlays (--off removes it)", run: cmdOverlay})
	// The build spec calls this command `web`; both names do the same.
	register(command{name: "web", hidden: true, run: cmdOverlay})
}

// cmdOverlay installs the stream overlay page, or removes it. The page is a
// local file: nothing listens on a port and nothing leaves the machine.
func cmdOverlay(e *Env, args []string) int {
	fs := newFlags(e, "overlay")
	off := fs.Bool("off", false, "remove the page; the governor stops writing its data")
	if fs.Parse(args) != nil {
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(e.Stderr, "%s: overlay takes no arguments, only --off\n", brand.Name)
		return 2
	}
	paths := config.Locate()
	if *off {
		had, err := overlay.Remove(paths.State)
		switch {
		case err != nil:
			fmt.Fprintf(e.Stderr, "%s: the overlay page could not be removed: %v\n", brand.Name, err)
			return 1
		case had:
			fmt.Fprintln(e.Stdout, "The overlay page is removed. The governor stops writing its data within a second.")
		default:
			fmt.Fprintln(e.Stdout, "There was no overlay page.")
		}
		return 0
	}
	path, err := overlay.Install(paths.State)
	if err != nil {
		fmt.Fprintf(e.Stderr, "%s: the overlay page could not be written: %v\n", brand.Name, err)
		return 1
	}
	// With a governor running the page has data from the first moment.
	s := readState(paths)
	if s != nil {
		overlay.WriteData(paths.State, overlay.Data(s))
	}
	url := overlay.FileURL(path)
	fmt.Fprintf(e.Stdout, "Overlay page: %s\n", path)
	fmt.Fprintf(e.Stdout, "Address:      %s\n\n", url)
	fmt.Fprintln(e.Stdout, "In a streaming program, add a browser source and point it at that file")
	fmt.Fprintln(e.Stdout, "(in OBS: Browser source, tick \"Local file\"). About 820 x 420 is a good start.")
	fmt.Fprintf(e.Stdout, "Options go after ? in the address, for example:\n  %s?scale=1.5&where=0\n", url)
	fmt.Fprintln(e.Stdout, "The full list is at the top of the file. The page shows folder names and")
	fmt.Fprintln(e.Stdout, "what each agent runs, never full paths. Nothing is sent anywhere.")
	if s == nil {
		fmt.Fprintf(e.Stdout, "\nThe governor is not running, and the page says so. Start it with: %s up\n", brand.Name)
	} else {
		fmt.Fprintln(e.Stdout, "\nThe governor refreshes it once a second.")
	}
	fmt.Fprintf(e.Stdout, "Remove it with: %s overlay --off\n", brand.Name)
	return 0
}
