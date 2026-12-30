package sim

import "testing"

func TestHookNote(t *testing.T) {
	for in, want := range map[string]string{
		`{"hookSpecificOutput":{"hookEventName":"PostToolUse","additionalContext":"this command was paused"}}` + "\n": "this command was paused",
		`{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"allow"}}`:                          "",
		"":         "",
		"not json": "",
		"{}":       "",
	} {
		if got := hookNote([]byte(in)); got != want {
			t.Errorf("hookNote(%q) = %q, want %q", in, got, want)
		}
	}
}
