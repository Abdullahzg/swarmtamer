// Command dev is the project's task runner (there is no Makefile because it
// must work on Windows). Usage: go run ./tools/dev <task> [args]
//
//	build        build both binaries into bin/
//	test         unit and contract tests (L1, L2): go test ./...
//	lint         gofmt check and go vet for windows, linux and darwin
//	l3           integration tests against real processes in a small cage
//	triptest     the watchdog's own trip test
//	sync-wsl     copy the tree into the WSL clone (~/src/<name>)
//	wsl <task>   sync, then run a task inside WSL (compiles inside the VM)
//	wsl-unit     Linux unit tests: built here, only run inside WSL
//	wsl-l3       Linux trip test and integration tests: built here, run inside WSL
//	gate         lint + test + triptest + l3 here, then wsl-unit and wsl-l3
//	ladder       the stress ladder: 1 to 16 simulated agents with the governor (needs 6 GB free)
//	bench        the benchmark: with and without the governor, results in bench/ (needs 6 GB free)
//	swarm        real Claude Code sessions on the small projects in examples/swarm, all at once (needs 6 GB free;
//	             spends Claude usage unless --rehearse sim or --rehearse nokey)
//	readme       rewrite the generated parts of README.md from the recorded files
//	overlay-preview  the stream overlay page with made-up data on 127.0.0.1 (stops by itself)
//	release      cross-compile into dist/: one archive per platform and checksums.txt
//	pkg          packaging tests: release build and install scripts from a local folder
package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/Abdullahzg/swarmtamer/internal/rig"
)

const name = "swarmtamer"

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: go run ./tools/dev build|test|lint|l3|triptest|ladder|bench|rehearse|cap|soak|swarm|readme|overlay-preview|release|pkg|sync-wsl|wsl <task>|wsl-unit|wsl-pkg|wsl-l3|gate")
		os.Exit(2)
	}
	root, err := repoRoot()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Chdir(root)
	os.Exit(task(root, os.Args[1], os.Args[2:]))
}

func repoRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir, nil
		}
		up := filepath.Dir(dir)
		if up == dir {
			return "", fmt.Errorf("no go.mod found above the working directory")
		}
		dir = up
	}
}

func sh(env []string, args ...string) int {
	fmt.Fprintln(os.Stderr, "+", strings.Join(args, " "))
	c := exec.Command(args[0], args[1:]...)
	c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stdout, os.Stderr
	c.Env = append(os.Environ(), env...)
	if err := c.Run(); err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			return ee.ExitCode()
		}
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}

func exe(n string) string {
	if runtime.GOOS == "windows" {
		n += ".exe"
	}
	return filepath.Join("bin", n)
}

