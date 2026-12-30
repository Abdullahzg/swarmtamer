package cli

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
)

// cmdQuote quotes one word for cmd.exe: anything with a space or a character
// cmd treats specially goes inside double quotes, with inner quotes doubled.
func cmdQuote(a string) string {
	if a != "" && !strings.ContainsAny(a, " \t\"&|<>^()%!,;=") {
		return a
	}
	return `"` + strings.ReplaceAll(a, `"`, `""`) + `"`
}

// childCommand resolves the program. Batch files (.cmd, .bat: npm, pnpm, yarn
// and most Node tools on Windows) cannot be started directly; they run through
// cmd.exe with the command line quoted by us, so arguments with spaces survive.
func childCommand(argv []string) (*exec.Cmd, error) {
	path, err := exec.LookPath(argv[0])
	if err != nil {
		return nil, fmt.Errorf("%s: command not found", argv[0])
	}
	switch strings.ToLower(filepath.Ext(path)) {
	case ".cmd", ".bat":
		shell := os.Getenv("ComSpec")
		if shell == "" {
			shell = filepath.Join(os.Getenv("SystemRoot"), "System32", "cmd.exe")
		}
		words := []string{cmdQuote(path)}
		for _, a := range argv[1:] {
			words = append(words, cmdQuote(a))
		}
		c := exec.Command(shell)
		// /s with an outer pair of quotes makes cmd take the rest literally.
		c.SysProcAttr = &syscall.SysProcAttr{CmdLine: `"` + shell + `" /d /s /c "` + strings.Join(words, " ") + `"`}
		return c, nil
	}
	return exec.Command(path, argv[1:]...), nil
}

func signalOf(*exec.ExitError) int { return 0 }
