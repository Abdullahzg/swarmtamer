package gpu

import (
	"strconv"
	"strings"
)

// What `nvidia-smi` is asked, and how its answers are read.
//
// The cards, one line each, values apart by ", ", memory in MiB:
//
//	nvidia-smi --query-gpu=name,utilization.gpu,memory.used,memory.total --format=csv,noheader,nounits
//	NVIDIA GeForce RTX 3050 Laptop GPU, 12, 1130, 4096
//
// The processes, one line for each process on each card, under two lines
// that name the columns (which columns there are depends on the driver):
//
//	nvidia-smi pmon -c 1 -s um
//	# gpu         pid   type     sm    mem    enc    dec    jpg    ofa     fb   ccpm    command
//	# Idx           #    C/G      %      %      %      %      %      %     MB     MB    name
//	    0      10592     C     94     93      -      -      -      -      0      0    llama-server.ex
//
// "sm" is the share of time the process kept the card at work, "fb" the
// memory of the card it holds in MiB. A value the driver cannot give reads
// "-", "[N/A]" or "[Not Supported]" and counts as not known.
var (
	smiCardsArgs = []string{"--query-gpu=name,utilization.gpu,memory.used,memory.total", "--format=csv,noheader,nounits"}
	smiProcsArgs = []string{"pmon", "-c", "1", "-s", "um"}
)

// smiLook is one answer of nvidia-smi: the cards, and the processes on them
// where the driver names them.
type smiLook struct {
	cards       []Adapter // in the order of their numbers, the first being card 0
	procs       []smiProc
	procsKnown  bool // the list of processes was given, even if it is empty
	procsFailed bool // asking for the processes failed
}

// smiProc is one process on one card, as nvidia-smi sees it. busy and mem
// are -1 where the driver does not say.
type smiProc struct {
	card int // the card's number
	pid  uint32
	busy float64 // share of time, 0 to 100
	mem  int64   // bytes of the card's memory
}

func smiFields(line string) []string {
	f := strings.Split(line, ",")
	for i := range f {
		f[i] = strings.TrimSpace(f[i])
	}
	return f
}

func smiNumber(s string) (float64, bool) {
	v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	return v, err == nil && v >= 0
}

// parseSmiCards reads the answer to smiCardsArgs.
func parseSmiCards(out string) []Adapter {
	var cards []Adapter
	for _, line := range strings.Split(out, "\n") {
		f := smiFields(line)
		if len(f) < 4 || f[0] == "" {
			continue
		}
		// A card's name may hold a comma: the three numbers are the last three.
		n := len(f)
		a := Adapter{Name: strings.Join(f[:n-3], ", ")}
		if v, ok := smiNumber(f[n-3]); ok {
			a.Busy = min(v, 100)
		}
		if v, ok := smiNumber(f[n-2]); ok {
			a.Used = uint64(v) << 20
		}
		if v, ok := smiNumber(f[n-1]); ok {
			a.Total = uint64(v) << 20
		}
		cards = append(cards, a)
	}
	return cards
}

// parseSmiProcs reads the answer to smiProcsArgs. known is false when the
// answer has no line that names its columns, which is not an answer at all;
// an answer with the column names and no process is a card nobody uses, or
// a driver that does not say who does (inside WSL).
func parseSmiProcs(out string) (procs []smiProc, known bool) {
	col := map[string]int{}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "#") {
			names := strings.Fields(strings.TrimLeft(line, "#"))
			if !known && len(names) > 1 && names[0] == "gpu" {
				for i, name := range names {
					col[name] = i
				}
				_, known = col["pid"]
			}
			continue
		}
		f := strings.Fields(line)
		if !known || len(f) == 0 {
			continue
		}
		at := func(name string) (float64, bool) {
			i, ok := col[name]
			if !ok || i >= len(f) {
				return 0, false
			}
			return smiNumber(f[i])
		}
		pid, ok := at("pid")
		if !ok {
			continue // "-": a card with no process on it
		}
		p := smiProc{pid: uint32(pid), busy: -1, mem: -1}
		if v, ok := at("gpu"); ok {
			p.card = int(v)
		}
		if v, ok := at("sm"); ok {
			p.busy = min(v, 100)
		}
		if v, ok := at("fb"); ok {
			p.mem = int64(v) << 20
		}
		procs = append(procs, p)
	}
	return procs, known
}

// matchSmi says which of nvidia-smi's cards each of the system's cards is,
// -1 for none. It is the card of the same name, and of several cards of one
// name the one whose memory in use is nearest. One card on each side is
// that card, whatever the two call it.
func matchSmi(names []string, used []uint64, look []Adapter) []int {
	out := make([]int, len(names))
	for i := range out {
		out[i] = -1
	}
	if len(names) == 1 && len(look) == 1 {
		out[0] = 0
		return out
	}
	taken := make([]bool, len(look))
	for i, name := range names {
		best, bestGap := -1, uint64(0)
		for j, a := range look {
			if taken[j] || !strings.EqualFold(Short(name), Short(a.Name)) {
				continue
			}
			gap := used[i] - a.Used
			if a.Used > used[i] {
				gap = a.Used - used[i]
			}
			if best < 0 || gap < bestGap {
				best, bestGap = j, gap
			}
		}
		if best >= 0 {
			taken[best], out[i] = true, best
		}
	}
	return out
}
