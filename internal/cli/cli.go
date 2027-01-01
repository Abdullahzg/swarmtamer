// Package cli implements every subcommand of the main binary.
package cli

import (
	"bufio"
	"flag"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"

	"github.com/Abdullahzg/swarmtamer/internal/brand"
)

// Env is what a command runs with. Tests swap the streams.
type Env struct {
	Stdin  io.Reader
	Stdout io.Writer
	Stderr io.Writer

	in *bufio.Reader // what the questions read their answers from
}

type command struct {
	name   string
	short  string
	hidden bool
	run    func(e *Env, args []string) int
}

var commands []command

func register(c command) { commands = append(commands, c) }

func find(name string) *command {
	for i := range commands {
		if commands[i].name == name {
			return &commands[i]
		}
	}
	return nil
}

// Run executes the command line and returns the process exit code.
func Run(args []string) int {
	return RunEnv(&Env{Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr}, args)
}

// RunEnv is Run with explicit streams.
func RunEnv(e *Env, args []string) int {
	// Before anything else, whatever the command: resume what a governor
	// that died left frozen.
	recoverFrozen()
	if len(args) == 0 {
		usage(e.Stdout, banner(e))
		return 0
	}
	switch args[0] {
	case "-h", "--help", "help":
		usage(e.Stdout, banner(e))
		return 0
	case "-v", "--version", "version":
		fmt.Fprintf(e.Stdout, "%s %s\n", brand.Name, brand.Version)
		return 0
	}
	c := find(args[0])
	if c == nil {
		fmt.Fprintf(e.Stderr, "%s: unknown command %q\n\n", brand.Name, args[0])
		usage(e.Stderr, "")
		return 2
	}
	return c.run(e, args[1:])
}

// usage prints the help. logo is the start banner, or "" where there is no
// person at a terminal to show it to; then one plain line says the same.
func usage(w io.Writer, logo string) {
	if logo != "" {
		fmt.Fprint(w, logo)
	} else {
		fmt.Fprintf(w, "%s %s: %s%s\n\n", brand.Name, brand.Version, strings.ToLower(brand.Tagline[:1]), brand.Tagline[1:])
	}
	fmt.Fprintf(w, "Usage: %s <command> [options]\n\nCommands:\n", brand.Name)
	cs := append([]command{}, commands...)
	sort.SliceStable(cs, func(i, j int) bool { return cs[i].name < cs[j].name })
	for _, c := range cs {
		if c.hidden {
			continue
		}
		fmt.Fprintf(w, "  %-12s %s\n", c.name, c.short)
	}
	fmt.Fprintf(w, "\nTurn everything off for one shell: set %s=1\n", brand.Env("DISABLE"))
}

// newFlags builds a flag set that reports errors on the command's stderr.
func newFlags(e *Env, name string) *flag.FlagSet {
	fs := flag.NewFlagSet(brand.Name+" "+name, flag.ContinueOnError)
	fs.SetOutput(e.Stderr)
	return fs
}
