// Package cmdline splits shell command strings into simple commands. It is
// shared by the heavy-command classifier and by display shortening, so both
// agree on what a command "is". It is pure: no OS calls.
package cmdline

import (
	"regexp"
	"strings"
)

// Split breaks one string into words, honouring single and double quotes. It
// never fails. Backslash escapes a following double quote (and itself before a
// quote); other backslashes are literal so Windows paths survive.
func Split(s string) []string {
	var out []string
	var cur strings.Builder
	var quote rune
	has := false
	rs := []rune(s)
	for i := 0; i < len(rs); i++ {
		r := rs[i]
		switch {
		case r == '\\' && quote != '\'' && i+1 < len(rs) && rs[i+1] == '"':
			cur.WriteRune('"')
			has = true
			i++
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				cur.WriteRune(r)
			}
		case r == '"' || r == '\'':
			quote = r
			has = true
		case r == ' ' || r == '\t' || r == '\n' || r == '\r':
			if has || cur.Len() > 0 {
				out = append(out, cur.String())
				cur.Reset()
				has = false
			}
		default:
			cur.WriteRune(r)
		}
	}
	if has || cur.Len() > 0 {
		out = append(out, cur.String())
	}
	return out
}

// segments splits a command string at shell operators that are outside quotes:
// && || ; | & and newlines. Redirections and their targets are dropped, and
// grouping parentheses are treated as separators. Each segment is returned as
// raw text.
//
// The text of a here-document (cat > file <<'EOF' ... EOF) is left out: it is
// what the command reads, not commands. A here-document that is fed to a
// shell is the exception, because the shell runs it.
func segments(s string) []string {
	var out []string
	var cur strings.Builder
	var pending []heredoc
	flush := func() {
		if t := strings.TrimSpace(cur.String()); t != "" {
			out = append(out, t)
		}
		cur.Reset()
	}
	rs := []rune(s)
	var quote rune
	for i := 0; i < len(rs); i++ {
		r := rs[i]
		if quote != 0 {
			cur.WriteRune(r)
			if r == quote {
				quote = 0
			}
			continue
		}
		switch r {
		case '"', '\'':
			quote = r
			cur.WriteRune(r)
		case '\\':
			// Keep an escaped quote together so it does not open a quote.
			cur.WriteRune(r)
			if i+1 < len(rs) && rs[i+1] == '"' {
				cur.WriteRune(rs[i+1])
				i++
			}
		case '$':
			// $( ... ) command substitution stays inside the word, and so does a
			// ${ ... } parameter expansion.
			cur.WriteRune(r)
			if i+1 < len(rs) && rs[i+1] == '{' {
				for i++; i < len(rs); i++ {
					cur.WriteRune(rs[i])
					if rs[i] == '}' {
						break
					}
				}
			} else if i+1 < len(rs) && rs[i+1] == '(' {
				depth := 0
				for i++; i < len(rs); i++ {
					cur.WriteRune(rs[i])
					if rs[i] == '(' {
						depth++
					} else if rs[i] == ')' {
						depth--
						if depth == 0 {
							break
						}
					}
				}
			}
		case '>', '<':
			// Redirection: drop the operator and its target (and a leading fd digit).
			str := cur.String()
			if n := len(str); n > 0 && str[n-1] >= '0' && str[n-1] <= '9' && (n == 1 || str[n-2] == ' ') {
				cur.Reset()
				cur.WriteString(str[:n-1])
			}
			if r == '>' && i+1 < len(rs) && rs[i+1] == '|' {
				i++ // >| writes over an existing file; it is no pipe
			}
			op := 1 // how many of < > & the operator has
			for i+1 < len(rs) && (rs[i+1] == '>' || rs[i+1] == '&' || rs[i+1] == '<') {
				i++
				op++
			}
			// << starts a here-document (<<< is a here-string, which is not one).
			here := r == '<' && op == 2 && rs[i] == '<'
			tabs := false
			if here && i+1 < len(rs) && rs[i+1] == '-' {
				tabs = true // <<- : the end word may be indented with tabs
				i++
			}
			for i+1 < len(rs) && (rs[i+1] == ' ' || rs[i+1] == '\t') {
				i++
			}
			var target strings.Builder
			var q rune
			for i+1 < len(rs) {
				c := rs[i+1]
				if q != 0 {
					if c == q {
						q = 0
					} else {
						target.WriteRune(c)
					}
					i++
					continue
				}
				if c == '"' || c == '\'' {
					q = c
					i++
					continue
				}
				if c == ' ' || c == '\t' || c == '\n' || c == ';' || c == '&' || c == '|' || c == ')' {
					break
				}
				if c != '\\' {
					target.WriteRune(c)
				}
				i++
			}
			if word := target.String(); here && endWord(word) && !fedToShell(cur.String()) {
				pending = append(pending, heredoc{word, tabs})
			}
			cur.WriteRune(' ')
		case '\n':
			flush()
			// The lines that follow belong to the here-documents of this line.
			for _, h := range pending {
				i = h.end(rs, i+1)
			}
			pending = nil
		case ';', '(', ')', '{', '}':
			flush()
		case '&', '|':
			if i+1 < len(rs) && rs[i+1] == r {
				i++
			}
			flush()
		default:
			cur.WriteRune(r)
		}
	}
	flush()
	return out
}

