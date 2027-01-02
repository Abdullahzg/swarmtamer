package rig

import (
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// BoxViewMain runs a command that sees the cage it is in as the whole
// machine: inside it /proc/meminfo shows the cage's limit as the total and
// what is left of the cage as available, renewed every 50 ms. It is for
// programs that only know the machine's memory and have no way to be told a
// budget. Nothing outside the command sees the file, and no privileges are
// needed (a user and mount namespace of its own).
func BoxViewMain(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("boxview", flag.ContinueOnError)
	fs.SetOutput(stderr)
	file := fs.String("file", "", "file that holds the view")
	fs.String("run", "", "run id (marker)")
	if fs.Parse(args) != nil || *file == "" || fs.NArg() == 0 {
		return ExitUsage
	}
	cg := cgroupOf(os.Getpid())
	limit, ok := readInt(filepath.Join(cg, "memory.max"))
	if !ok {
		fmt.Fprintln(stderr, "boxview: not inside a memory cage; refusing")
		return ExitUnsafe
	}
	f, err := os.OpenFile(*file, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		fmt.Fprintln(stderr, "boxview:", err)
		return ExitFail
	}
	defer f.Close()
	write := func() {
		used, ok := readInt(filepath.Join(cg, "memory.current"))
		if !ok {
			return
		}
		// Files the kernel can drop at once are available, as in the real file.
		used -= statInt(filepath.Join(cg, "memory.stat"), "inactive_file ")
		used = min(max(used, 0), limit)
		line := func(k string, n int64) string { return fmt.Sprintf("%-16s%10d kB\n", k+":", n>>10) }
		// Always the same length, in one write: a reader never sees half of it.
		f.WriteAt([]byte(line("MemTotal", limit)+line("MemFree", limit-used)+line("MemAvailable", limit-used)+
			line("Buffers", 0)+line("Cached", 0)+line("SwapTotal", 0)+line("SwapFree", 0)), 0)
	}
	write()
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		tick := time.NewTicker(50 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-stop:
				return
			case <-tick.C:
				write()
			}
		}
	}()
	c := exec.Command("unshare", append([]string{"--user", "--map-root-user", "--mount", "sh", "-c",
		`mount --bind "$0" /proc/meminfo && exec "$@"`, *file}, fs.Args()...)...)
	c.Stdout, c.Stderr = stdout, stderr
	return exitCode(c.Run())
}

func statInt(path, key string) int64 {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	for _, l := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(l, key) {
			n, _ := strconv.ParseInt(strings.TrimSpace(l[len(key):]), 10, 64)
			return n
		}
	}
	return 0
}
