// Package redact turns command lines into strings that are safe to show on a
// stream. Views show only the executable and first subcommand by default, and
// anything that looks like a token or key is always replaced.
package redact

import (
	"regexp"
	"strings"

	"github.com/Abdullahzg/swarmtamer/internal/cmdline"
)

// Mask replaces a secret.
const Mask = "[redacted]"

var (
	// Well-known token shapes.
	reKnown = regexp.MustCompile(`(?i)\b(sk-[a-z0-9_\-]{12,}|sk_live_[a-z0-9]{12,}|gh[pousr]_[a-z0-9]{20,}|github_pat_[a-z0-9_]{20,}|xox[abprs]-[a-z0-9\-]{10,}|AKIA[0-9A-Z]{16}|AIza[0-9a-z_\-]{30,}|glpat-[a-z0-9_\-]{16,}|npm_[a-z0-9]{30,}|hf_[a-z0-9]{30,}|eyJ[a-z0-9_\-]{8,}\.[a-z0-9_\-]{8,}\.[a-z0-9_\-]*)`)
	// key=value and key: value where the key names a secret.
	reKV = regexp.MustCompile(`(?i)([a-z0-9_\-.]*(?:token|secret|passw(?:or)?d|pwd|api[_\-]?key|apikey|access[_\-]?key|auth|credential|private[_\-]?key|session[_\-]?id|cookie)[a-z0-9_\-.]*)(\s*[=:]\s*|\s+)("[^"]*"|'[^']*'|[^\s"']+)`)
	// Authorization headers.
	reBearer = regexp.MustCompile(`(?i)\b(bearer|basic)\s+[a-z0-9+/=_\-.~]{8,}`)
	// user:password@ in URLs.
	reURLCreds = regexp.MustCompile(`(?i)([a-z][a-z0-9+.\-]*://)[^\s/@:]+:[^\s/@]+@`)
	// Candidate opaque runs: 20+ characters of token alphabet (no separators).
	reOpaque = regexp.MustCompile(`[A-Za-z0-9+=]{20,}`)
	// PowerShell -EncodedCommand payloads.
	reEncoded = regexp.MustCompile(`(?i)(-e(?:nc(?:odedcommand)?|c)?)\s+[A-Za-z0-9+/=]{16,}`)

	reSubcommand = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9:_.\-]{0,31}$`)
)

// secretFlag reports whether s is a flag that names a secret, such as --token.
func secretFlag(s string) bool {
	if !strings.HasPrefix(s, "-") && !strings.HasPrefix(s, "/") {
		return false
	}
	l := strings.ToLower(strings.TrimLeft(s, "-/"))
	for _, k := range []string{"token", "secret", "password", "passwd", "pwd", "api-key", "apikey", "api_key", "access-key", "auth", "credential", "private-key", "cookie"} {
		if strings.Contains(l, k) {
			return true
		}
	}
	return false
}

// opaque decides whether an unbroken run of token characters is a secret-like
// blob (a hash, a key, base64) rather than a word. Dashed names, UUIDs and
// dated folder names are split by their separators before they get here.
func opaque(s string) bool {
	if len(s) >= 32 {
		return true
	}
	var letters, digits int
	for _, r := range s {
		switch {
		case r >= '0' && r <= '9':
			digits++
		case (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z'):
			letters++
		}
	}
	return letters >= 3 && digits >= 3
}

// Scrub replaces everything in s that looks like a secret. It is applied to
// every string that reaches a view, including with --show-args.
func Scrub(s string) string {
	if s == "" {
		return s
	}
	s = reURLCreds.ReplaceAllString(s, "${1}"+Mask+"@")
	s = reBearer.ReplaceAllString(s, "${1} "+Mask)
	s = reEncoded.ReplaceAllString(s, "${1} "+Mask)
	s = reKV.ReplaceAllStringFunc(s, func(m string) string {
		sub := reKV.FindStringSubmatch(m)
		if len(sub) < 4 {
			return Mask
		}
		// "key value" with only whitespace between is redacted only for flags,
		// so ordinary prose such as "auth module" is left alone.
		if strings.TrimSpace(sub[2]) == "" && !secretFlag(sub[1]) {
			return m
		}
		return sub[1] + sub[2] + Mask
	})
	s = reKnown.ReplaceAllString(s, Mask)
	s = reOpaque.ReplaceAllStringFunc(s, func(m string) string {
		if opaque(m) {
			return Mask
		}
		return m
	})
	// Tokens that contain their own separators (base64url, signed ids).
	s = reOpaqueLong.ReplaceAllStringFunc(s, func(m string) string {
		var letters, digits int
		for _, r := range m {
			switch {
			case r >= '0' && r <= '9':
				digits++
			case (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z'):
				letters++
			}
		}
		if letters >= 6 && digits >= 6 {
			return Mask
		}
		return m
	})
	return s
}

var reOpaqueLong = regexp.MustCompile(`[A-Za-z0-9+=_\-]{40,}`)

// Base returns the lower-case executable name without directory or extension.
func Base(path string) string { return cmdline.Base(path) }

var (
	interpreters = map[string]bool{"node": true, "nodejs": true, "bun": true, "deno": true, "python": true, "python3": true, "pythonw": true, "py": true, "ruby": true, "perl": true, "php": true, "java": true, "dotnet": true, "tsx": true, "ts-node": true}
	scriptNames  = map[string]string{"npm-cli": "npm", "npx-cli": "npx", "pnpm.cjs": "pnpm", "pnpm": "pnpm", "yarn": "yarn", "yarn.js": "yarn", "corepack": "corepack"}
)

func scriptBase(s string) string {
	b := s
	if i := strings.LastIndexAny(b, `/\`); i >= 0 {
		b = b[i+1:]
	}
	l := strings.ToLower(b)
	for _, ext := range []string{".js", ".cjs", ".mjs", ".ts", ".py", ".rb", ".pl", ".php", ".jar", ".dll", ".exe", ".cmd", ".sh", ".ps1"} {
		if strings.HasSuffix(l, ext) {
			l = l[:len(l)-len(ext)]
			break
		}
	}
	if v, ok := scriptNames[l]; ok {
		return v
	}
	return l
}

// Short returns the executable and first subcommand of a command line, for
// example "npm test" or "cargo build". Wrappers such as `cmd /c`, `bash -c`
// and `cd x &&` are seen through. Arguments, paths and values are dropped.
func Short(cmd string) string {
	argv := cmdline.Main(cmd)
	if len(argv) == 0 {
		return ""
	}
	return Scrub(strings.TrimSpace(shortArgv(argv, 0)))
}

// ShortWords is Short for a command that is already split into words, such
// as the one a classifier picked out of a longer command line.
func ShortWords(words []string) string {
	if len(words) == 0 {
		return ""
	}
	return Scrub(strings.TrimSpace(shortArgv(words, 0)))
}

func shortArgv(args []string, depth int) string {
	exe := cmdline.Base(args[0])
	if !safeName(exe) {
		return ""
	}
	rest := args[1:]
	if depth < 3 {
		switch {
		case cmdline.IsShell(exe):
			// A shell running a script file shows the script name.
			for _, a := range rest {
				if strings.HasPrefix(a, "-") || strings.HasPrefix(a, "/") {
					continue
				}
				if sb := scriptBase(a); safeName(sb) && sb != exe {
					return exe + " " + sb
				}
				break
			}
			return exe
		case interpreters[exe] || strings.HasPrefix(exe, "python"):
			for i := 0; i < len(rest); i++ {
				a := rest[i]
				if a == "-m" && i+1 < len(rest) {
					return shortArgv(append([]string{rest[i+1]}, rest[i+2:]...), depth+1)
				}
				if strings.HasPrefix(a, "-") {
					continue
				}
				if s := shortArgv(append([]string{scriptBase(a)}, rest[i+1:]...), depth+1); s != "" {
					return s
				}
				break
			}
			return exe
		case exe == "npx" || exe == "bunx" || exe == "uvx" || exe == "pnpx":
			for i, a := range rest {
				if strings.HasPrefix(a, "-") {
					continue
				}
				if p := pkgName(a); p != "" {
					return exe + " " + p + firstSub(rest[i+1:])
				}
				break
			}
			return exe
		}
	}
	return exe + firstSub(rest)
}

func safeName(s string) bool {
	if s == "" || len(s) > 40 {
		return false
	}
	for _, r := range s {
		ok := (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' || r == '+' || r == ' '
		if !ok {
			return false
		}
	}
	return true
}

func pkgName(a string) string {
	// @scope/name@version -> name
	if i := strings.LastIndex(a, "/"); i >= 0 {
		a = a[i+1:]
	}
	if i := strings.Index(a, "@"); i > 0 {
		a = a[:i]
	}
	if !reSubcommand.MatchString(a) {
		return ""
	}
	return a
}

func firstSub(rest []string) string {
	for _, a := range rest {
		if strings.HasPrefix(a, "-") || strings.HasPrefix(a, "/") {
			continue
		}
		if reSubcommand.MatchString(a) && Scrub(a) == a {
			return " " + a
		}
		return ""
	}
	return ""
}

// Path shortens a directory for display: the home directory becomes "~" and
// only the last two segments are kept when it is deep.
func Path(dir, home string) string {
	if dir == "" {
		return "-"
	}
	d := strings.ReplaceAll(dir, `\`, "/")
	h := strings.ReplaceAll(home, `\`, "/")
	if h != "" && len(d) >= len(h) && strings.EqualFold(d[:len(h)], h) {
		d = "~" + d[len(h):]
	}
	parts := strings.Split(strings.Trim(d, "/"), "/")
	if len(parts) > 3 {
		d = ".../" + strings.Join(parts[len(parts)-2:], "/")
		if len(d) > 28 {
			d = ".../" + parts[len(parts)-1]
		}
	}
	return Scrub(d)
}
