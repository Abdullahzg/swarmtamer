package config

import (
	"strings"
	"testing"
)

func TestSetModeChangesOnlyTheModeLine(t *testing.T) {
	cases := []struct{ name, in, mode, want string }{
		{"plain", "mode = \"balanced\"\nslots = 2\n", "background", "mode = \"background\"\nslots = 2\n"},
		{"keeps the comment", "slots = 2\nmode = \"balanced\"   # balanced | background | observe\n", "observe",
			"slots = 2\nmode = \"observe\"   # balanced | background | observe\n"},
		{"single quotes and spacing", "  mode='observe'\n", "balanced", "  mode=\"balanced\"\n"},
		{"windows lines", "mode = \"balanced\"\r\nslots = 2\r\n", "background", "mode = \"background\"\r\nslots = 2\r\n"},
		{"no mode line", "slots = 2\n\n[thresholds]\nyellow_free_mb = 4000\n", "background",
			"mode = \"background\"\nslots = 2\n\n[thresholds]\nyellow_free_mb = 4000\n"},
		{"a mode key inside a table is someone else's", "slots = 2\n[[agents]]\nmode = \"x\"\n", "observe",
			"mode = \"observe\"\nslots = 2\n[[agents]]\nmode = \"x\"\n"},
		{"a commented line is not the setting", "# mode = \"observe\"\nslots = 1\n", "background",
			"mode = \"background\"\n# mode = \"observe\"\nslots = 1\n"},
	}
	for _, c := range cases {
		got := SetMode(c.in, c.mode)
		if got != c.want {
			t.Errorf("%s:\n--- want\n%q\n--- got\n%q", c.name, c.want, got)
		}
		if cfg, problems := Parse([]byte(got)); cfg.Mode != c.mode || (c.name != "a mode key inside a table is someone else's" && len(problems) != 0) {
			t.Errorf("%s: the result parses to mode %q with problems %v", c.name, cfg.Mode, problems)
		}
	}
	// An empty file becomes the sample with the mode set.
	got := SetMode("", "background")
	if cfg, problems := Parse([]byte(got)); cfg.Mode != "background" || len(problems) != 0 || !strings.Contains(got, "slots") {
		t.Errorf("empty input: mode %q, problems %v", cfg.Mode, problems)
	}
	if SetMode(Sample, "balanced") != Sample {
		t.Errorf("setting the mode the sample already has should change nothing")
	}
}