func task(root, t string, args []string) int {
	switch t {
	case "build":
		os.MkdirAll("bin", 0o755)
		return sh(nil, "go", "build", "-trimpath", "-o", "bin/", "./cmd/...")
	case "test":
		// -count=1: a gate must run the tests, not reuse an earlier result.
		a := append([]string{"go", "test", "-count=1"}, args...)
		if len(args) == 0 {
			a = append(a, "./...")
		}
		return sh(nil, a...)
	case "lint":
		out, _ := exec.Command("gofmt", "-l", ".").Output()
		if s := strings.TrimSpace(string(out)); s != "" {
			fmt.Fprintln(os.Stderr, "gofmt needed for:\n"+s)
			return 1
		}
		for _, goos := range []string{"windows", "linux", "darwin"} {
			if code := sh([]string{"GOOS=" + goos}, "go", "vet", "-tags", "l3,pkg,capacity,real,soak", "./..."); code != 0 {
				return code
			}
		}
		return 0
	case "triptest":
		if code := task(root, "build", nil); code != 0 {
			return code
		}
		// Exit code 4 is the rig's preflight saying "not enough free memory
		// right now". Compiling just before this step uses memory for a
		// moment (most of all inside the WSL VM), so wait for it to come
		// back. The bar itself is the rig's and is not touched here.
		code := sh(nil, exe(name+"-sim"), "triptest")
		for try := 1; code == 4 && try <= 6; try++ {
			fmt.Printf("== triptest refused for lack of free memory; waiting 20 s (retry %d of 6)\n", try)
			time.Sleep(20 * time.Second)
			code = sh(nil, exe(name+"-sim"), "triptest")
		}
		return code
	case "l3":
		if code := task(root, "build", nil); code != 0 {
			return code
		}
		a := append([]string{"go", "test", "-tags", "l3", "-count=1", "-p", "1", "-timeout", "45m"}, args...)
		return sh(nil, append(a, "./test/...")...)
	case "bench", "ladder":
		// The benchmark (spec 8.5) or the stress ladder (safety rule S4). Both
		// go through the safety rig's stress preflight and refuse without room.
		if code := task(root, "build", nil); code != 0 {
			return code
		}
		a := []string{exe(name + "-sim"), "bench"}
		if t == "ladder" {
			a = append(a, "--ladder")
		}
		return sh(nil, append(a, args...)...)
	case "rehearse":
		// The benchmark's plan in a small cage, under the integration tests'
		// rule: proves the pipeline and gives small-scale figures when the
		// machine cannot spare a stress cage. Not the benchmark; its rows go
		// to bench/rehearsal.csv. `rehearse --ladder` is the ladder's plan.
		if code := task(root, "build", nil); code != 0 {
			return code
		}
		time.Sleep(5 * time.Second) // the compiler's memory comes back
		return sh(nil, append([]string{exe(name + "-sim"), "bench", "--rehearsal"}, args...)...)
	case "cap", "soak":
		// T-CAP-01, the host capacity test: it loads the real machine up to
		// its YELLOW line, so it is not part of `l3`. And the soak (L7): about
		// 35 minutes of mixed load in small cages. For both the test program
		// is built first and run afterwards: nothing compiles while it runs.
		if code := task(root, "build", nil); code != 0 {
			return code
		}
		tag, test, limit := "capacity", "^TestHostCapacity$", "-test.timeout=15m"
		if t == "soak" {
			tag, test, limit = "soak", "^TestSoak$", "-test.timeout=60m"
		}
		bin := filepath.Join(root, ".tmp", "l3bin", t+".test")
		if runtime.GOOS == "windows" {
			bin += ".exe"
		}
		os.MkdirAll(filepath.Dir(bin), 0o755)
		if code := sh(nil, "go", "test", "-tags", "l3,"+tag, "-c", "-o", bin, "./test/l3"); code != 0 {
			return code
		}
		time.Sleep(5 * time.Second) // the compiler's memory comes back
		fmt.Fprintln(os.Stderr, "+", bin, "-test.run", test, "-test.v (in test/l3)")
		c := exec.Command(bin, "-test.run", test, "-test.v", "-test.count=1", limit)
		c.Dir = filepath.Join(root, "test", "l3")
		c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stdout, os.Stderr
		if err := c.Run(); err != nil {
			if ee, ok := err.(*exec.ExitError); ok {
				return ee.ExitCode()
			}
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		return 0
	case "readme", "social":
		// Rewrites the generated parts of README.md (sample view, benchmark,
		// hook speed) from the recorded files.
		return taskReadme(root)
	case "overlay-preview":
		// The stream overlay page with made-up data, on 127.0.0.1 only.
		return taskOverlayPreview(root, args)
	case "release":
		return release(root, args)
	case "pkg":
		// Packaging tests: the release build and both install scripts against
		// a local folder of release files.
		a := append([]string{"go", "test", "-tags", "pkg", "-count=1", "-timeout", "15m"}, args...)
		return sh(nil, append(a, "./test/pkg/")...)
	case "sync-wsl":
		return wsl(root, "true")
	case "wsl":
		if len(args) == 0 {
			fmt.Fprintln(os.Stderr, "usage: wsl <task> [args]   or   wsl -- <command>")
			return 2
		}
		if args[0] == "--" {
			return wsl(root, strings.Join(args[1:], " "))
		}
		need := unitRoomMB
		if args[0] == "l3" || args[0] == "triptest" || args[0] == "gate" {
			need = hostRoomMB // these start test processes inside the VM (D-020)
		}
		if code := waitHostRoom(need); code != 0 {
			return code
		}
		return wsl(root, "go run ./tools/dev "+strings.Join(args, " "))
	case "wsl-unit":
		tests, code := linuxBuild(root)
		if code != 0 {
			return code
		}
		if code := waitHostRoom(unitRoomMB); code != 0 {
			return code
		}
		var b strings.Builder
		b.WriteString(linuxInstall + "fail=0\n")
		for _, t := range tests {
			if t.dir == "test/l3" {
				continue
			}
			fmt.Fprintf(&b, "echo \"== linux unit: %s\"\n(cd \"$dst/%s\" && \"$tests/%s\" -test.count=1 -test.timeout=10m) || fail=1\n", t.dir, t.dir, t.bin)
		}
		b.WriteString("exit $fail\n")
		return wsl(root, b.String())
	case "wsl-l3":
		if _, code := linuxBuild(root); code != 0 {
			return code
		}
		if code := waitHostRoom(hostRoomMB); code != 0 {
			return code
		}
		return wsl(root, linuxInstall+`code=4
for try in 1 2 3 4 5 6 7; do
  set +e; bin/`+name+`-sim triptest; code=$?; set -e
  [ $code -ne 4 ] && break
  echo "== triptest refused for lack of free memory; waiting 20 s (retry $try of 6)"; sleep 20
done
[ $code -ne 0 ] && exit $code
cd "$dst/test/l3" && "$tests/test_l3.test" -test.count=1 -test.timeout=45m -test.v `+strings.Join(args, " ")+`
`)
	case "wsl-pkg":
		// The packaging tests on Linux: install.sh for real, in a scratch home,
		// against release files built here. The test program is built here too
		// (nothing compiles inside the VM, D-022).
		out := filepath.Join(root, ".tmp", "linux-pkg")
		os.RemoveAll(out)
		os.MkdirAll(out, 0o755)
		env := []string{"GOOS=linux", "GOARCH=amd64", "CGO_ENABLED=0"}
		if code := sh(env, "go", "test", "-c", "-trimpath", "-tags", "pkg", "-o", filepath.ToSlash(filepath.Join(".tmp", "linux-pkg", "test_pkg.test")), "./test/pkg"); code != 0 {
			return code
		}
		if code := release(root, []string{"--out=" + filepath.Join(out, "dist"), "--only=windows/amd64,linux/amd64"}); code != 0 {
			return code
		}
		if code := waitHostRoom(unitRoomMB); code != 0 {
			return code
		}
		return wsl(root, `pkg="$src/.tmp/linux-pkg"
cd "$dst/test/pkg" && `+strings.ToUpper(name)+`_PKG_DIST="$pkg/dist" "$pkg/test_pkg.test" -test.count=1 -test.timeout=10m -test.v
`)
	case "swarm":
		// Real Claude Code sessions on real tasks, all at once, inside the
		// safety rig (examples/swarm). It spends the owner's Claude usage
		// unless it is a rehearsal.
		return taskSwarm(root, args)
	case "swarm-inner":
		return swarmInner(args) // the part of `swarm` that runs inside the cage
	case "gate":
		for _, step := range []string{"lint", "test", "triptest", "l3"} {
			fmt.Fprintln(os.Stderr, "== "+runtime.GOOS+": "+step)
			if code := task(root, step, nil); code != 0 {
				return code
			}
		}
		if runtime.GOOS == "windows" {
			// Everything Linux is compiled here (decision D-022); the VM only
			// runs it. Lint already covered GOOS=linux above.
			fmt.Fprintln(os.Stderr, "== wsl: unit tests")
			if code := task(root, "wsl-unit", nil); code != 0 {
				return code
			}
			fmt.Fprintln(os.Stderr, "== wsl: packaging tests")
			if code := task(root, "wsl-pkg", nil); code != 0 {
				return code
			}
			fmt.Fprintln(os.Stderr, "== wsl: trip test and integration")
			return task(root, "wsl-l3", nil)
		}
		return 0
	}
	fmt.Fprintf(os.Stderr, "unknown task %q\n", t)
	return 2
}

// How far above its watchdog line the Windows host must be, with the WSL VM
// running, before a WSL step starts: hostRoomMB for steps that start sim
// processes in a cage, unitRoomMB for steps that only run unit tests.
// vmStartMB is what starting the VM itself takes from the host (measured:
// 1,339 MB for a ten-second read-only command), added when the VM is not up
// yet. abortRoomMB ends a WSL step that is already running.
const (
	hostRoomMB  = 1500
	unitRoomMB  = 500
	vmStartMB   = 1400
	abortRoomMB = 250
)

// wslRunning reports whether a WSL distribution is running. (Without -q the
// command exits non-zero when none is; with -q it always exits 0, which made
// the first run of the room check believe the VM was up when it was not.)
func wslRunning() bool {
	return exec.Command("wsl.exe", "-l", "--running").Run() == nil
}

// waitHostRoom waits until the Windows host has the room a WSL step needs.
// Nothing of ours runs inside WSL while it waits, so an idle VM can stop on
// its own and hand its memory back. The bar is never lowered: when the room
// does not come back within five minutes the step is not run and the caller
// fails.
func waitHostRoom(need int) int {
	if runtime.GOOS != "windows" {
		return 0
	}
	const every, limit = 15 * time.Second, 5 * time.Minute
	start := time.Now()
	for {
		h, err := rig.ReadHeadroom()
		if err != nil {
			fmt.Fprintln(os.Stderr, "== host room: cannot read the host's memory:", err)
			return 1
		}
		want, vm := need, "the WSL VM is up"
		if !wslRunning() {
			want, vm = need+vmStartMB, fmt.Sprintf("the WSL VM is down and takes about %d MB to start", vmStartMB)
		}
		if h.RoomMB >= want {
			fmt.Fprintf(os.Stderr, "== host room: %d MB available, %d MB above the watchdog line (need %d; %s): ok\n", h.AvailMB, h.RoomMB, want, vm)
			return 0
		}
		if time.Since(start) > limit {
			fmt.Fprintf(os.Stderr, "== host room: %d MB available, only %d MB above the watchdog line after waiting %s (need %d; %s). The WSL tests were NOT run. Close some apps and try again.\n",
				h.AvailMB, h.RoomMB, limit, want, vm)
			return 4
		}
		fmt.Fprintf(os.Stderr, "== host room: %d MB available, %d MB above the watchdog line (need %d; %s); waiting for memory to come back\n", h.AvailMB, h.RoomMB, want, vm)
		time.Sleep(every)
	}
}

type linuxTest struct {
	dir string // package directory, relative to the repo, with forward slashes
	bin string // test binary name under .tmp/linux/tests
}

// linuxInstall puts the two binaries linuxBuild made where the WSL clone
// expects them. The test binaries are run in place from the Windows drive:
// copying them would only fill the VM's file cache, which is host memory.
const linuxInstall = `mkdir -p "$dst/bin"
rm -rf "$dst/.tmp/linux-tests"
cp -f "$src/.tmp/linux/bin/"* "$dst/bin/"
chmod +x "$dst/bin/"*
tests="$src/.tmp/linux/tests"
`

// linuxBuild cross-compiles everything the WSL side runs: both binaries, one
// test binary per package and the integration test binary. Compiling inside
// the VM made it grow by more than a gigabyte that Windows only got back when
// the VM stopped (decisions D-020 and D-022).
func linuxBuild(root string) ([]linuxTest, int) {
	env := []string{"GOOS=linux", "GOARCH=amd64", "CGO_ENABLED=0"}
	out := filepath.Join(".tmp", "linux")
	os.RemoveAll(out)
	os.MkdirAll(filepath.Join(out, "tests"), 0o755)
	if code := sh(env, "go", "build", "-trimpath", "-o", filepath.ToSlash(filepath.Join(out, "bin"))+"/", "./cmd/..."); code != 0 {
		return nil, code
	}
	c := exec.Command("go", "list", "-tags", "l3", "-f", "{{.Dir}}|{{len .TestGoFiles}}|{{len .XTestGoFiles}}", "./...")
	c.Env = append(os.Environ(), env...)
	c.Stderr = os.Stderr
	list, err := c.Output()
	if err != nil {
		fmt.Fprintln(os.Stderr, "go list:", err)
		return nil, 1
	}
	var tests []linuxTest
	for _, line := range strings.Split(strings.TrimSpace(string(list)), "\n") {
		f := strings.Split(strings.TrimSpace(line), "|")
		if len(f) != 3 || (f[1] == "0" && f[2] == "0") {
			continue
		}
		rel, err := filepath.Rel(root, f[0])
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return nil, 1
		}
		rel = filepath.ToSlash(rel)
		t := linuxTest{dir: rel, bin: strings.ReplaceAll(rel, "/", "_") + ".test"}
		a := []string{"go", "test", "-c", "-trimpath"}
		if rel == "test/l3" {
			a = append(a, "-tags", "l3")
		}
		a = append(a, "-o", filepath.ToSlash(filepath.Join(out, "tests", t.bin)), "./"+rel)
		if code := sh(env, a...); code != 0 {
			return nil, code
		}
		tests = append(tests, t)
	}
	return tests, 0
}