// heredoc is a here-document that has been opened on the current line: the
// word that ends it, and whether that word may be indented with tabs (<<-).
type heredoc struct {
	word string
	tabs bool
}

// end returns the place of the line break that ends the here-document whose
// text starts at start, or the end of the string when it is never closed.
func (h heredoc) end(rs []rune, start int) int {
	for start < len(rs) {
		e := start
		for e < len(rs) && rs[e] != '\n' {
			e++
		}
		line := strings.TrimRight(string(rs[start:e]), "\r")
		if h.tabs {
			line = strings.TrimLeft(line, "\t")
		}
		if line == h.word {
			return e
		}
		start = e + 1
	}
	return len(rs)
}

// endWord reports whether w can be the word that ends a here-document. It has
// to start like a name, so that a shift (1<<3) is not taken for one.
func endWord(w string) bool {
	if w == "" {
		return false
	}
	c := w[0]
	return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

// fedToShell reports whether the command written so far is a shell, which
// runs the here-document it is given.
func fedToShell(seg string) bool {
	for _, w := range Split(seg) {
		if posixShells[Base(w)] {
			return true
		}
	}
	return false
}

// Base returns the lower-case command name without directory or a Windows
// executable extension.
func Base(word string) string {
	if i := strings.LastIndexAny(word, `/\`); i >= 0 {
		word = word[i+1:]
	}
	l := strings.ToLower(word)
	for _, ext := range []string{".exe", ".cmd", ".bat", ".com", ".ps1"} {
		if strings.HasSuffix(l, ext) {
			return l[:len(l)-len(ext)]
		}
	}
	return l
}

var (
	reAssign = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=`)
	rePSVar  = regexp.MustCompile(`^\$[A-Za-z_{(:]`)
	// reProgram is what a command name can look like once its directory is
	// removed. Expressions such as [type]::Method or @{...} do not match.
	reProgram = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.+\-]*$`)
	// prefixes are words that run the command that follows them.
	prefixes = map[string]bool{"env": true, "sudo": true, "time": true, "nice": true, "nohup": true, "command": true, "exec": true, "call": true, "start": true, "builtin": true, "stdbuf": true, "ionice": true, "timeout": true, "winpty": true, "doas": true}
	// Shells whose -c / /c / -Command argument is itself a command string.
	posixShells = map[string]bool{"sh": true, "bash": true, "zsh": true, "dash": true, "fish": true, "ksh": true}
	psShells    = map[string]bool{"pwsh": true, "powershell": true}
)

// IsShell reports whether a command name is a shell.
func IsShell(base string) bool { return posixShells[base] || psShells[base] || base == "cmd" }

var reCmdC = regexp.MustCompile(`(?i)(^|\s)/[ck]\s+(.*)$`)

// unwrap returns the command string a shell wrapper runs, when the simple
// command is `bash -c "..."`, `cmd /c ...` or `powershell -Command ...`.
func unwrap(raw string, argv []string) (string, bool) {
	if len(argv) < 2 {
		return "", false
	}
	base := Base(argv[0])
	switch {
	case posixShells[base]:
		for i := 1; i < len(argv); i++ {
			a := argv[i]
			if a == "-c" || (len(a) > 2 && a[0] == '-' && a[1] != '-' && strings.HasSuffix(a, "c")) {
				// More options may stand between -c and the script (`zsh -c -l "..."`).
				for i+2 < len(argv) && strings.HasPrefix(argv[i+1], "-") {
					i++
				}
				if i+1 < len(argv) {
					return argv[i+1], true
				}
				return "", false
			}
			if !strings.HasPrefix(a, "-") {
				return "", false // a script file
			}
		}
	case psShells[base]:
		for i := 1; i < len(argv); i++ {
			la := strings.ToLower(argv[i])
			if la == "-command" || la == "-c" || la == "-commandwithargs" {
				if i+1 < len(argv) {
					return strings.Join(argv[i+1:], " "), true
				}
				return "", false
			}
			if la == "-encodedcommand" || la == "-e" || la == "-ec" || la == "-file" || la == "-f" {
				return "", false
			}
		}
	}
	return "", false
}

// Simple returns every simple command in a command string as argument lists,
// in order. Shell wrappers are unwrapped (`bash -c "a && b"` yields a and b),
// environment assignments and prefix words such as `env` or `sudo` are
// dropped, and PowerShell variable assignments are skipped.
//
// The text of an `eval '...'` is read as the commands it runs: an agent's
// harness starts `bash -c "<its own set-up> && eval '<the command>' && <its
// own bookkeeping>"`, and the command is what matters.
func Simple(raw string) [][]string {
	var c collector
	c.collect(raw, 0)
	return c.out
}

// collector gathers simple commands. body counts those that stood inside an
// eval and bodyAt is the place of the first of them in out.
type collector struct {
	out    [][]string
	body   int
	bodyAt int
}

// unwrapCmd handles `cmd /c <rest of line>`. Everything after /c belongs to
// cmd, including operators, and cmd strips one pair of outer quotes, so this
// has to look at the raw text before it is split into segments.
func unwrapCmd(raw string) (string, bool) {
	words := Split(raw)
	if len(words) < 2 || Base(words[0]) != "cmd" {
		return "", false
	}
	m := reCmdC.FindStringSubmatch(raw)
	if m == nil {
		return "", false
	}
	inner := strings.TrimSpace(m[2])
	if len(inner) >= 2 && inner[0] == '"' && inner[len(inner)-1] == '"' {
		body := inner[1 : len(inner)-1]
		lb := strings.ToLower(body)
		program := strings.Count(inner, `"`) == 2 &&
			(strings.HasSuffix(lb, ".exe") || strings.HasSuffix(lb, ".cmd") || strings.HasSuffix(lb, ".bat") || strings.HasSuffix(lb, ".com"))
		if !program {
			inner = body
		}
	}
	return inner, inner != ""
}

func (c *collector) collect(raw string, depth int) {
	out := &c.out
	if depth < 4 {
		if inner, ok := unwrapCmd(raw); ok {
			before := len(*out)
			c.collect(inner, depth+1)
			if len(*out) == before {
				*out = append(*out, []string{"cmd"})
			}
			return
		}
	}
	for _, seg := range segments(raw) {
		argv := Split(seg)
		// Strip assignments, prefix words and the PowerShell call operator.
		for len(argv) > 0 {
			w := argv[0]
			switch {
			case reAssign.MatchString(w):
				argv = argv[1:]
			case prefixes[Base(w)] && len(argv) > 1:
				argv = argv[1:]
				// Options of the prefix word (sudo -E, nice -n 5, timeout 30).
				for len(argv) > 1 && (strings.HasPrefix(argv[0], "-") || isNumber(argv[0])) {
					argv = argv[1:]
				}
			case w == "&" || w == "." || w == "{" || w == "}" || w == "!":
				argv = argv[1:]
			default:
				goto stripped
			}
		}
	stripped:
		if len(argv) == 0 {
			continue
		}
		if rePSVar.MatchString(argv[0]) || !reProgram.MatchString(Base(argv[0])) {
			continue // a PowerShell assignment or an expression, not a program
		}
		if depth < 4 {
			if Base(argv[0]) == "cmd" {
				before := len(*out)
				c.collect(seg, depth+1) // re-enter through unwrapCmd
				if len(*out) > before {
					continue
				}
			} else if inner, ok := unwrap(seg, argv); ok {
				before := len(*out)
				c.collect(inner, depth+1)
				if len(*out) > before {
					continue
				}
				// Nothing recognisable inside: keep just the shell name.
				*out = append(*out, argv[:1])
				continue
			} else if inner, ok := evalText(argv); ok {
				before := len(*out)
				c.collect(inner, depth+1)
				if n := len(*out) - before; n > 0 {
					if c.body == 0 {
						c.bodyAt = before
					}
					c.body += n
					continue
				}
			}
		}
		*out = append(*out, argv)
	}
}

// evalText returns the text an `eval` runs, when it is written out. The
// output of a command substitution (eval "$(ssh-agent)") cannot be known.
func evalText(argv []string) (string, bool) {
	if Base(argv[0]) != "eval" || len(argv) < 2 {
		return "", false
	}
	var words []string
	for _, a := range argv[1:] {
		if a != `\` { // what is left of an escaped redirection (\< /dev/null)
			words = append(words, a)
		}
	}
	text := strings.Join(words, " ")
	if text == "" || strings.HasPrefix(text, "$") || strings.HasPrefix(text, "`") {
		return "", false
	}
	return text, true
}

func isNumber(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if (r < '0' || r > '9') && r != '.' {
			return false
		}
	}
	return true
}

