//go:build windows || linux

package gpu

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

// The tests below run nvidia-smi for real, as the reader does, except that
// the program they run is this test program standing in for it: it prints
// what nvidia-smi prints. That way the whole road from running the tool to
// the finished reading is tried on a machine with no card.

const (
	fakeSmiMode = "GPU_TEST_FAKE_SMI"     // what the stand-in does
	fakeSmiLog  = "GPU_TEST_FAKE_SMI_LOG" // where it notes what it was asked
)

// TestFakeSmi is not a test. It is the stand-in for nvidia-smi.
func TestFakeSmi(t *testing.T) {
	mode := os.Getenv(fakeSmiMode)
	if mode == "" {
		return
	}
	var asked []string
	for i, a := range os.Args {
		if a == "--" {
			asked = os.Args[i+1:]
			break
		}
	}
	if len(asked) == 0 {
		os.Exit(2)
	}
	if p := os.Getenv(fakeSmiLog); p != "" {
		if f, err := os.OpenFile(p, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644); err == nil {
			fmt.Fprintln(f, asked[0])
			f.Close()
		}
	}
	procs := asked[0] == "pmon"
	switch {
	case mode == "fail":
		fmt.Fprintln(os.Stderr, "Failed to initialize NVML: Unknown Error")
		os.Exit(9)
	case mode == "hang":
		time.Sleep(time.Minute)
	case procs && mode == "noprocs":
		fmt.Fprintln(os.Stderr, "Not Supported")
		os.Exit(3)
	case procs && mode == "wsl":
		fmt.Print("# gpu        pid  type    sm   mem   enc   dec    fb   command\n# Idx          #   C/G     %     %     %     %    MB   name\n    0          -     -     -     -     -     -     -   -\n")
	case procs:
		fmt.Print("# gpu        pid  type    sm   mem   enc   dec    fb   command\n# Idx          #   C/G     %     %     %     %    MB   name\n" +
			"    0       1234     C    45    20     -     -  2048   python\n" +
			"    0       2345     G     -     -     -     -   120   Xorg\n" +
			"    1       3456     C    80    70     -     -  9000   llama-server\n")
	case mode == "wsl":
		fmt.Print("NVIDIA GeForce RTX 3050 Laptop GPU, 91, 3923, 4096\n")
	default:
		fmt.Print("NVIDIA GeForce RTX 3060, 47, 2200, 12288\nNVIDIA GeForce RTX 4090, 83, 9100, 24564\n")
	}
	os.Exit(0)
}

// fakeSmi returns the tool that runs the stand-in, and the file it notes
// its questions in.
func fakeSmi(t *testing.T, mode string) (smiTool, string) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	log := t.TempDir() + "/asked"
	t.Setenv(fakeSmiMode, mode)
	t.Setenv(fakeSmiLog, log)
	return smiTool{path: exe, pre: []string{"-test.run=^TestFakeSmi$", "--"}}, log
}

func asked(t *testing.T, log string) (cards, procs int) {
	t.Helper()
	b, _ := os.ReadFile(log)
	for _, line := range strings.Fields(string(b)) {
		if line == "pmon" {
			procs++
		} else {
			cards++
		}
	}
	return cards, procs
}

func TestReadThroughNvidiaSmi(t *testing.T) {
	tool, log := fakeSmi(t, "ok")
	r := &smiReader{tool: tool}
	rd, err := r.Read()
	if err != nil {
		t.Fatal(err)
	}
	if !rd.PerProcess || len(rd.Adapters) != 2 {
		t.Fatalf("per process %v, cards %+v", rd.PerProcess, rd.Adapters)
	}
	// The larger card first.
	if a := rd.Adapters[0]; a.Name != "NVIDIA GeForce RTX 4090" || a.Busy != 83 || a.Used != 9100<<20 || a.Total != 24564<<20 {
		t.Errorf("the first card: %+v", a)
	}
	if a := rd.Adapters[1]; a.Name != "NVIDIA GeForce RTX 3060" || a.Busy != 47 || a.Used != 2200<<20 || a.Total != 12288<<20 {
		t.Errorf("the second card: %+v", a)
	}
	for pid, want := range map[uint32]Use{
		1234: {Busy: 45, Mem: 2048 << 20},
		2345: {Busy: 0, Mem: 120 << 20},
		3456: {Busy: 80, Mem: 9000 << 20},
	} {
		if got := rd.Use(pid); got != want {
			t.Errorf("pid %d: %+v, want %+v", pid, got, want)
		}
	}
	if c, p := asked(t, log); c != 1 || p != 1 {
		t.Errorf("one read asked %d times for the cards and %d times for the processes", c, p)
	}
}

// Inside WSL the driver lists no process: the cards are read all the same.
func TestADriverThatListsNoProcess(t *testing.T) {
	tool, _ := fakeSmi(t, "wsl")
	rd, err := (&smiReader{tool: tool}).Read()
	if err != nil {
		t.Fatal(err)
	}
	if rd.PerProcess || len(rd.Adapters) != 1 || len(rd.PIDs()) != 0 {
		t.Fatalf("per process %v, cards %+v, processes %v", rd.PerProcess, rd.Adapters, rd.PIDs())
	}
	if a := rd.Adapters[0]; a.Busy != 91 || a.Used != 3923<<20 || a.Total != 4096<<20 {
		t.Errorf("the card: %+v", a)
	}
}

// A driver that cannot be asked for the processes at all: the cards are
// read, and the question that failed is not put again with every look.
func TestADriverThatCannotNameProcesses(t *testing.T) {
	tool, log := fakeSmi(t, "noprocs")
	r := &smiReader{tool: tool}
	for i := 0; i < 3; i++ {
		rd, err := r.Read()
		if err != nil {
			t.Fatal(err)
		}
		if rd.PerProcess || len(rd.Adapters) != 2 {
			t.Fatalf("read %d: per process %v, cards %+v", i+1, rd.PerProcess, rd.Adapters)
		}
	}
	if c, p := asked(t, log); c != 3 || p != 1 {
		t.Errorf("three reads asked %d times for the cards and %d times for the processes, want 3 and 1", c, p)
	}
}

func TestNvidiaSmiFails(t *testing.T) {
	tool, _ := fakeSmi(t, "fail")
	if rd, err := (&smiReader{tool: tool}).Read(); err == nil {
		t.Errorf("a tool that fails gave a reading: %+v", rd)
	}
}

// A tool that hangs is given up on; the read does not hang with it.
func TestNvidiaSmiHangs(t *testing.T) {
	tool, _ := fakeSmi(t, "hang")
	tool.wait = 400 * time.Millisecond
	t0 := time.Now()
	rd, err := (&smiReader{tool: tool}).Read()
	if err == nil {
		t.Errorf("a tool that hangs gave a reading: %+v", rd)
	}
	if took := time.Since(t0); took > 10*time.Second {
		t.Errorf("the read took %v", took)
	}
}
