//go:build !windows

package rig

import (
	"strings"
	"testing"
)

func TestParseSystemdVersion(t *testing.T) {
	for in, want := range map[string]int{
		"systemd 255 (255.4-1ubuntu8.18)\n+PAM +AUDIT +SELINUX\n": 255,
		"systemd 249 (249.11-0ubuntu3.12)":                        249,
		"systemd 253.5-1 (253.5-1-arch)\n":                        253,
		"systemd 256~rc3 (256~rc3)":                               256,
		"":                                                        0,
		"systemctl: command not found":                            0,
		"systemd":                                                 0,
		"systemd abc":                                             0,
	} {
		if got := parseSystemdVersion(in); got != want {
			t.Errorf("parseSystemdVersion(%q) = %d, want %d", in, got, want)
		}
	}
}

// A cage must end only the process that goes over the limit. From systemd 253
// a scope is stopped as a whole at the first out-of-memory kill unless told to
// go on; older versions refuse a setting they do not know.
func TestScopeGoesOnAfterAnOutOfMemoryKill(t *testing.T) {
	for _, v := range []int{253, 255, 260} {
		if got := strings.Join(scopeOOMArgs(v), " "); got != "-p OOMPolicy=continue" {
			t.Errorf("systemd %d: got %q, want the scope told to go on after an out-of-memory kill", v, got)
		}
	}
	for _, v := range []int{0, 245, 252} {
		if got := scopeOOMArgs(v); len(got) != 0 {
			t.Errorf("systemd %d does not know the setting; got %q", v, got)
		}
	}
}