// wslPath converts C:\a\b to /mnt/c/a/b.
func wslPath(p string) string {
	p = filepath.ToSlash(p)
	if len(p) > 2 && p[1] == ':' {
		return "/mnt/" + strings.ToLower(p[:1]) + p[2:]
	}
	return p
}

// wsl copies the tree into the WSL clone and runs a command there. The copy
// lives on the Linux file system because builds on /mnt/c are very slow.
func wsl(root, command string) int {
	if runtime.GOOS != "windows" {
		fmt.Fprintln(os.Stderr, "the wsl tasks run from Windows")
		return 2
	}
	script := `#!/bin/bash
set -e
export PATH="$HOME/go-sdk/go/bin:/usr/local/go/bin:$PATH"
src="` + wslPath(root) + `"
dst="$HOME/src/` + name + `"
# The Windows harness binary lets the WSL side read the Windows host's memory.
export ` + strings.ToUpper(name) + `_WIN_SIM="$src/bin/` + name + `-sim.exe"
mkdir -p "$dst"
if command -v rsync >/dev/null 2>&1; then
  rsync -a --delete --exclude .git --exclude .tmp --exclude bin --exclude dist "$src/" "$dst/"
else
  find "$dst" -mindepth 1 -maxdepth 1 ! -name .tmp ! -name bin -exec rm -rf {} +
  (cd "$src" && tar cf - --exclude=./.git --exclude=./.tmp --exclude=./bin --exclude=./dist .) | (cd "$dst" && tar xf -)
fi
cd "$dst"
` + command + "\n"
	os.MkdirAll(".tmp", 0o755)
	p := filepath.Join(root, ".tmp", "wsl-task.sh")
	if err := os.WriteFile(p, []byte(script), 0o644); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return guarded(abortRoomMB, "wsl.exe", "-e", "bash", wslPath(p))
}

