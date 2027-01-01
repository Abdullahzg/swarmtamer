package cli

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Abdullahzg/swarmtamer/internal/brand"
	"github.com/Abdullahzg/swarmtamer/internal/config"
	"github.com/Abdullahzg/swarmtamer/internal/ipc"
	"github.com/Abdullahzg/swarmtamer/internal/setup"
)

// otherTools gives the sandbox two other agent tools: Codex CLI, which has
// no rules file yet, and Gemini CLI, which has one of the user's own.
func otherTools(t *testing.T, s *sandbox) (codexFile, geminiFile string) {
	t.Helper()
	for _, v := range []string{"CODEX_HOME", "GEMINI_CLI_HOME", "COPILOT_HOME", "QWEN_HOME", "PI_CODING_AGENT_DIR"} {
		t.Setenv(v, "")
	}
	codexFile = filepath.Join(s.home, ".codex", "AGENTS.md")
	geminiFile = filepath.Join(s.home, ".gemini", "GEMINI.md")
	for _, f := range []string{codexFile, geminiFile} {
		if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(geminiFile, []byte(myRules), 0o644); err != nil {
		t.Fatal(err)
	}
	return codexFile, geminiFile
}

const myRules = "# My rules\n\nAlways write tests.\n"

func everyOpts() setup.HookOptions {
	o := hookOpts()
	o.EveryChat = true
	return o
}

// "In every chat" is an option: off unless asked for, kept by a later setup
// that does not mention it, taken out again on request, and all of it undone
// by uninstall, byte for byte.
func TestEveryChatIsPutInOnRequestKeptAndTakenOutAgain(t *testing.T) {
	s := newSandbox(t)
	s.write(mySettings)
	codexFile, geminiFile := otherTools(t, s)
	is := func(when string, every bool) {
		t.Helper()
		o := hookOpts()
		if every {
			o = everyOpts()
		}
		if got := []byte(s.read(s.settings)); !setup.Installed(got, o) || setup.HasEveryChat(got) != every {
			t.Errorf("%s: the Claude Code hooks are not as wanted (every chat %v):\n%s", when, every, got)
		}
		if got := s.read(geminiFile); setup.HasRules([]byte(got)) != every || !strings.HasPrefix(got, myRules) {
			t.Errorf("%s: the rules file that was there:\n%s", when, got)
		}
		if _, err := os.Stat(codexFile); (err == nil) != every {
			t.Errorf("%s: the rules file that was not there: %v", when, err)
		}
	}

	// Without the option nothing is told to any chat, and nothing is asked.
	code, out, errOut := s.run("", "setup", "--yes", "--exe", fakeExe)
	if code != 0 || errOut != "" || strings.Contains(out, "Put it in every chat?") || !strings.Contains(out, "setup --every-chat") {
		t.Fatalf("plain setup: exit %d, stderr %q\n%s", code, errOut, out)
	}
	is("plain setup", false)
	if s.read(geminiFile) != myRules {
		t.Error("plain setup touched a rules file")
	}

	// With it: one more hook, and the note in both rules files.
	code, out, errOut = s.run("", "setup", "--yes", "--every-chat", "--exe", fakeExe)
	if code != 0 || errOut != "" {
		t.Fatalf("setup --every-chat: exit %d, stderr %q\n%s", code, errOut, out)
	}
	is("setup --every-chat", true)
	for _, want := range []string{codexFile, geminiFile, "new file for Codex CLI with the note for every chat", "Gemini CLI, the note for every chat",
		`"args": ["hook", "every-chat"]`, "In every chat:", "setup --no-every-chat", "Use " + brand.Name + " for this?"} {
		if !strings.Contains(out, want) {
			t.Errorf("setup --every-chat does not say %q:\n%s", want, out)
		}
	}

	// A later setup that says nothing about it keeps it, and has nothing to do.
	before := s.read(s.settings)
	code, out, _ = s.run("", "setup", "--exe", fakeExe)
	if code != 0 || strings.Contains(out, "[y/N]") || !strings.Contains(out, "already has the hooks") || !strings.Contains(out, "already has the note for every chat") {
		t.Errorf("a later plain setup:\n%s", out)
	}
	if s.read(s.settings) != before {
		t.Error("a later plain setup rewrote the settings")
	}
	is("a later plain setup", true)

	// Out again.
	code, out, errOut = s.run("", "setup", "--yes", "--no-every-chat", "--exe", fakeExe)
	if code != 0 || errOut != "" || !strings.Contains(out, "the note for every chat is taken out") {
		t.Fatalf("setup --no-every-chat: exit %d, stderr %q\n%s", code, errOut, out)
	}
	is("setup --no-every-chat", false)
	if s.read(geminiFile) != myRules {
		t.Errorf("the rules file did not come back byte for byte:\n%q", s.read(geminiFile))
	}
	if got := ls(t, filepath.Dir(geminiFile)); len(got) != 1 {
		t.Errorf("backups left next to the rules file: %v", got)
	}

	// In again, then uninstall: every file as it was before the first setup.
	if code, out, _ = s.run("", "setup", "--yes", "--every-chat", "--exe", fakeExe); code != 0 {
		t.Fatalf("setup --every-chat again:\n%s", out)
	}
	is("setup --every-chat again", true)
	code, out, errOut = s.run("", "uninstall", "--yes")
	if code != 0 || errOut != "" {
		t.Fatalf("uninstall: exit %d, stderr %q\n%s", code, errOut, out)
	}
	if s.read(s.settings) != mySettings || s.read(geminiFile) != myRules {
		t.Errorf("uninstall did not give the originals back:\n%s\n%s", s.read(s.settings), s.read(geminiFile))
	}
	if _, err := os.Stat(codexFile); !os.IsNotExist(err) {
		t.Error("uninstall left the rules file setup had created")
	}
	for _, d := range []string{s.claude, filepath.Dir(geminiFile), filepath.Dir(codexFile)} {
		if got := ls(t, d); len(got) > 1 {
			t.Errorf("uninstall left files in %s: %v", d, got)
		}
	}

	if code, _, errOut = s.run("", "setup", "--every-chat", "--no-every-chat"); code != 2 || errOut == "" {
		t.Errorf("both switches at once: exit %d, stderr %q", code, errOut)
	}
}

// At a terminal the first question is "apply these changes?", as it always
// was; the every-chat question comes after it, and only a clear yes turns it
// on.
func TestSetupAsksAboutEveryChatAfterTheRest(t *testing.T) {
	for name, tc := range map[string]struct {
		input string
		every bool
	}{
		"yes to both":     {"y\ny\n", true},
		"yes, then no":    {"y\nn\n", false},
		"yes, then enter": {"y\n\n", false},
		"only one answer": {"y\n", false},
	} {
		s := newSandbox(t)
		s.write(mySettings)
		codexFile, _ := otherTools(t, s)
		code, out, errOut := s.run(tc.input, "setup", "--exe", fakeExe)
		if code != 0 || errOut != "" {
			t.Fatalf("%s: exit %d, stderr %q\n%s", name, code, errOut, out)
		}
		apply, ask := strings.Index(out, "Apply these changes? [y/N]"), strings.Index(out, "Put it in every chat? [y/N]")
		if apply < 0 || ask < apply {
			t.Errorf("%s: the two questions are not asked in order:\n%s", name, out)
		}
		o := hookOpts()
		if tc.every {
			o = everyOpts()
		}
		if !setup.Installed([]byte(s.read(s.settings)), o) {
			t.Errorf("%s: the hooks are not as answered:\n%s", name, s.read(s.settings))
		}
		if _, err := os.Stat(codexFile); (err == nil) != tc.every {
			t.Errorf("%s: the other tool's rules file: %v", name, err)
		}
		if tc.every != strings.Contains(out, "In every chat:") {
			t.Errorf("%s: what setup says at the end does not match:\n%s", name, out)
		}
		// Whatever was answered, uninstall gives everything back.
		if code, out, _ = s.run("", "uninstall", "--yes"); code != 0 || s.read(s.settings) != mySettings {
			t.Errorf("%s: uninstall:\n%s", name, out)
		}
		if _, err := os.Stat(codexFile); !os.IsNotExist(err) {
			t.Errorf("%s: uninstall left the other tool's rules file", name)
		}
	}

	// "No" to the changes asks nothing more.
	s := newSandbox(t)
	s.write(mySettings)
	otherTools(t, s)
	if _, out, _ := s.run("n\ny\n", "setup", "--exe", fakeExe); strings.Contains(out, "Put it in every chat?") || s.read(s.settings) != mySettings {
		t.Errorf("after a no:\n%s", out)
	}
	// A setup of one project leaves the other tools' files alone.
	proj := filepath.Join(s.home, "proj")
	if code, out, _ := s.run("", "setup", "--yes", "--every-chat", "--project", proj, "--exe", fakeExe); code != 0 {
		t.Fatalf("setup --project:\n%s", out)
	}
	if b, _ := os.ReadFile(filepath.Join(proj, ".claude", "settings.local.json")); !setup.HasEveryChat(b) {
		t.Error("setup --project --every-chat did not add the hook to the project")
	}
	if _, err := os.Stat(filepath.Join(s.home, ".codex", "AGENTS.md")); !os.IsNotExist(err) {
		t.Error("setup --project wrote another tool's user-level rules file")
	}
}

// An install from before 0.1.2 on Windows kept its files under AppData. They
// move as one: either all of them arrive in the new folder, or the old
// folders stay as they were.
func TestTheFilesOfAnOlderInstallMoveAsOne(t *testing.T) {
	root := t.TempDir()
	old := config.Paths{State: filepath.Join(root, "Local", brand.Name), Config: filepath.Join(root, "Roaming", brand.Name, "config.toml")}
	now := config.Paths{State: filepath.Join(root, "home", "."+brand.Name)}
	now.Config = filepath.Join(now.State, "config.toml")
	files := map[string]string{
		filepath.Join(old.State, setup.ManifestName): `{"version":1,"files":[]}`,
		filepath.Join(old.State, "estimates.json"):   `{"v":1}`,
		filepath.Join(old.State, "events.jsonl"):     "{}\n",
		filepath.Join(old.State, "endpoint.json"):    `{"pid":1}`,
		filepath.Join(old.State, "daemon.lock"):      "",
		filepath.Join(old.State, "not-ours.txt"):     "keep me",
		old.Config:                                   "mode = \"background\"\n",
	}
	fill := func() {
		for p, content := range files {
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	fill()
	if err := os.MkdirAll(filepath.Dir(now.State), 0o755); err != nil {
		t.Fatal(err)
	}

	// A file of the same name is in the way in the new folder: nothing moves,
	// nothing is lost, nothing is overwritten.
	theirs := filepath.Join(now.State, "events.jsonl")
	if err := os.MkdirAll(filepath.Join(now.State, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(theirs, []byte("newer\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := moveOlder(old, now); err == nil {
		t.Fatal("moved over a file that was already there")
	}
	for p, content := range files {
		if b, err := os.ReadFile(p); err != nil || string(b) != content {
			t.Errorf("after a move that failed, %s is not as it was: %v", p, err)
		}
	}
	if got := ls(t, now.State); strings.Join(got, " ") != "bin events.jsonl" {
		t.Errorf("a move that failed left files in the new folder: %v", got)
	}
	if b, _ := os.ReadFile(theirs); string(b) != "newer\n" {
		t.Errorf("a move that failed changed the file that was in its way: %q", b)
	}
	if _, err := os.Stat(now.State + ".moving"); !os.IsNotExist(err) {
		t.Error("a move that failed left its working folder behind")
	}
	if err := os.Remove(theirs); err != nil {
		t.Fatal(err)
	}

	// The installer has put the program into the new folder already (bin):
	// the files go in beside it.
	if err := moveOlder(old, now); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(now.State + ".moving"); !os.IsNotExist(err) {
		t.Error("the move left its working folder behind")
	}
	got := ls(t, now.State)
	want := []string{"bin", "config.toml", "estimates.json", "events.jsonl", setup.ManifestName}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("in the new folder: %v, want %v (what only a running governor needs stays behind)", got, want)
	}
	if b, _ := os.ReadFile(now.Config); string(b) != files[old.Config] {
		t.Errorf("the settings did not arrive: %q", b)
	}
	if got := ls(t, old.State); len(got) != 1 || got[0] != "not-ours.txt" {
		t.Errorf("the old folder should keep only what is not ours, has %v", got)
	}
	if _, err := os.Stat(filepath.Dir(old.Config)); !os.IsNotExist(err) {
		t.Errorf("the old settings folder is still there: %v", ls(t, filepath.Dir(old.Config)))
	}
}

// Where the new folder is not there yet (the program was installed somewhere
// else), it appears in one step with everything in it.
func TestTheFilesOfAnOlderInstallMoveToAFolderThatIsNotThereYet(t *testing.T) {
	root := t.TempDir()
	old := config.Paths{State: filepath.Join(root, "Local", brand.Name), Config: filepath.Join(root, "Roaming", brand.Name, "config.toml")}
	now := config.Paths{State: filepath.Join(root, "home", "."+brand.Name)}
	now.Config = filepath.Join(now.State, "config.toml")
	for p, content := range map[string]string{
		filepath.Join(old.State, setup.ManifestName): `{"version":1,"files":[]}`,
		filepath.Join(old.State, "endpoint.json"):    `{"pid":1}`,
		old.Config: "slots = 2\n",
	} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Dir(now.State), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := moveOlder(old, now); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(ls(t, now.State), " "); got != "config.toml "+setup.ManifestName {
		t.Errorf("in the new folder: %s", got)
	}
	if b, _ := os.ReadFile(now.Config); string(b) != "slots = 2\n" {
		t.Errorf("the settings did not arrive: %q", b)
	}
	for _, d := range []string{old.State, filepath.Dir(old.Config), now.State + ".moving"} {
		if _, err := os.Stat(d); !os.IsNotExist(err) {
			t.Errorf("%s is still there", d)
		}
	}
}

// chatGovernor stands in for the governor: it answers /v1/chat with what
// answer returns for each request.
func chatGovernor(t *testing.T, answer func(q ipc.ChatReq, n int) ipc.ChatResp) (reqs func() []ipc.ChatReq) {
	t.Helper()
	p := config.Locate()
	if err := p.EnsureState(); err != nil {
		t.Fatal(err)
	}
	l, ep, err := ipc.Listen(p)
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var got []ipc.ChatReq
	srv := ipc.NewServer(l, ep)
	srv.Handle("/v1/ping", func(r *ipc.Req) { r.Send(ipc.Pong{Version: ipc.Version(), PID: os.Getpid()}) })
	srv.Handle("/v1/chat", func(r *ipc.Req) {
		var q ipc.ChatReq
		if r.Decode(&q) != nil {
			r.Fail("bad request")
			return
		}
		mu.Lock()
		got = append(got, q)
		n := len(got)
		mu.Unlock()
		r.Send(answer(q, n))
	})
	if err := ipc.WriteEndpoint(p, ep); err != nil {
		t.Fatal(err)
	}
	go srv.Serve()
	t.Cleanup(func() {
		srv.Close(time.Second)
		os.Remove(p.File(ipc.EndpointFile))
	})
	return func() []ipc.ChatReq {
		mu.Lock()
		defer mu.Unlock()
		return append([]ipc.ChatReq(nil), got...)
	}
}

// `chat off` and `chat on` are what an agent runs after its user answered
// "use swarmtamer for this?". The command says who it is (itself and the
// programs above it), waits for a governor that has not seen the agent yet,
// and says plainly how the chat stands.
func TestChatSwitchesTheChatItIsRunIn(t *testing.T) {
	s := newSandbox(t)
	off := false
	reqs := chatGovernor(t, func(q ipc.ChatReq, n int) ipc.ChatResp {
		if n == 1 {
			return ipc.ChatResp{} // the governor has not seen the agent yet
		}
		switch q.Set {
		case "off":
			off = true
		case "on":
			off = false
		}
		return ipc.ChatResp{Found: true, Agent: 3, Name: "claude-code", Off: off}
	})
	code, out, errOut := s.run("", "chat", "off")
	if code != 0 || errOut != "" || !strings.Contains(out, "is off for this chat (agent #3, claude-code)") || !strings.Contains(out, brand.Name+" chat on") {
		t.Fatalf("chat off: exit %d, stderr %q\n%s", code, errOut, out)
	}
	got := reqs()
	if len(got) != 2 || got[1].Set != "off" || got[1].PID != uint32(os.Getpid()) || len(got[1].Ancestors) == 0 {
		t.Fatalf("what the governor was asked: %+v", got)
	}
	if code, out, _ = s.run("", "chat"); code != 0 || !strings.Contains(out, "is off for this chat") {
		t.Errorf("chat, asking only: exit %d\n%s", code, out)
	}
	if last := reqs(); last[len(last)-1].Set != "" {
		t.Errorf("asking only changed something: %+v", last[len(last)-1])
	}
	if code, out, _ = s.run("", "chat", "on"); code != 0 || !strings.Contains(out, "is on for this chat (agent #3, claude-code)") {
		t.Errorf("chat on: exit %d\n%s", code, out)
	}
	if code, _, errOut = s.run("", "chat", "sideways"); code != 2 || !strings.Contains(errOut, "off or on") {
		t.Errorf("a wrong word: exit %d, stderr %q", code, errOut)
	}
	// The kill switch: nothing is governed, so there is nothing to switch.
	t.Setenv(brand.Env("DISABLE"), "1")
	n := len(reqs())
	if code, out, _ = s.run("", "chat", "off"); code != 0 || !strings.Contains(out, "nothing is being governed") || len(reqs()) != n {
		t.Errorf("with the kill switch on: exit %d\n%s", code, out)
	}
}

// Run from a plain terminal there is no agent around the command, and it
// says so instead of pretending.
func TestChatOutsideAnAgentSaysSo(t *testing.T) {
	s := newSandbox(t)
	old := chatWait
	chatWait = 400 * time.Millisecond
	t.Cleanup(func() { chatWait = old })
	chatGovernor(t, func(ipc.ChatReq, int) ipc.ChatResp { return ipc.ChatResp{} })
	code, out, _ := s.run("", "chat", "off")
	if code != 1 || !strings.Contains(out, "No agent was found around this command") || !strings.Contains(out, brand.Name+" chat off") {
		t.Errorf("exit %d\n%s", code, out)
	}
}
