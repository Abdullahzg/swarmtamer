package sample

import (
	"bytes"
	"strconv"
	"time"
)

// parseMeminfo reads the fields of Linux's /proc/meminfo that are used here.
// It has no build tag so that it is tested on every system.
func parseMeminfo(b []byte) SysMem {
	var m SysMem
	var slab, unreclaim, stack, tables uint64
	for _, line := range bytes.Split(b, []byte{'\n'}) {
		i := bytes.IndexByte(line, ':')
		if i < 0 {
			continue
		}
		key := string(line[:i])
		switch key {
		case "MemTotal", "MemAvailable", "SwapTotal", "SwapFree", "Slab", "SUnreclaim", "KernelStack", "PageTables":
		default:
			continue
		}
		f := bytes.Fields(line[i+1:])
		if len(f) == 0 {
			continue
		}
		v, _ := strconv.ParseUint(string(f[0]), 10, 64)
		v *= 1024
		switch key {
		case "MemTotal":
			m.Total = v
		case "MemAvailable":
			m.Avail = v
		case "SwapTotal":
			m.SwapTotal = v
		case "SwapFree":
			m.SwapFree = v
		case "Slab":
			slab = v
		case "SUnreclaim":
			unreclaim = v
		case "KernelStack":
			stack = v
		case "PageTables":
			tables = v
		}
	}
	m.Kernel = slab + stack + tables
	m.KernelFixed = unreclaim + stack + tables
	return m
}

// parseUptime reads the first field of Linux's /proc/uptime: seconds since
// the system started.
func parseUptime(b []byte) time.Duration {
	f := bytes.Fields(b)
	if len(f) == 0 {
		return 0
	}
	secs, err := strconv.ParseFloat(string(f[0]), 64)
	if err != nil || secs < 0 {
		return 0
	}
	return time.Duration(secs * float64(time.Second))
}