// trivial commands never say what a compound command is doing.
var trivial = map[string]bool{"try": true, "catch": true, "finally": true, "if": true, "else": true, "elseif": true, "elif": true, "then": true, "fi": true, "do": true, "done": true, "while": true, "for": true, "foreach": true, "function": true, "param": true, "return": true, "begin": true, "end": true, "case": true, "esac": true, "in": true, "cd": true, "chcp": true, "set": true, "echo": true, "rem": true, "title": true, "pushd": true, "popd": true, "export": true, "source": true, "true": true, "false": true, ":": true, "eval": true, "shopt": true, "setopt": true, "unsetopt": true, "unalias": true, "declare": true, "typeset": true, "local": true, "readonly": true, "read": true, "base64": true, "compgen": true, "complete": true, "let": true, "shift": true, "trap": true, "hash": true, "umask": true, "ulimit": true, "until": true, "break": true, "continue": true, "setlocal": true, "endlocal": true, "cls": true, "clear": true, "unset": true, "alias": true, "set-location": true, "write-host": true, "write-output": true, "sleep": true, "start-sleep": true, "exit": true, "test": true, "[": true, "printf": true, "pwd": true, "ls": true, "dir": true, "cat": true, "type": true, "mkdir": true, "which": true, "where": true, "get-date": true, "out-string": true, "select-object": true, "foreach-object": true, "where-object": true, "tee": true, "head": true, "tail": true, "grep": true, "sort": true, "wc": true, "tr": true, "cut": true, "sed": true, "awk": true, "xargs": true, "out-null": true, "format-table": true, "format-list": true}

