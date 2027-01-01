// Package brand holds the product name. Everything user-facing derives from
// these constants so the name can change in one commit (see DECISIONS.md D-004).
// The Go module path and cmd/ directory are renamed by `go run ./tools/dev rename`.
package brand

import "strings"

const (
	// Name is the binary and command name.
	Name = "swarmtamer"
	// Alias is the short command alias.
	Alias = "swt"
	// Version of this build. Client and daemon exchange it.
	Version = "0.1.1"
	// SchemaVersion of the JSON snapshot (View F).
	SchemaVersion = 1
	// Tagline says in one line what the program is for.
	Tagline = "Run more AI coding agents on one PC without freezing it."
	// Promise is the line under the tagline.
	Promise = "Swarm without filling up your RAM."
)

// Title is the upper-case banner shown in views.
var Title = strings.ToUpper(Name)

// EnvPrefix is the prefix of every environment variable we read.
var EnvPrefix = strings.ToUpper(Name)

// Env returns the full environment variable name for a key such as "DISABLE".
func Env(key string) string { return EnvPrefix + "_" + key }

// SimName is the test harness binary name (never shipped in releases).
const SimName = Name + "-sim"
