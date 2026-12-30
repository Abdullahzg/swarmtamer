// Package classify maps a command string to a heavy-command class. It is a
// pure function of the string: no OS calls, no clock. Unknown commands are
// never gated, so every rule here errs towards "not heavy".
package classify

import (
	"regexp"
	"sort"
	"strings"

	"github.com/Abdullahzg/swarmtamer/internal/brand"
	"github.com/Abdullahzg/swarmtamer/internal/cmdline"
)

// Class names.
const (
	Test      = "test"
	Build     = "build"
	Check     = "check"
	Install   = "install"
	Browser   = "browser"
	Container = "container"
	Engine    = "engine"
	Server    = "server"
)

// Class describes one heavy-command class.
type Class struct {
	Name      string
	EstMB     int  // starting memory estimate
	Exclusive bool // takes every slot (giant builds)
	Server    bool // long-running: gives its slot back after warm-up
}

// Defaults is the starting table (Appendix B of the spec).
func Defaults() map[string]Class {
	return map[string]Class{
		Test:      {Name: Test, EstMB: 1024},
		Build:     {Name: Build, EstMB: 1536},
		Check:     {Name: Check, EstMB: 819},
		Install:   {Name: Install, EstMB: 614},
		Browser:   {Name: Browser, EstMB: 1024},
		Container: {Name: Container, EstMB: 1536},
		Engine:    {Name: Engine, EstMB: 4096, Exclusive: true},
		Server:    {Name: Server, EstMB: 512, Server: true},
	}
}

// Custom is a user-defined rule or override from the config file.
type Custom struct {
	Name       string
	Match      []string // regular expressions tested against each simple command
	EstimateMB int
	Exclusive  bool
	Server     bool
}

// Result is the outcome for one command string.
type Result struct {
	Class     string // "" when the command is not heavy
	EstMB     int
	Exclusive bool
	Server    bool
	Sig       string // short command signature, e.g. "npm run build"
}

// Heavy reports whether the command must go through the queue.
func (r Result) Heavy() bool { return r.Class != "" }

type customRule struct {
	re    *regexp.Regexp
	class string
	estMB int
}

// Classifier holds the class table plus user rules.
type Classifier struct {
	classes map[string]Class
	custom  []customRule
}

// New builds a classifier. Invalid user patterns are skipped and returned.
func New(custom []Custom) (*Classifier, []string) {
	c := &Classifier{classes: Defaults()}
	var bad []string
	for _, u := range custom {
		if u.Name == "" {
			continue
		}
		cl, known := c.classes[u.Name]
		if !known {
			cl = Class{Name: u.Name, EstMB: 1024}
		}
		if len(u.Match) == 0 && u.EstimateMB > 0 {
			cl.EstMB = u.EstimateMB // a plain override of the class default
		}
		if !known && u.EstimateMB > 0 {
			cl.EstMB = u.EstimateMB
		}
		cl.Exclusive = cl.Exclusive || u.Exclusive
		cl.Server = cl.Server || u.Server
		c.classes[u.Name] = cl
		for _, pat := range u.Match {
			re, err := regexp.Compile("(?i)" + pat)
			if err != nil {
				bad = append(bad, pat)
				continue
			}
			c.custom = append(c.custom, customRule{re: re, class: u.Name, estMB: u.EstimateMB})
		}
	}
	return c, bad
}

var std, _ = New(nil)

// Classify uses the default table.
func Classify(cmd string) Result { return std.Classify(cmd) }

// Class returns a class by name.
func (c *Classifier) Class(name string) (Class, bool) {
	cl, ok := c.classes[name]
	return cl, ok
}

// Forced returns the result for a class named by the caller (`run --class`).
func (c *Classifier) Forced(name, sig string) Result {
	cl, ok := c.classes[name]
	if !ok {
		cl = Class{Name: name, EstMB: 1024}
	}
	return Result{Class: cl.Name, EstMB: cl.EstMB, Exclusive: cl.Exclusive, Server: cl.Server, Sig: sig}
}

// Classify returns the heaviest class among the simple commands of cmd.
func (c *Classifier) Classify(cmd string) Result {
	r, _ := c.Heaviest(cmd)
	return r
}

// Heaviest is Classify that also returns the words of the simple command
// that decided the class (nil when the command is not heavy).
func (c *Classifier) Heaviest(cmd string) (Result, []string) {
	var best Result
	var words []string
	if len(cmd) > 64<<10 {
		return best, nil // not a command anyone typed; never gate it
	}
	for _, argv := range cmdline.Simple(cmd) {
		r := c.one(argv)
		if r.Class != "" && (best.Class == "" || r.EstMB > best.EstMB) {
			excl := best.Exclusive
			best = r
			best.Exclusive = best.Exclusive || excl
			words = stripKeywords(argv)
		} else if r.Exclusive {
			best.Exclusive = true
		}
	}
	return best, words
}

