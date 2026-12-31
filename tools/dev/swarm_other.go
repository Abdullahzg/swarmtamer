//go:build !windows

package main

// cagePeakMB is the most memory the cage this process runs in has held so
// far, or 0 when that cannot be read here. Room is then judged by the
// machine's available memory alone.
func cagePeakMB() int { return 0 }

// cageNowMB is the memory the cage's processes hold right now, or 0 when that
// cannot be read here.
func cageNowMB() int { return 0 }
