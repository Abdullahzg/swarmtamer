package sample

import (
	"testing"
	"time"
)

func TestParseMeminfo(t *testing.T) {
	m := parseMeminfo([]byte(`MemTotal:        7949516 kB
MemFree:         5211156 kB
MemAvailable:    6712340 kB
Buffers:           61228 kB
SwapTotal:       2097152 kB
SwapFree:        2096128 kB
Slab:             204800 kB
SReclaimable:     122880 kB
SUnreclaim:        81920 kB
KernelStack:        8192 kB
PageTables:        20480 kB
HugePages_Total:       0
garbage line
Odd:
`))
	want := SysMem{Total: 7949516 << 10, Avail: 6712340 << 10, SwapTotal: 2097152 << 10, SwapFree: 2096128 << 10,
		Kernel: (204800 + 8192 + 20480) << 10, KernelFixed: (81920 + 8192 + 20480) << 10}
	if m != want {
		t.Errorf("got  %+v\nwant %+v", m, want)
	}
	if m := parseMeminfo(nil); m != (SysMem{}) {
		t.Errorf("an empty file gives %+v", m)
	}
}

func TestParseUptime(t *testing.T) {
	if got := parseUptime([]byte("2938123.57 23456789.12\n")); got != 2938123570*time.Millisecond {
		t.Errorf("got %s", got)
	}
	for _, bad := range []string{"", "x y", "-5 1"} {
		if got := parseUptime([]byte(bad)); got != 0 {
			t.Errorf("%q gives %s, want 0", bad, got)
		}
	}
}