// reCmdlet matches PowerShell built-in cmdlets (Verb-Noun). They are plumbing:
// Get-Content, Invoke-Expression, Out-File and so on.
var reCmdlet = regexp.MustCompile(`^(get|set|new|remove|invoke|out|write|read|select|where|foreach|format|test|start|stop|add|clear|convertto|convertfrom|measure|sort|group|copy|move|rename|join|split|import|export|resolve|push|pop|wait|expand|compress|update|register|unregister|enable|disable|compare|tee)-[a-z]+$`)

// IsTrivial reports whether a command name is plumbing (cd, echo, grep ...).
func IsTrivial(base string) bool { return trivial[base] || reCmdlet.MatchString(base) }

// Main returns the most telling simple command: the first one that is not
// plumbing. When all are plumbing it is the first command of an eval, if
// there is one (the rest of such a script is the harness's own scaffolding);
// else the shell itself, when the whole string is a shell running a script
// ("bash" says more than a word of its plumbing); else the first command. It
// returns nil when there is none.
func Main(raw string) []string {
	var c collector
	c.collect(raw, 0)
	for _, cmd := range c.out {
		if !IsTrivial(Base(cmd[0])) {
			return cmd
		}
	}
	if c.body > 0 {
		return c.out[c.bodyAt]
	}
	if len(c.out) > 0 {
		if words := Split(raw); len(words) > 1 && IsShell(Base(words[0])) {
			if _, ok := unwrap(raw, words); ok {
				return words[:1]
			}
			if _, ok := unwrapCmd(raw); ok {
				return words[:1]
			}
		}
		return c.out[0]
	}
	return nil
}