// guarded runs a command and ends it if the Windows host's memory comes
// within room MB of the watchdog line while it runs. The WSL VM's memory is
// the host's memory, and a unit-test step has no watchdog of its own.
func guarded(room int, args ...string) int {
	fmt.Fprintln(os.Stderr, "+", strings.Join(args, " "))
	c := exec.Command(args[0], args[1:]...)
	c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := c.Start(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	done := make(chan error, 1)
	go func() { done <- c.Wait() }()
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	lowest := -1
	for {
		select {
		case err := <-done:
			if lowest >= 0 {
				fmt.Fprintf(os.Stderr, "== host room while it ran: lowest %d MB above the watchdog line\n", lowest)
			}
			if err != nil {
				if ee, ok := err.(*exec.ExitError); ok {
					return ee.ExitCode()
				}
				fmt.Fprintln(os.Stderr, err)
				return 1
			}
			return 0
		case <-tick.C:
			h, err := rig.ReadHeadroom()
			if err != nil {
				continue
			}
			if lowest < 0 || h.RoomMB < lowest {
				lowest = h.RoomMB
			}
			if h.RoomMB < room {
				c.Process.Kill()
				<-done
				fmt.Fprintf(os.Stderr, "== STOPPED: the Windows host fell to %d MB available, %d MB above the watchdog line (limit %d). The WSL step was ended and its result does not count.\n",
					h.AvailMB, h.RoomMB, room)
				return 5
			}
		}
	}
}