// Tokens picks the words of a command that identify its process tree: the
// program name first, then its longest plain arguments.
func Tokens(argv []string) []string {
	if len(argv) == 0 {
		return nil
	}
	out := []string{cmdline.Base(argv[0])}
	var long []string
	for _, a := range argv[1:] {
		if strings.HasPrefix(a, "-") || strings.ContainsAny(a, "=$%*?<>|&;") {
			continue
		}
		if i := strings.LastIndexAny(a, `/\`); i >= 0 {
			a = a[i+1:] // quoting and separators vary between shells; names do not
		}
		if len(a) >= 5 {
			long = append(long, strings.ToLower(a))
		}
	}
	sort.SliceStable(long, func(i, j int) bool { return len(long[i]) > len(long[j]) })
	if len(long) > 3 {
		long = long[:3]
	}
	return append(out, long...)
}

func (c *Classifier) one(argv []string) Result {
	argv = stripKeywords(argv)
	if len(argv) == 0 {
		return Result{}
	}
	if len(c.custom) > 0 {
		norm := cmdline.Base(argv[0])
		if len(argv) > 1 {
			norm += " " + strings.Join(argv[1:], " ")
		}
		for _, u := range c.custom {
			if u.re.MatchString(norm) {
				r := c.result(u.class, sigOf(argv, 3))
				if u.estMB > 0 {
					r.EstMB = u.estMB
				}
				return r
			}
		}
	}
	class, sig := builtin(argv, 0)
	if class == "" {
		return Result{}
	}
	return c.result(class, sig)
}

func (c *Classifier) result(class, sig string) Result {
	cl, ok := c.classes[class]
	if !ok {
		return Result{}
	}
	return Result{Class: cl.Name, EstMB: cl.EstMB, Exclusive: cl.Exclusive, Server: cl.Server, Sig: sig}
}

var keywords = map[string]bool{"do": true, "then": true, "else": true, "if": true, "elif": true, "while": true, "until": true, "!": true}

func stripKeywords(argv []string) []string {
	for len(argv) > 0 && keywords[argv[0]] {
		argv = argv[1:]
	}
	return argv
}

// sigOf is the command name plus up to n-1 following non-flag words.
func sigOf(argv []string, n int) string {
	out := []string{cmdline.Base(argv[0])}
	for _, a := range argv[1:] {
		if len(out) >= n {
			break
		}
		if strings.HasPrefix(a, "-") || strings.ContainsAny(a, `/\=`) {
			continue
		}
		out = append(out, strings.ToLower(a))
	}
	return strings.Join(out, " ")
}

func hasAny(args []string, flags ...string) bool {
	for _, a := range args {
		la := strings.ToLower(a)
		for _, f := range flags {
			if la == f || strings.HasPrefix(la, f+"=") {
				return true
			}
		}
	}
	return false
}

// isInfo reports a help or version request: never heavy.
func isInfo(args []string) bool {
	if hasAny(args, "--help", "-h", "--version", "-?", "/?") {
		return true
	}
	if len(args) > 0 && (args[0] == "help" || args[0] == "version") {
		return true
	}
	// `tool -v` alone asks for the version; `pytest -v tests/` does not.
	return len(args) == 1 && (args[0] == "-V" || args[0] == "-v")
}

var scriptExts = []string{".sh", ".bash", ".zsh", ".ps1", ".cmd", ".bat", ".py"}

// scriptFile classifies a script by its file name: ./build.sh, run_tests.py.
// Only the clear cases count; a script is otherwise unknown and never gated.
func scriptFile(path string) string {
	l := strings.ToLower(path)
	isScript := strings.HasPrefix(l, "./") || strings.HasPrefix(l, `.\`)
	name := l
	if i := strings.LastIndexAny(name, `/\`); i >= 0 {
		name = name[i+1:]
	}
	for _, ext := range scriptExts {
		if strings.HasSuffix(name, ext) {
			name, isScript = name[:len(name)-len(ext)], true
			break
		}
	}
	if !isScript {
		return ""
	}
	switch c := script(name); c {
	case Build, Test, Browser:
		return c
	case Check:
		if strings.HasPrefix(name, "lint") || strings.HasPrefix(name, "typecheck") {
			return c
		}
	}
	return ""
}

// shellScript handles `bash -c "..."` reached through a wrapper, and
// `bash build.sh` / `powershell -File build.ps1`.
func shellScript(base string, args []string, depth int) (string, string) {
	for i, a := range args {
		la := strings.ToLower(a)
		inner := ""
		switch {
		case base == "cmd" && (la == "/c" || la == "/k"):
			inner = strings.Join(args[i+1:], " ")
		case base != "cmd" && (la == "-c" || la == "-command" || (len(la) > 2 && la[0] == '-' && la[1] != '-' && strings.HasSuffix(la, "c") && base != "pwsh" && base != "powershell")):
			if base == "pwsh" || base == "powershell" {
				inner = strings.Join(args[i+1:], " ")
			} else if i+1 < len(args) {
				inner = args[i+1]
			}
		case la == "-file" || la == "-f":
			if i+1 < len(args) {
				if c := scriptFile(args[i+1]); c != "" {
					return c, sigOf([]string{args[i+1]}, 1)
				}
			}
			return "", ""
		case strings.HasPrefix(a, "-") || (base == "cmd" && strings.HasPrefix(a, "/")):
			continue
		default:
			if c := scriptFile(a); c != "" {
				return c, sigOf([]string{a}, 1)
			}
			return "", ""
		}
		if inner != "" {
			for _, argv := range cmdline.Simple(inner) {
				if c, s := builtin(stripKeywords(argv), depth+1); c != "" {
					return c, s
				}
			}
			return "", ""
		}
	}
	return "", ""
}

// words returns the non-flag arguments, skipping the value of every flag
// listed in valueFlags (flags given as --name=value carry their own value).
func words(args []string, valueFlags ...string) []string {
	var out []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			out = append(out, args[i+1:]...)
			break
		}
		if strings.HasPrefix(a, "-") && len(a) > 1 {
			for _, f := range valueFlags {
				if a == f {
					i++
					break
				}
			}
			continue
		}
		out = append(out, a)
	}
	return out
}

// builtin classifies one simple command with the built-in table.
func builtin(argv []string, depth int) (class, sig string) {
	if len(argv) == 0 || depth > 5 {
		return "", ""
	}
	base := cmdline.Base(argv[0])
	args := argv[1:]
	if i := strings.IndexByte(base, '@'); i > 0 {
		base = base[:i] // npx jest@29
	}

	// The simulated hog names its own class (tests and the demo).
	if base == brand.SimName || base == brand.Name {
		return simHog(base, args)
	}
	if isInfo(args) {
		return "", ""
	}
	if cmdline.IsShell(base) {
		return shellScript(base, args, depth)
	}
	if w, ok := wrappers[base]; ok {
		if rest := w(args); len(rest) > 0 {
			return builtin(rest, depth+1)
		}
		if base != "uv" && base != "poetry" && base != "pipenv" && base != "pdm" && base != "hatch" && base != "bundle" && base != "dotnet" && base != "conda" {
			return "", ""
		}
	}
	switch base {
	case "npm", "pnpm", "yarn", "bun":
		return packageManager(base, args, depth)
	case "python", "python3", "py", "pypy", "pypy3":
		return python(args, depth)
	case "node", "nodejs", "tsx", "ts-node":
		return node(base, args, depth)
	case "deno":
		w := words(args)
		if len(w) >= 2 && w[0] == "task" {
			return script(w[1]), "deno task " + w[1]
		}
	}
	if strings.HasPrefix(base, "python3.") || strings.HasPrefix(base, "python2") {
		return python(args, depth)
	}
	if f, ok := tools[base]; ok {
		class = f(args)
		if class == "" {
			return "", ""
		}
		return class, sigOf(argv, 2)
	}
	if isEngine(base, argv) {
		return Engine, base
	}
	if c := scriptFile(argv[0]); c != "" {
		return c, sigOf(argv, 1)
	}
	return "", ""
}

func simHog(base string, args []string) (string, string) {
	if base == brand.Name {
		if len(args) == 0 || args[0] != "__sim" {
			return "", ""
		}
		args = args[1:]
	}
	if len(args) == 0 || args[0] != "hog" {
		return "", ""
	}
	for i, a := range args {
		if a == "--class" && i+1 < len(args) && args[i+1] != "" {
			return args[i+1], "sim hog " + args[i+1]
		}
		if strings.HasPrefix(a, "--class=") && len(a) > 8 {
			return a[8:], "sim hog " + a[8:]
		}
	}
	return "", ""
}

// wrappers run the command that follows them. Each returns the inner command,
// or nil when there is none.
var wrappers = map[string]func(args []string) []string{
	"npx":      afterFlags("-p", "--package", "-c", "--call"),
	"bunx":     afterFlags(),
	"pnpx":     afterFlags(),
	"uvx":      afterFlags("--from", "--with", "-p", "--python"),
	"xvfb-run": afterFlags("-s", "--server-args", "-n", "-e"),
	"nyc":      afterFlags("-r", "--reporter"),
	"c8":       afterFlags("-r", "--reporter"),
	"percy":    sub1("exec"),
	"dotenv":   afterDashDash,
	"dotenvx":  sub1("run"),
	"mise":     sub1("exec", "x"),
	"wsl":      afterFlags("-d", "--distribution", "-u", "--user", "--cd"),
	"cross-env": func(args []string) []string {
		for len(args) > 0 && strings.Contains(args[0], "=") {
			args = args[1:]
		}
		return args
	},
	"uv":     sub1("run"),
	"poetry": sub1("run"),
	"pipenv": sub1("run"),
	"pdm":    sub1("run"),
	"hatch":  sub1("run"),
	"rye":    sub1("run"),
	"bundle": sub1("exec"),
	"conda":  sub1("run"),
	"coverage": func(args []string) []string {
		if len(args) > 2 && args[0] == "run" && args[1] == "-m" {
			return args[2:]
		}
		return nil
	},
	"dotnet": func(args []string) []string {
		if len(args) > 2 && args[0] == "tool" && args[1] == "run" {
			return args[2:]
		}
		return nil
	},
}

func afterDashDash(args []string) []string {
	for i, a := range args {
		if a == "--" {
			return args[i+1:]
		}
	}
	return nil
}

// afterFlags skips leading flags (and the values of the listed ones).
func afterFlags(valueFlags ...string) func([]string) []string {
	return func(args []string) []string {
		for i := 0; i < len(args); i++ {
			a := args[i]
			if a == "--" || a == "-e" || a == "--exec" {
				return args[i+1:]
			}
			if !strings.HasPrefix(a, "-") {
				return args[i:]
			}
			for _, f := range valueFlags {
				if a == f {
					i++
					break
				}
			}
		}
		return nil
	}
}

// sub1 unwraps `tool <sub> [flags] [--] command...` for the given subcommands.
func sub1(subs ...string) func([]string) []string {
	return func(args []string) []string {
		if len(args) == 0 {
			return nil
		}
		for _, s := range subs {
			if args[0] == s {
				return afterFlags("--with", "--python", "-p", "-n", "--name", "--group", "--extra", "-f", "--env-file")(args[1:])
			}
		}
		return nil
	}
}

var pmBuiltins = map[string]bool{
	// Subcommands that are not scripts (so `pnpm <word>` and `yarn <word>` are
	// only treated as scripts for other words).
	"add": true, "audit": true, "bin": true, "cache": true, "config": true, "create": true, "dedupe": true, "dlx": true,
	"exec": true, "help": true, "import": true, "info": true, "init": true, "link": true, "list": true, "ls": true,
	"login": true, "logout": true, "outdated": true, "owner": true, "pack": true, "patch": true, "prune": true,
	"publish": true, "remove": true, "rm": true, "root": true, "store": true, "unlink": true, "uninstall": true,
	"version": true, "view": true, "why": true, "whoami": true, "pkg": true, "prefix": true, "search": true,
	"set": true, "get": true, "doctor": true, "env": true, "global": true, "plugin": true, "policies": true,
	"versions": true, "licenses": true, "explain": true, "fund": true, "ping": true, "token": true, "team": true,
	"access": true, "star": true, "stars": true, "docs": true, "repo": true, "bugs": true, "completion": true,
	"npm": true, "node": true, "pm": true, "x": true, "upgrade-interactive": true, "constraints": true, "stage": true,
	"deploy": true, "fetch": true, "licences": true, "setup": true, "self-update": true, "tag": true, "dist-tag": true,
}

var pmInstall = map[string]bool{"install": true, "i": true, "ci": true, "add": true, "update": true, "up": true,
	"upgrade": true, "rebuild": true, "install-test": true, "it": true, "cit": true, "clean-install": true, "isntall": true}

var pmValueFlags = []string{"--filter", "-F", "-w", "--workspace", "-C", "--dir", "--prefix", "--cwd", "--registry", "--loglevel", "--if-present-script"}

func packageManager(pm string, args []string, depth int) (string, string) {
	w := words(args, pmValueFlags...)
	if len(w) == 0 {
		if pm == "yarn" && !hasAny(args, "--version", "-v") {
			return Install, "yarn install"
		}
		return "", ""
	}
	sub := strings.ToLower(w[0])
	rest := w[1:]
	switch sub {
	case "run", "run-script", "rum", "urn":
		if len(rest) == 0 {
			return "", ""
		}
		if pm == "bun" && strings.ContainsAny(rest[0], `./\`) {
			return "", "" // bun run file.ts
		}
		return script(rest[0]), pm + " run " + strings.ToLower(rest[0])
	case "test", "t", "tst":
		return Test, pm + " test"
	case "start":
		return Server, pm + " start"
	case "exec", "x", "dlx":
		if inner := afterFlags("-c", "--call", "-p", "--package")(argsAfter(args, w[0])); len(inner) > 0 {
			return builtin(inner, depth+1)
		}
		return "", ""
	case "workspace":
		if pm == "yarn" && len(rest) >= 2 {
			return packageManager(pm, rest[1:], depth)
		}
		return "", ""
	case "workspaces":
		for i, r := range rest {
			if r == "run" && i+1 < len(rest) {
				return script(rest[i+1]), pm + " run " + strings.ToLower(rest[i+1])
			}
		}
		return "", ""
	case "build":
		if pm == "bun" {
			return Build, "bun build"
		}
	}
	if pmInstall[sub] {
		return Install, pm + " install"
	}
	if pm == "npm" || pmBuiltins[sub] {
		return "", ""
	}
	if pm == "bun" && strings.ContainsAny(sub, `./\`) {
		return "", "" // bun file.ts
	}
	// pnpm <script>, yarn <script>, bun <script>.
	if c := script(sub); c != "" {
		return c, pm + " run " + sub
	}
	return "", ""
}

func argsAfter(args []string, word string) []string {
	for i, a := range args {
		if a == word {
			return args[i+1:]
		}
	}
	return nil
}

// script classifies a package script, task or make target by its name.
func script(name string) string {
	n := strings.ToLower(name)
	toks := strings.FieldsFunc(n, func(r rune) bool { return r == ':' || r == '-' || r == '_' || r == '.' || r == '/' })
	has := func(ws ...string) bool {
		for _, t := range toks {
			for _, w := range ws {
				if t == w {
					return true
				}
			}
		}
		return false
	}
	switch {
	case strings.HasPrefix(n, "e2e") || has("e2e", "cypress", "playwright"):
		return Browser
	case strings.HasPrefix(n, "test") || has("test", "tests", "spec", "specs", "jest", "vitest", "unit", "coverage", "ci"):
		return Test
	case strings.HasPrefix(n, "build") || has("build", "compile", "bundle", "precompile"):
		return Build
	case strings.HasPrefix(n, "lint") || strings.HasPrefix(n, "typecheck") || strings.HasPrefix(n, "type-check") ||
		has("lint", "typecheck", "tsc", "eslint", "types", "check"):
		return Check
	case strings.HasPrefix(n, "dev") || strings.HasPrefix(n, "start") || strings.HasPrefix(n, "serve") ||
		has("dev", "start", "serve", "watch", "preview", "storybook"):
		return Server
	}
	return ""
}

// targets picks the heaviest class among several script-like names.
func targets(names []string) string {
	rank := map[string]int{Build: 5, Browser: 4, Test: 3, Check: 2, Server: 1}
	best := ""
	for _, n := range names {
		for _, part := range strings.Split(n, ",") {
			if c := script(part); rank[c] > rank[best] {
				best = c
			}
		}
	}
	return best
}

var pyModules = map[string]string{
	"pytest": Test, "unittest": Test, "nose2": Test, "tox": Test, "nox": Test, "behave": Test, "robot": Test,
	"build": Build, "compileall": "", "nuitka": Build, "pyinstaller": Build, "PyInstaller": Build,
	"mypy": Check, "pyright": Check, "pylint": Check,
	"http.server": Server, "uvicorn": Server, "gunicorn": Server, "flask": Server, "streamlit": Server,
	"jupyter": Server, "jupyterlab": Server, "notebook": Server, "hypercorn": Server,
}

func python(args []string, depth int) (string, string) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "-c":
			return "", ""
		case a == "-m":
			if i+1 >= len(args) {
				return "", ""
			}
			mod := args[i+1]
			if mod == "pip" || mod == "uv" || mod == "poetry" || mod == "coverage" || mod == "playwright" {
				return builtin(args[i+1:], depth+1)
			}
			if c, ok := pyModules[mod]; ok && c != "" {
				if mod == "flask" && !contains(args[i+2:], "run") {
					return "", ""
				}
				return c, "python -m " + mod
			}
			return "", ""
		case a == "-W" || a == "-X":
			i++
		case strings.HasPrefix(a, "-"):
		default:
			// A script file.
			file := cmdline.Base(a)
			rest := args[i+1:]
			if c := scriptFile(a); (c == Build || c == Test) && file != "setup.py" && file != "manage.py" {
				return c, "python " + file
			}
			switch file {
			case "manage.py":
				if contains(rest, "test") {
					return Test, "python manage.py test"
				}
				if contains(rest, "runserver") {
					return Server, "python manage.py runserver"
				}
			case "setup.py":
				for _, r := range rest {
					switch r {
					case "build", "build_ext", "install", "develop", "bdist_wheel", "sdist", "bdist":
						return Build, "python setup.py " + r
					case "test":
						return Test, "python setup.py test"
					}
				}
			}
			return "", ""
		}
	}
	return "", ""
}

func contains(args []string, w string) bool {
	for _, a := range args {
		if a == w {
			return true
		}
	}
	return false
}

var reNodeBin = regexp.MustCompile(`(?i)node_modules[/\\](?:\.bin[/\\])?([a-z0-9@_.-]+)`)

func node(base string, args []string, depth int) (string, string) {
	if base == "node" || base == "nodejs" {
		if hasAny(args, "--test") {
			return Test, "node --test"
		}
	}
	if base == "tsx" && len(args) > 0 && args[0] == "watch" {
		return Server, "tsx watch"
	}
	// node ./node_modules/.bin/jest, node node_modules/jest/bin/jest.js
	for i, a := range args {
		if strings.HasPrefix(a, "-") {
			continue
		}
		if m := reNodeBin.FindStringSubmatch(a); m != nil {
			tool := strings.ToLower(m[1])
			if alias, ok := nodePackages[tool]; ok {
				tool = alias
			}
			return builtin(append([]string{tool}, args[i+1:]...), depth+1)
		}
		break
	}
	return "", ""
}

// nodePackages maps a package directory to the tool it provides.
var nodePackages = map[string]string{"typescript": "tsc", "@playwright": "playwright", "@angular": "ng", "webpack-cli": "webpack"}

func goRule(args []string) string {
	ws := lower(words(args, "-C"))
	if len(ws) == 0 {
		return ""
	}
	switch ws[0] {
	case "test":
		return Test
	case "build", "install":
		return Build
	case "vet":
		return Check
	case "get":
		return Install
	case "mod":
		if len(ws) > 1 && (ws[1] == "download" || ws[1] == "tidy" || ws[1] == "vendor") {
			return Install
		}
	}
	return ""
}

// first returns the first non-flag word in lower case.
func first(args []string, valueFlags ...string) string {
	if w := words(args, valueFlags...); len(w) > 0 {
		return strings.ToLower(w[0])
	}
	return ""
}

// bySub returns a rule that looks only at the first subcommand.
func bySub(m map[string]string, def string, valueFlags ...string) func([]string) string {
	return func(args []string) string {
		s := first(args, valueFlags...)
		if c, ok := m[s]; ok {
			return c
		}
		return def
	}
}

func always(class string, none ...string) func([]string) string {
	return func(args []string) string {
		if len(none) > 0 && hasAny(args, none...) {
			return ""
		}
		return class
	}
}

var noRun = []string{"-n", "--dry-run", "--just-print", "-q", "--question", "-p", "--print-data-base"}

func makeRule(args []string) string {
	if hasAny(args, noRun...) {
		return ""
	}
	var ts []string
	for _, w := range words(args, "-C", "-f", "-j", "--directory", "--file", "--jobs", "-l", "-I", "-o", "-W") {
		if !strings.Contains(w, "=") {
			ts = append(ts, strings.ToLower(w))
		}
	}
	if len(ts) == 0 {
		return Build
	}
	light := map[string]bool{"clean": true, "distclean": true, "mostlyclean": true, "help": true, "format": true, "fmt": true,
		"tidy": true, "version": true, "list": true, "info": true, "print": true, "env": true, "uninstall": true}
	rank := map[string]int{Build: 5, Browser: 4, Test: 3, Check: 2, Server: 1}
	best := ""
	for _, t := range ts {
		if light[t] || strings.HasPrefix(t, "print-") || strings.HasPrefix(t, "clean") {
			continue
		}
		c := script(t)
		if t == "check" || t == "distcheck" {
			c = Test // the GNU convention: `make check` runs the test suite
		}
		if c == "" {
			c = Build // an unknown target of a build tool is a build
		}
		if rank[c] > rank[best] {
			best = c
		}
	}
	return best
}

func gradleRule(args []string) string {
	ws := words(args, "-p", "--project-dir", "-b", "--build-file", "-c", "--settings-file", "-g", "-I", "--init-script", "-x", "--exclude-task", "--max-workers")
	rank := map[string]int{Build: 4, Test: 3, Check: 2, Server: 1}
	best := ""
	for _, w := range ws {
		t := strings.ToLower(w)
		if i := strings.LastIndexByte(t, ':'); i >= 0 {
			t = t[i+1:]
		}
		c := ""
		switch {
		case t == "test" || t == "check" || strings.HasSuffix(t, "test") || strings.HasSuffix(t, "tests") || t == "verify" || t == "integration-test":
			c = Test
		case t == "build" || strings.HasPrefix(t, "assemble") || strings.HasPrefix(t, "bundle") || strings.HasPrefix(t, "install") ||
			strings.HasPrefix(t, "compile") || t == "jar" || t == "war" || t == "bootjar" || strings.HasPrefix(t, "publish") ||
			t == "package" || t == "deploy" || t == "shadowjar" || t == "dist":
			c = Build
		case strings.HasPrefix(t, "lint") || t == "detekt" || t == "ktlintcheck" || t == "spotlesscheck":
			c = Check
		case t == "bootrun" || t == "run":
			c = Server
		}
		if rank[c] > rank[best] {
			best = c
		}
	}
	return best
}

func tscRule(args []string) string {
	switch {
	case hasAny(args, "--init", "--showconfig", "--listfilesonly", "--all", "-v"):
		return ""
	case hasAny(args, "--watch", "-w"):
		return Server
	case hasAny(args, "--noemit"):
		return Check
	}
	return Build
}

func dockerRule(args []string) string {
	ws := words(args, "-H", "--host", "-c", "--context", "-f", "--file", "-p", "--project-name", "--project-directory", "--env-file", "--profile")
	if len(ws) == 0 {
		return ""
	}
	a := strings.ToLower(ws[0])
	b := ""
	if len(ws) > 1 {
		b = strings.ToLower(ws[1])
	}
	switch a {
	case "build", "bake":
		return Container
	case "buildx", "image", "builder":
		if b == "build" || b == "bake" {
			return Container
		}
	case "compose":
		if b == "up" || b == "build" || b == "run" || b == "watch" {
			return Container
		}
	}
	return ""
}

func composeRule(args []string) string {
	switch first(args, "-f", "--file", "-p", "--project-name", "--env-file", "--profile") {
	case "up", "build", "run":
		return Container
	}
	return ""
}

func turboRule(args []string) string {
	ws := words(args, "--filter", "-F", "--cwd", "--concurrency", "--cache-dir", "--output-logs", "-t", "--target", "--targets", "--projects", "-p", "--base", "--head", "--exclude", "--scope")
	var names []string
	for _, w := range ws {
		lw := strings.ToLower(w)
		if lw == "run" || lw == "run-many" || lw == "affected" || lw == "exec" || lw == "watch" {
			continue
		}
		names = append(names, lw)
	}
	// nx affected -t test, nx run-many --target=build
	for i, a := range args {
		la := strings.ToLower(a)
		for _, f := range []string{"-t", "--target", "--targets"} {
			if la == f && i+1 < len(args) {
				names = append(names, strings.ToLower(args[i+1]))
			} else if strings.HasPrefix(la, f+"=") {
				names = append(names, la[len(f)+1:])
			}
		}
	}
	return targets(names)
}

func browserBinary(args []string) string {
	if hasAny(args, "--headless", "--remote-debugging-port", "--remote-debugging-pipe") {
		return Browser
	}
	return ""
}

func cmakeRule(args []string) string {
	if hasAny(args, "--build") {
		return Build
	}
	return ""
}

var pyServe = map[string]string{"run": Server, "": ""}

// tools maps a command name to its rule. A rule returns "" for "not heavy".
var tools = map[string]func(args []string) string{
	// test runners
	"pytest":   always(Test, "--collect-only", "--co", "--fixtures", "--markers", "--setup-plan"),
	"py.test":  always(Test, "--collect-only", "--co"),
	"jest":     always(Test, "--showconfig", "--listtests", "--clearcache", "--init"),
	"vitest":   bySub(map[string]string{"list": "", "init": ""}, Test),
	"mocha":    always(Test),
	"ava":      always(Test),
	"jasmine":  bySub(map[string]string{"init": ""}, Test),
	"karma":    bySub(map[string]string{"start": Test, "run": Test}, ""),
	"tox":      always(Test, "-l", "--listenvs"),
	"nox":      always(Test, "-l", "--list"),
	"ctest":    always(Test, "-n", "--show-only"),
	"phpunit":  always(Test),
	"pest":     always(Test),
	"rspec":    always(Test),
	"behave":   always(Test),
	"go":       goRule,
	"deno":     bySub(map[string]string{"test": Test, "check": Check, "compile": Build, "bench": Test}, ""),
	"cargo":    cargoRule,
	"dotnet":   bySub(map[string]string{"test": Test, "build": Build, "publish": Build, "pack": Build, "msbuild": Build, "restore": Install, "watch": Server, "run": Server, "format": Check}, ""),
	"mvn":      mvnRule,
	"mvnw":     mvnRule,
	"mvnd":     mvnRule,
	"gradle":   gradleRule,
	"gradlew":  gradleRule,
	"sbt":      func(a []string) string { return targets(lower(words(a))) },
	"lein":     bySub(map[string]string{"test": Test, "uberjar": Build, "jar": Build, "compile": Build, "run": Server}, ""),
	"mix":      bySub(map[string]string{"test": Test, "compile": Build, "release": Build, "deps.get": Install, "phx.server": Server, "dialyzer": Check}, ""),
	"swift":    bySub(map[string]string{"build": Build, "test": Test, "run": Build}, ""),
	"zig":      func(a []string) string { return zigRule(a) },
	"flutter":  flutterRule,
	"dart":     bySub(map[string]string{"test": Test, "compile": Build, "analyze": Check}, ""),
	"bazel":    bazelRule,
	"bazelisk": bazelRule,
	"buck":     bazelRule,
	"buck2":    bazelRule,
	"pants":    bazelRule,
	"stack":    bySub(map[string]string{"build": Build, "test": Test, "install": Build}, ""),
	"cabal":    bySub(map[string]string{"build": Build, "test": Test, "install": Build, "v2-build": Build}, ""),
	"dune":     bySub(map[string]string{"build": Build, "test": Test, "runtest": Test}, ""),
	"xcodebuild": func(a []string) string {
		if hasAny(a, "-list", "-version", "-showbuildsettings", "-showsdks", "-usage") {
			return ""
		}
		if contains(a, "test") || contains(a, "test-without-building") {
			return Test
		}
		return Build
	},

	// builds
	"make":         makeRule,
	"gmake":        makeRule,
	"mingw32-make": makeRule,
	"nmake":        makeRule,
	"cmake":        cmakeRule,
	"ninja":        always(Build, "-t", "-n", "--version"),
	"msbuild":      always(Build, "-version", "/version", "-ver", "/ver"),
	"scons":        always(Build, "-c", "--clean", "-n"),
	"ant":          always(Build, "-p", "-projecthelp", "-version"),
	"meson":        bySub(map[string]string{"compile": Build, "test": Test, "install": Build}, ""),
	"tsc":          tscRule,
	"vue-tsc": func(a []string) string {
		return map[string]string{Build: Check, Check: Check, Server: Server, "": ""}[tscRule(a)]
	},
	"next":               bySub(map[string]string{"build": Build, "export": Build, "dev": Server, "start": Server, "lint": Check}, ""),
	"vite":               bySub(map[string]string{"build": Build, "dev": Server, "serve": Server, "preview": Server, "": Server}, ""),
	"webpack":            webpackRule,
	"webpack-cli":        webpackRule,
	"webpack-dev-server": always(Server),
	"rollup":             func(a []string) string { return pick(hasAny(a, "-w", "--watch"), Server, Build) },
	"rspack":             bySub(map[string]string{"build": Build, "serve": Server, "dev": Server}, ""),
	"parcel":             bySub(map[string]string{"build": Build, "serve": Server, "watch": Server, "": Server}, Server),
	"nuxt":               bySub(map[string]string{"build": Build, "generate": Build, "dev": Server, "preview": Server, "start": Server, "typecheck": Check}, ""),
	"nuxi":               bySub(map[string]string{"build": Build, "generate": Build, "dev": Server, "preview": Server, "typecheck": Check}, ""),
	"astro":              bySub(map[string]string{"build": Build, "check": Check, "dev": Server, "preview": Server}, ""),
	"gatsby":             bySub(map[string]string{"build": Build, "develop": Server, "serve": Server}, ""),
	"remix":              bySub(map[string]string{"build": Build, "vite:build": Build, "dev": Server, "vite:dev": Server}, ""),
	"svelte-kit":         bySub(map[string]string{"build": Build, "dev": Server, "preview": Server}, ""),
	"ng":                 bySub(map[string]string{"build": Build, "b": Build, "test": Test, "t": Test, "e2e": Browser, "lint": Check, "serve": Server, "s": Server}, ""),
	"react-scripts":      bySub(map[string]string{"build": Build, "test": Test, "start": Server}, ""),
	"craco":              bySub(map[string]string{"build": Build, "test": Test, "start": Server}, ""),
	"vue-cli-service":    func(a []string) string { return script(first(a)) },
	"expo":               bySub(map[string]string{"export": Build, "build": Build, "prebuild": Build, "start": Server, "run:android": Build, "run:ios": Build}, ""),
	"react-native":       bySub(map[string]string{"run-android": Build, "run-ios": Build, "bundle": Build, "start": Server}, ""),
	"electron-builder":   always(Build),
	"electron-forge":     bySub(map[string]string{"make": Build, "package": Build, "publish": Build, "start": Server}, ""),
	"tauri":              bySub(map[string]string{"build": Build, "dev": Server}, ""),
	"storybook":          bySub(map[string]string{"build": Build, "dev": Server, "test": Browser}, ""),
	"build-storybook":    always(Build),
	"start-storybook":    always(Server),
	"test-storybook":     always(Browser),
	"docusaurus":         bySub(map[string]string{"build": Build, "start": Server, "serve": Server}, ""),
	"jekyll":             bySub(map[string]string{"build": Build, "b": Build, "serve": Server, "s": Server}, ""),
	"mkdocs":             bySub(map[string]string{"build": Build, "serve": Server}, ""),
	"pyinstaller":        always(Build),
	"nuitka":             always(Build),
	"maturin":            bySub(map[string]string{"build": Build, "develop": Build}, ""),
	"wasm-pack":          bySub(map[string]string{"build": Build, "test": Test}, ""),
	"trunk":              bySub(map[string]string{"build": Build, "serve": Server}, ""),
	"nx":                 turboRule,
	"turbo":              turboRule,
	"lerna":              turboRule,
	"moon":               turboRule,
	"rush":               bySub(map[string]string{"build": Build, "rebuild": Build, "test": Test, "install": Install, "update": Install}, ""),
	"just": func(a []string) string {
		return targets(lower(words(a, "-f", "--justfile", "-d", "--working-directory")))
	},
	"task":        func(a []string) string { return targets(lower(words(a, "-t", "--taskfile", "-d", "--dir"))) },
	"mage":        func(a []string) string { return targets(lower(words(a))) },
	"rake":        func(a []string) string { return targets(lower(words(a))) },
	"invoke":      func(a []string) string { return targets(lower(words(a))) },
	"inv":         func(a []string) string { return targets(lower(words(a))) },
	"grunt":       func(a []string) string { return targets(lower(words(a))) },
	"gulp":        func(a []string) string { return targets(lower(words(a))) },
	"npm-run-all": func(a []string) string { return targets(lower(words(a))) },
	"run-s":       func(a []string) string { return targets(lower(words(a))) },
	"run-p":       func(a []string) string { return targets(lower(words(a))) },
	"earthly":     always(Container, "ls", "doc"),
	"autoninja":   always(Engine),

	// checks
	"eslint":        always(Check, "--init", "--print-config", "--env-info"),
	"mypy":          always(Check),
	"dmypy":         bySub(map[string]string{"run": Check, "check": Check, "start": Check}, ""),
	"pyright":       always(Check),
	"basedpyright":  always(Check),
	"pylint":        always(Check),
	"pyre":          always(Check),
	"pytype":        always(Check),
	"golangci-lint": bySub(map[string]string{"run": Check}, ""),
	"staticcheck":   always(Check),
	"stylelint":     always(Check),
	"svelte-check":  always(Check),
	"flow":          bySub(map[string]string{"check": Check, "status": Check, "": Check}, ""),
	"phpstan":       always(Check),
	"psalm":         always(Check),
	"rubocop":       always(Check),
	"srb":           bySub(map[string]string{"tc": Check, "typecheck": Check}, ""),
	"detekt":        always(Check),
	"ktlint":        always(Check),
	"clang-tidy":    always(Check),
	"cppcheck":      always(Check),
	"semgrep":       always(Check),
	"knip":          always(Check),

	// installs
	"pip":        bySub(map[string]string{"install": Install, "download": Install, "wheel": Install}, ""),
	"pip3":       bySub(map[string]string{"install": Install, "download": Install, "wheel": Install}, ""),
	"pipx":       bySub(map[string]string{"install": Install, "upgrade": Install}, ""),
	"pip-sync":   always(Install),
	"uv":         uvRule,
	"poetry":     bySub(map[string]string{"install": Install, "update": Install, "lock": Install, "add": Install, "build": Build}, ""),
	"pipenv":     bySub(map[string]string{"install": Install, "sync": Install, "update": Install, "lock": Install}, ""),
	"pdm":        bySub(map[string]string{"install": Install, "sync": Install, "add": Install, "update": Install, "build": Build}, ""),
	"hatch":      bySub(map[string]string{"build": Build, "test": Test}, ""),
	"conda":      condaRule,
	"mamba":      condaRule,
	"micromamba": condaRule,
	"gem":        bySub(map[string]string{"install": Install, "update": Install}, ""),
	"bundle":     bySub(map[string]string{"install": Install, "update": Install, "": Install}, ""),
	"composer":   bySub(map[string]string{"install": Install, "update": Install, "require": Install}, ""),
	"apt":        bySub(map[string]string{"install": Install, "upgrade": Install, "full-upgrade": Install, "dist-upgrade": Install, "build-dep": Install}, ""),
	"apt-get":    bySub(map[string]string{"install": Install, "upgrade": Install, "dist-upgrade": Install, "build-dep": Install}, ""),
	"dnf":        bySub(map[string]string{"install": Install, "upgrade": Install, "update": Install}, ""),
	"yum":        bySub(map[string]string{"install": Install, "upgrade": Install, "update": Install}, ""),
	"apk":        bySub(map[string]string{"add": Install, "upgrade": Install}, ""),
	"brew":       bySub(map[string]string{"install": Install, "upgrade": Install, "bundle": Install, "reinstall": Install}, ""),
	"choco":      bySub(map[string]string{"install": Install, "upgrade": Install}, ""),
	"scoop":      bySub(map[string]string{"install": Install, "update": Install}, ""),
	"winget":     bySub(map[string]string{"install": Install, "upgrade": Install, "import": Install}, ""),
	"nuget":      bySub(map[string]string{"restore": Install, "install": Install}, ""),
	"vcpkg":      bySub(map[string]string{"install": Install, "upgrade": Install}, ""),
	"conan":      bySub(map[string]string{"install": Install, "create": Build, "build": Build}, ""),
	"pod":        bySub(map[string]string{"install": Install, "update": Install}, ""),
	"rustup":     bySub(map[string]string{"update": Install, "install": Install, "toolchain": Install, "component": Install, "target": Install}, ""),

	// browsers
	"playwright":           bySub(map[string]string{"test": Browser, "codegen": Browser, "open": Browser, "install": Install}, ""),
	"cypress":              bySub(map[string]string{"run": Browser, "open": Browser, "install": Install}, ""),
	"puppeteer":            bySub(map[string]string{"browsers": Install}, Browser),
	"wdio":                 always(Browser),
	"testcafe":             always(Browser),
	"nightwatch":           always(Browser),
	"protractor":           always(Browser),
	"lighthouse":           always(Browser),
	"lhci":                 bySub(map[string]string{"autorun": Browser, "collect": Browser}, ""),
	"pa11y":                always(Browser),
	"chrome":               browserBinary,
	"chromium":             browserBinary,
	"chromium-browser":     browserBinary,
	"google-chrome":        browserBinary,
	"google-chrome-stable": browserBinary,
	"msedge":               browserBinary,
	"firefox": func(a []string) string {
		return pick(hasAny(a, "--headless", "-headless", "--marionette"), Browser, "")
	},

	// containers
	"docker":         dockerRule,
	"podman":         dockerRule,
	"nerdctl":        dockerRule,
	"docker-compose": composeRule,
	"podman-compose": composeRule,
	"buildah":        bySub(map[string]string{"bud": Container, "build": Container}, ""),
	"skaffold":       bySub(map[string]string{"build": Container, "dev": Container, "run": Container}, ""),
	"packer":         bySub(map[string]string{"build": Container}, ""),
	"minikube":       bySub(map[string]string{"start": Container}, ""),
	"kind": func(a []string) string {
		w := lower(words(a))
		return pick(len(w) >= 2 && w[0] == "create" && w[1] == "cluster", Container, "")
	},
	"tilt": bySub(map[string]string{"up": Container, "ci": Container}, ""),

	// servers
	"uvicorn":      always(Server),
	"gunicorn":     always(Server),
	"hypercorn":    always(Server),
	"daphne":       always(Server),
	"granian":      always(Server),
	"flask":        bySub(pyServe, ""),
	"fastapi":      bySub(map[string]string{"dev": Server, "run": Server}, ""),
	"django-admin": bySub(map[string]string{"runserver": Server, "test": Test}, ""),
	"rails":        bySub(map[string]string{"server": Server, "s": Server, "test": Test, "t": Test, "assets:precompile": Build}, ""),
	"puma":         always(Server),
	"nodemon":      always(Server),
	"ts-node-dev":  always(Server),
	"http-server":  always(Server),
	"live-server":  always(Server),
	"browser-sync": bySub(map[string]string{"start": Server}, ""),
	"json-server":  always(Server),
	"wrangler":     bySub(map[string]string{"dev": Server}, ""),
	"netlify":      bySub(map[string]string{"dev": Server, "build": Build}, ""),
	"vercel":       bySub(map[string]string{"dev": Server, "build": Build}, ""),
	"streamlit":    bySub(map[string]string{"run": Server}, ""),
	"jupyter":      bySub(map[string]string{"lab": Server, "notebook": Server, "server": Server}, ""),
	"jupyter-lab":  always(Server),
	"hugo":         bySub(map[string]string{"server": Server, "serve": Server}, ""),
	"air":          always(Server),
	"php":          func(a []string) string { return phpRule(a) },
}

func pick(cond bool, a, b string) string {
	if cond {
		return a
	}
	return b
}

func lower(ws []string) []string {
	out := make([]string, len(ws))
	for i, w := range ws {
		out[i] = strings.ToLower(w)
	}
	return out
}

func cargoRule(args []string) string {
	ws := lower(words(args, "--manifest-path", "-p", "--package", "--target", "--features", "-j", "--jobs", "--profile", "--color", "-Z", "--config"))
	for len(ws) > 0 && strings.HasPrefix(ws[0], "+") {
		ws = ws[1:]
	}
	if len(ws) == 0 {
		return ""
	}
	switch ws[0] {
	case "test", "t", "nextest", "bench", "miri", "tarpaulin", "llvm-cov":
		return Test
	case "build", "b", "run", "r", "install", "doc", "d", "rustc", "rustdoc", "tauri", "leptos", "xtask", "zigbuild", "ndk":
		return Build
	case "check", "c", "clippy", "udeps", "audit", "deny":
		return Check
	case "fetch", "update", "vendor":
		return Install
	case "watch":
		return Server
	case "make":
		return targets(ws[1:])
	}
	return ""
}

func mvnRule(args []string) string {
	ws := lower(words(args, "-f", "--file", "-pl", "--projects", "-P", "--activate-profiles", "-s", "--settings", "-T", "--threads"))
	best := ""
	for _, w := range ws {
		switch {
		case w == "test" || w == "verify" || w == "integration-test" || strings.HasPrefix(w, "surefire:") || strings.HasPrefix(w, "failsafe:"):
			if best == "" {
				best = Test
			}
		case w == "compile" || w == "package" || w == "install" || w == "deploy" || w == "site" || w == "test-compile":
			best = Build
		case strings.HasPrefix(w, "dependency:"):
			if best == "" {
				best = Install
			}
		case strings.HasSuffix(w, ":run"):
			if best == "" {
				best = Server
			}
		}
	}
	return best
}

func zigRule(args []string) string {
	ws := lower(words(args))
	if len(ws) == 0 {
		return ""
	}
	switch ws[0] {
	case "test":
		return Test
	case "build":
		if len(ws) > 1 && ws[1] == "test" {
			return Test
		}
		return Build
	case "build-exe", "build-lib", "build-obj":
		return Build
	}
	return ""
}

func flutterRule(args []string) string {
	ws := lower(words(args))
	if len(ws) == 0 {
		return ""
	}
	switch ws[0] {
	case "build":
		return Build
	case "test", "drive":
		return Test
	case "run":
		return Server
	case "analyze":
		return Check
	case "pub":
		if len(ws) > 1 && (ws[1] == "get" || ws[1] == "upgrade") {
			return Install
		}
	}
	return ""
}

func bazelRule(args []string) string {
	switch first(args, "--output_base", "--bazelrc", "--output_user_root") {
	case "test", "coverage":
		return Test
	case "build", "run", "package", "install":
		return Build
	case "lint", "check", "typecheck":
		return Check
	}
	return ""
}

func webpackRule(args []string) string {
	s := first(args, "-c", "--config", "--mode", "--env", "-o", "--output-path", "--entry")
	switch {
	case s == "serve" || s == "s" || s == "server" || s == "watch" || s == "w" || hasAny(args, "--watch", "-w"):
		return Server
	case s == "info" || s == "configtest" || s == "init" || s == "t" || s == "i":
		return ""
	}
	return Build
}

func uvRule(args []string) string {
	ws := lower(words(args, "--python", "-p", "--directory", "--project", "--index-url", "--extra-index-url"))
	if len(ws) == 0 {
		return ""
	}
	switch ws[0] {
	case "sync", "lock", "add", "remove":
		return Install
	case "build":
		return Build
	case "pip":
		if len(ws) > 1 && (ws[1] == "install" || ws[1] == "sync" || ws[1] == "compile") {
			return Install
		}
	case "tool", "python":
		if len(ws) > 1 && (ws[1] == "install" || ws[1] == "upgrade") {
			return Install
		}
	}
	return ""
}

func condaRule(args []string) string {
	ws := lower(words(args, "-n", "--name", "-p", "--prefix", "-c", "--channel", "-f", "--file"))
	if len(ws) == 0 {
		return ""
	}
	switch ws[0] {
	case "install", "create", "update", "upgrade":
		return Install
	case "env":
		if len(ws) > 1 && (ws[1] == "create" || ws[1] == "update") {
			return Install
		}
	}
	return ""
}

func phpRule(args []string) string {
	if hasAny(args, "-s") {
		return Server
	}
	ws := lower(words(args))
	if len(ws) >= 2 && cmdline.Base(ws[0]) == "artisan" {
		switch ws[1] {
		case "serve":
			return Server
		case "test":
			return Test
		}
	}
	return ""
}

var reEngine = regexp.MustCompile(`(?i)^(unrealbuildtool|ubt|runuat|runubt|automationtool|buildcookrun|unrealeditor(-cmd)?|ue[45]editor(-cmd)?|unrealpak|unrealheadertool|unreallightmass|shadercompileworker|buildgraph)$`)

// isEngine recognises game-engine builds: Unreal's build tools and scripts,
// and Unity in batch mode.
func isEngine(base string, argv []string) bool {
	if reEngine.MatchString(base) {
		return !isInfo(argv[1:])
	}
	if base == "unity" || base == "unity-editor" || base == "unity.x86_64" {
		return hasAny(argv[1:], "-batchmode", "-executemethod", "-buildtarget", "-runtests")
	}
	if base == "build" || base == "rebuild" || base == "generateprojectfiles" {
		p := strings.ToLower(strings.ReplaceAll(argv[0], `\`, "/"))
		return strings.Contains(p, "engine/build/batchfiles")
	}
	return false
}
