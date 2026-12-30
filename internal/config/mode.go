package config

import (
	"regexp"
	"strings"
)

var reModeLine = regexp.MustCompile(`^(\s*mode\s*=\s*)("[^"]*"|'[^']*'|[^\s#]*)(.*)$`)

// SetMode returns the config text with the mode set. Only the mode line
// changes (its comment stays); with no such line one is added at the top,
// where a top-level setting has to be. Empty text gives the sample file.
func SetMode(text, mode string) string {
	if strings.TrimSpace(text) == "" {
		text = Sample
	}
	nl := "\n"
	if strings.Contains(text, "\r\n") {
		nl = "\r\n"
	}
	lines := strings.Split(text, nl)
	for i, l := range lines {
		t := strings.TrimSpace(l)
		if strings.HasPrefix(t, "[") {
			break // a table starts: later lines are not top-level settings
		}
		if m := reModeLine.FindStringSubmatch(l); m != nil {
			lines[i] = m[1] + `"` + mode + `"` + m[3]
			return strings.Join(lines, nl)
		}
	}
	return `mode = "` + mode + `"` + nl + text
}
