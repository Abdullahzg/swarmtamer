<p align="center">
  <img src="docs/banner.svg" alt="swarmtamer: run more AI coding agents on one PC without freezing it" width="100%">
</p>

<p align="center">
  <a href="https://github.com/Abdullahzg/swarmtamer/actions/workflows/ci.yml"><img src="https://github.com/Abdullahzg/swarmtamer/actions/workflows/ci.yml/badge.svg" alt="CI"></a>
  <a href="https://github.com/Abdullahzg/swarmtamer/releases/latest"><img src="https://img.shields.io/github/v/release/Abdullahzg/swarmtamer?label=release" alt="Latest release"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-blue" alt="MIT license"></a>
  <img src="https://img.shields.io/github/go-mod/go-version/Abdullahzg/swarmtamer" alt="Go version">
  <img src="https://img.shields.io/badge/runs%20on-Windows%20%7C%20Linux-informational" alt="Runs on Windows and Linux">
  <img src="https://img.shields.io/badge/telemetry-none-brightgreen" alt="No telemetry">
  <a href="https://github.com/Abdullahzg/swarmtamer/stargazers"><img src="https://img.shields.io/github/stars/Abdullahzg/swarmtamer" alt="GitHub stars"></a>
</p>

<p align="center">
  <a href="#install">Install</a> ·
  <a href="#quick-start">Quick start</a> ·
  <a href="#how-to-use-it">How to use it</a> ·
  <a href="#how-it-connects-to-your-agents">Your agents</a> ·
  <a href="#a-real-swarm">A real swarm</a> ·
  <a href="#benchmark">Benchmark</a> ·
  <a href="#next-to-two-other-tools">Compared</a> ·
  <a href="#how-it-works">How it works</a> ·
  <a href="#faq">FAQ</a>
</p>

**swarmtamer** is a small background governor for swarms of AI coding agents. **Swarm without filling up your RAM:** your agents keep working side by side, and swarmtamer shows what each of them is doing and using, runs their heavy commands (builds, tests, installs, browsers) at the same time as far as memory allows, makes the rest wait their turn, and keeps memory out of the red. It works with Claude Code by itself, and with any other agent tool through one wrapper command.

<p align="center">
  <img src="docs/social/terminal.png" alt="A screenshot of swarmtamer in Windows Terminal while real Claude Code agents work at the same time: above, the governor's start banner; below, the main view with every agent, the folder it works in, its state, its memory, its share of the processor and what it is doing right now" width="100%">
</p>

*A real screenshot of Windows Terminal, nothing drawn or edited: real Claude Code agents at work at the same time on one laptop. Above, the governor starting. Below, `swarmtamer top`: every agent, the folder it works in, what it is doing right now, its memory and its share of the processor. At this moment 6 agents are at work with 4 subagents, 6 of their test runs are going side by side, nothing is waiting, and memory is GREEN. Three of the agents share one project (`~/code/shop`), one has a project of its own, and two have handed their work to subagents. [What this run was, in numbers](#a-real-swarm).*

<!-- generated:headline:begin -->
**747% more work finished on the same memory.** With 12 pretend agents in a 3.25 GB box, 144 of 144 heavy jobs finished with the governor and 17 of 144 without it; the other 127 crashed (88%). Without the governor 3 agents are the most that finish every job; with it, 12 do. At 3 agents, where nothing crashes either way, the governed run took 54 s against 34 s. Simulated agents in a memory cage, on one machine: [every number](#benchmark).
<!-- generated:headline:end -->

<!-- generated:numbers:begin -->
| | No governor | With swarmtamer | Difference |
|---|---:|---:|---:|
| **12 agents:** heavy jobs finished | 17 of 144 (12%) | 144 of 144 (100%) | **747% more** |
| **12 agents:** heavy jobs crashed | 127 of 144 (88%) | 0 of 144 (0%) | **100% fewer** |
| **12 agents:** runs in which every job finished | 0 of 3 | 3 of 3 | |
| Most agents that finish every job, same memory | 3 | 12 | **300% more** |
| **Every size, 2 to 16 agents (42 runs):** heavy jobs finished | 176 of 612 (29%) | 576 of 612 (94%) | **227% more** |
| **Every size:** heavy jobs crashed | 436 of 612 (71%) | 36 of 612 (6%) | **92% fewer** |
| The price, 12 agents: time for the whole run | 30 s | 331 s | slower: jobs wait their turn instead of crashing |
| The price, 12 agents: longest any job waited | 0 s | 78 s | |
| What the governor itself uses | | 1.8% of one CPU core, at most 11 MB | |

Simulated agents in a memory cage, on one machine. Every figure is worked out from [`bench/results.csv`](bench/results.csv); the sizes one by one are [further down](#every-size-in-percentages).
<!-- generated:numbers:end -->

<!-- generated:chart:begin -->
![Share of heavy jobs that finished, with and without the governor, by number of agents](bench/chart.svg)
<!-- generated:chart:end -->

> **Status: early.** Built and tested on Windows 11 and on Linux (Ubuntu under WSL2, with systemd). **macOS does not work yet:** the build runs, but most of its real-process tests fail there. See [Honest limits](#honest-limits-and-roadmap).

## Why

Agent tools make it easy to start ten agents at once. Each of them starts builds, test runners, dev servers and browsers, and none of them knows the others exist. Memory runs out, the machine starts swapping, your windows freeze, and jobs are killed half way through.

swarmtamer is the one program on the machine that sees all of them. It does not make any single job faster. It keeps every job alive: a heavy command starts when there is memory for it and waits when there is not, so a swarm that would have crashed finishes instead.

## What runs side by side, and what takes turns

A swarm is only worth having if the agents really work at the same time. swarmtamer does not make agents take turns. It makes their heaviest commands take turns, and only while memory is short.

| | Side by side | Takes turns |
|---|---|---|
| Agents thinking, reading and editing files | always | never |
| Several agents on the same job: one project, a part for each | always | never |
| Agents on different jobs in different folders | always | never |
| An agent's own subagents | always; starting new ones is refused only while memory is critically low | never |
| Light commands: `git status`, a search, a small script | always | never |
| Heavy commands: builds, test suites, installs, browsers, containers | as many as fit in memory | the rest wait in line, first come first served, with a turn for each agent |

The view says which is which. An agent is `working` while it is in the middle of a turn, and the last column says what it does: `thinking`, the command it runs, or how many subagents are at work for it. `waiting slot` means its heavy command is in the line. `idle` means it waits for you. `frozen` means the governor paused its heavy job because memory was nearly gone; the job continues by itself.

## Install

**The easy way: paste this into the agent you already use.** It installs swarmtamer, connects it, and teaches the agent to use it. It works in any agent that can run commands, and the agent shows you each change before it makes it.

<!-- generated:agent-prompt:begin -->
```text
Set up swarmtamer on this computer, then keep to its rules from now on. swarmtamer is a small local
program that lets several AI agents share one machine without freezing it.
Its page: https://github.com/Abdullahzg/swarmtamer

1. Run `swarmtamer version`. If the command is not found, install it. Show me the command first.
   Windows (PowerShell):  irm https://raw.githubusercontent.com/Abdullahzg/swarmtamer/main/install.ps1 | iex
   Linux or macOS:        curl -fsSL https://raw.githubusercontent.com/Abdullahzg/swarmtamer/main/install.sh | sh
   If the command is still not found afterwards, use the full path the installer printed.
2. Run `swarmtamer setup --dry-run` and show me what it would change. Only when I say yes, run
   `swarmtamer setup --yes`.
3. Ask me whether I want swarmtamer in every chat: you would then ask me "Use swarmtamer for this?"
   before you start a swarm. If I say yes, run `swarmtamer setup --yes --every-chat`.
4. Put the section below into the rules file you read at the start of every session (AGENTS.md,
   CLAUDE.md, GEMINI.md, or the one your tool uses). Create the file if there is none. If the
   section is already there, leave it as it is.
5. Keep to that section yourself, starting now.
6. Run `swarmtamer status` and tell me in one line what it says.

## Heavy commands on this machine (swarmtamer)

Several AI agents share this computer. `swarmtamer` keeps it responsive by letting heavy commands take turns.

- Run builds, tests, installs and browsers through the queue: `swarmtamer run -- <command>`.
- Before starting subagents or parallel workers, run `swarmtamer capacity --json` and start at most that many. Check again before each new wave.
- Never start a dev server or a watcher and leave it running. Stop what you started before you finish.
```
<!-- generated:agent-prompt:end -->

In Claude Code, step 2 connects the hooks, and heavy commands queue by themselves from the next session on. In every other tool, the rules section is what makes the agent put its heavy commands in the queue. Either way the governor sees the agent and protects the machine from it. Step 3 is the choice described under [In every chat](#in-every-chat).

**By hand.** Windows (PowerShell):

```powershell
irm https://raw.githubusercontent.com/Abdullahzg/swarmtamer/main/install.ps1 | iex
```

Linux (macOS installs the same way, but [does not work yet](#honest-limits-and-roadmap)):

```sh
curl -fsSL https://raw.githubusercontent.com/Abdullahzg/swarmtamer/main/install.sh | sh
```

With Go:

```sh
go install github.com/Abdullahzg/swarmtamer/cmd/swarmtamer@latest
```

The installer downloads the release for your machine, checks it against the published SHA-256 checksum, puts it in a folder of yours (no administrator rights) and runs `swarmtamer setup`. Setup lists the agent tools it found, shows every change it wants to make, asks before making one, and keeps a backup. Its last question is whether you want swarmtamer [in every chat](#in-every-chat). `swarmtamer uninstall` puts every file back exactly as it was.

On Windows everything goes into one folder in your home directory, `%USERPROFILE%\.swarmtamer`: the program in `bin`, its settings and its history beside it. It is not put under `AppData` on purpose. Windows gives an app from the Microsoft Store (the Claude desktop app is one) a private copy of an `AppData` folder that the app creates, so an agent inside such an app and your terminal would each have had their own swarmtamer.

**Updating.** Run the same install command again. It puts the new program in place of the old one, and a governor of the older version that is still running hands over to the new one by itself. Then run `swarmtamer setup` once more, so that Claude Code also gets the calls a newer version added. On Windows, an install from before 0.1.2 stays in the folder it is in, and that `setup` moves its settings and history from `AppData` to the home directory.

Claude Code users can also add it as a plugin: `/plugin install swarmtamer --marketplace Abdullahzg/swarmtamer` (the plugin needs the program on your PATH, and on Windows it needs Git for Windows; `swarmtamer setup` needs neither).

## Quick start

**1. Look before you connect it to anything.** This starts a small pretend swarm inside a box of at most 1.5 GB, first with no governor and then with it, and prints what happened in each round: how many jobs crashed, how many ran at once, how long the longest wait was. Nothing real is touched, and it refuses to start if the machine has no room to spare.

```sh
swarmtamer demo
```

**2. Connect it to Claude Code.** The installer has already offered this. To do it later, or to see first what would change:

```sh
swarmtamer setup --dry-run   # show the change and stop
swarmtamer setup             # show the change, ask, then make it (a backup is kept)
```

**3. Start your agents the way you always do**, and watch them from another terminal:

```sh
swarmtamer top
```

<!-- generated:view:begin -->
```text
SWARMTAMER   RAM #############--- 81%   free 3.0 GB   commit 62%   YELLOW   heavy 3 running   queued 2
 #  AGENT            WHERE             STATE         PROCS   RAM         CPU  NOW
 1  claude-code      ~/code/shop-api   working          14   2.26 GB     31%  npm test
 2  claude-code      ~/code/shop-web   working          21   2.82 GB     27%  next build
 3  codex            ~/code/billing    working           9   1.70 GB     22%  cargo build
 4  claude-code      ~/code/shop-api   waiting slot      6   0.60 GB      1%  queued #1: pytest
 5  cursor           ~/code/docs-site  waiting slot     11   0.96 GB      1%  queued #2: vite build
 6  claude-code      ~/code/shop-web   working           4   0.44 GB      1%  thinking
 7  claude-code      ~/code/mobile     working           5   0.61 GB      2%  2 subagents at work
 8  claude-code      ~/code/infra      idle              5   0.53 GB      0%  -
 leftovers: 2 processes, 0.71 GB   (swarmtamer reap)
 8 agents: 5 working, 2 waiting slot, 1 idle   2 subagents   room for about 1 more agent
```
<!-- generated:view:end -->

*The main view, `swarmtamer top`. This picture is drawn by the real program from a made-up swarm; the numbers in it are an illustration, not a measurement. The CPU column is each agent's share of the whole machine, the way Task Manager counts it, so all agents together never stand above 100%.*

That is all there is to do. From now on every heavy command of every Claude Code session, and of its subagents, asks the governor before it starts.

## How to use it

### With Claude Code

After `swarmtamer setup` there is nothing to remember. Builds, test suites, installs, browsers and containers go through the queue by themselves; light commands such as `git status` pass straight through. When a command was paused, the agent is told why afterwards, so it does not start the same thing again. Each session shows as `working` from your prompt until its answer, with what it is doing, and its subagents show under it. [What exactly is connected](#how-it-connects-to-your-agents).

```sh
swarmtamer top            # live view of every agent
swarmtamer top --tree     # the same, with each agent's subagents and commands under it
swarmtamer status         # the swarm in one line
swarmtamer log            # what the governor did, and why
```

To connect one project only, and leave your user settings alone: `swarmtamer setup --project <folder>`.

### With any other agent tool

Wrap the heavy command. It waits its turn like every other, whatever started it:

```sh
swarmtamer run -- npm test
swarmtamer run -- cargo build --release
```

So that the views show a tool swarmtamer does not know as one agent, start it through `launch`, or point at one that is already running:

```sh
swarmtamer launch --name mytool -- mytool
swarmtamer adopt mytool --name mytool
```

An agent does the wrapping by itself once it has the rule. The [prompt under Install](#install) puts the rule into the agent's own rules file; the same rule as a skill file is [skills/swarm-safely/SKILL.md](skills/swarm-safely/SKILL.md).

### In every chat

Out of the box swarmtamer works without a word. If you would rather be asked each time, turn this on (setup also offers it as its last question):

```sh
swarmtamer setup --every-chat
```

From then on every new chat is told that swarmtamer is here. When you ask for a swarm, for several agents at once or for work in parallel, your agent first asks you: "Use swarmtamer for this?"

- **Yes.** The agent asks `swarmtamer capacity` how many agents fit right now and starts at most that many at a time. Heavy commands take turns as always.
- **No.** The agent runs `swarmtamer chat off`, and that one chat is left alone for real: nothing it runs is queued, slowed or paused, and its subagents are never held back. Every other chat is governed as before. `top` marks the chat `(off)`, and `swarmtamer chat on` turns it back on. It stays off until that agent is closed.

Where the note comes from: in Claude Code, from one more call at the start of a session. For Codex CLI, Gemini CLI (Antigravity reads the same file), Copilot CLI, Qwen Code, OpenCode, Amp, Kiro and Pi, setup puts a short marked block at the end of the rules file the tool reads in every session, and only where that tool's own folder already exists. Like everything setup does, each change is shown first, backed up, and undone by `swarmtamer uninstall`. To take only the note out again: `swarmtamer setup --no-every-chat`.

### Before you start a swarm

```sh
swarmtamer capacity       # room for about how many more agents, right now
swarmtamer doctor         # where the memory is, what is duplicated, what is left over
```

A lead agent can ask the same question before it fans out: `swarmtamer capacity --json`.

### While it runs

```sh
swarmtamer mode background         # stay out of my way: I am using this machine
swarmtamer mode observe            # watch only, never act
swarmtamer mode balanced           # back to the default
swarmtamer run --now -- npm test   # a person in a hurry jumps the queue
```

### Afterwards

```sh
swarmtamer reap           # list what outlived its agent (dev servers, browsers, workers), ask, end only those
```

### Graphics cards

On a machine with a graphics card, `top` shows each card under the memory line: how full the card's own memory is, how much of it is free, how busy the card is. An agent that uses a card gets two more columns, `GPU MEM` and `GPU`, and the tree view says the same for every command under it. A local model server (llama.cpp, Ollama, LM Studio, KoboldCpp, LocalAI) gets a row of its own, marked `observe-only`: shown, never touched.

```sh
swarmtamer gpu            # every card, and the agents and programs that use them most
```

```text
Graphics cards
  GeForce RTX 3050 Laptop GPU        3.83 GB of 3.87 GB in use (99%)   busy 97%   and 0.10 GB of main memory
  Radeon Graphics                    0.20 GB of 0.48 GB in use (42%)   busy 0%   and 0.09 GB of main memory
  Who uses them
      llama.cpp #4                       3.82 GB   94%
      dwm                                0.19 GB    0%
      explorer                           0.05 GB    0%
      claude-desktop #1                  0.04 GB    0%
      msedge                             0.03 GB    0%
      csrss                              0.02 GB    0%
      ShellExperienceHost                0.01 GB    0%
  Shown, not governed: swarmtamer holds nothing back because of a graphics card.
```

That is what it printed on the laptop it was written on, while a local model was answering on the larger card. `doctor` has the same list, and warns when a card's memory is nearly all in use.

- **Windows:** read from the system's own counters, the ones Task Manager shows. Every maker's card, every process, no extra program, no rights needed. Those counters miss one thing: on an NVIDIA card they do not count compute work (CUDA, which is what a local model or a training run does) as busy time, so the card reads idle while it runs flat out. For an NVIDIA card that is in use, swarmtamer therefore also asks `nvidia-smi`, the program that comes with the driver, and shows the larger figure.
- **Linux:** read by asking `nvidia-smi`, so NVIDIA cards only, and only the cards' totals inside WSL (the driver does not name processes there). Cards of other makers are not read on Linux yet.
- **Only while you look.** The cards are read when a view asks (`top`, `doctor`, `gpu`), never in the background. Where a look means running `nvidia-smi`, an open view gets a new answer every few seconds and not every second. On Windows it is run only for a card that already holds memory (64 MB or more), so a laptop's second card that is asleep is not woken to be asked.
- **Shown, not governed.** swarmtamer queues and pauses by main memory. Nothing is queued, slowed or paused because a card is full or busy.
- **How the numbers count.** `busy` is the card's busiest engine (3D, video, and on an NVIDIA card the time `nvidia-smi` says it was at work), as in Task Manager, so an agent is never shown busier than its card. It is the share of the last moment, so a model that works in bursts jumps between low and high, as it does in Task Manager. Memory is the card's own (dedicated) memory. Windows counts memory that two programs share for both, so the programs can add up to more than the card says is in use.
- `gpu = false` in the settings turns the reading off.

### Settings

Everything works with no settings file. `setup` writes one with every line explained, and each line is optional:

| System | Where it is |
|---|---|
| Windows | `%USERPROFILE%\.swarmtamer\config.toml` (an install from before 0.1.2: `%APPDATA%\swarmtamer\config.toml`, until `swarmtamer setup` has moved it) |
| Linux | `~/.config/swarmtamer/config.toml` |
| macOS | `~/Library/Application Support/swarmtamer/config.toml` |

```toml
mode = "balanced"            # balanced | background | observe
slots = "auto"               # auto: as many heavy jobs at once as fit in memory. A number: never more than that.
kill_on_red = false          # never kill by default
gpu = true                   # show the graphics cards in the views (never governed)

[[agents]]                   # teach it a new agent tool
name = "my-agent"
kind = "cli"                 # cli | desktop | ide | observe
exe = ["myagent", "myagent.exe"]

[[classes]]                  # extend or override the list of heavy commands
name = "build"
match = ["^turbo run build"]
estimate_mb = 2500
```

One thing is set in the environment and not in the file: `SWARMTAMER_BANNER=0` leaves out the name in block letters that `swarmtamer up`, `swarmtamer demo` and the help print at a terminal (`SWARMTAMER_BANNER=1` prints it wherever the output goes).

### Turning it off

```sh
swarmtamer chat off       # leave alone the one chat this is run in (chat on: back again)
swarmtamer mode observe   # keep watching, stop acting
swarmtamer down           # stop the governor
swarmtamer thaw --all     # resume anything that was paused
swarmtamer uninstall      # take it out of your tools again, byte for byte
```

For one shell only, set the environment variable `SWARMTAMER_DISABLE=1`: every part of swarmtamer then does nothing.

## What it does

- **See.** Finds every agent on the machine, whatever tool it is, and shows memory, CPU, state and what it is running right now: `swarmtamer top`, `swarmtamer doctor`, `--json`, a status line for Claude Code, and a local web page you can put on a stream (`swarmtamer overlay`). On a machine with a graphics card it also shows how full and how busy the card is, and which agent, command and program uses it ([Graphics cards](#graphics-cards)).
- **Queue.** Heavy commands (builds, test suites, installs, browsers, containers) start at once while their memory fits and wait in line when it does not. The governor measures every command it lets through, so from the second run of a command it knows its size: as many run side by side as fit in memory with a safety margin left free. In Claude Code this happens by itself through hooks, for the main agent and its subagents. Every other tool can use `swarmtamer run -- <command>`.
- **Govern.** Lowers the priority of the agents' work so your own windows stay responsive. Under real memory pressure it pauses the newest heavy jobs until the pressure has passed, then lets them continue. Nothing stays paused past a time limit. In Claude Code the agent is told afterwards that its command was paused and why, so it does not run it again or pile on more.
- **Clean.** Finds dev servers, browsers and test workers that outlived the agent that started them: `swarmtamer reap` lists them, asks, and ends only the ones it showed you.
- **Advise.** `swarmtamer capacity` says how many more agents the machine can take right now, so a lead agent can size its fan-out.

## How it connects to your agents

You start your agents the way you always do. swarmtamer never sits between you and an agent, and nothing has to be started through it. It learns about the agents in three ways, and the first one needs nothing from you or from the agent.

**1. By looking. Every agent tool.** The governor reads the machine's list of running programs and knows the agent tools by name: Claude Code, Codex, Gemini CLI, Cursor, Windsurf, Aider and the others listed below. Everything an agent starts (shells, builds, test runners, browsers, tool servers) is counted as part of that agent. That is all it needs to show every agent in `top` and `doctor`, to say how many more fit (`capacity`), to find what an agent left behind (`reap`), to lower the priority of agent work and to pause heavy jobs when memory is nearly gone. A tool it does not know by name is added with one command: `swarmtamer launch -- <command>`, `swarmtamer adopt <program>`, or a line in `config.toml`.

**2. Through hooks. Claude Code.** Claude Code can call a program at fixed moments of a session. `swarmtamer setup` adds these calls to Claude Code's settings (it shows the change first and keeps a backup), and `swarmtamer uninstall` takes them out again:

| When Claude Code | swarmtamer |
|---|---|
| starts or ends a session | starts the governor if it is not running, and learns which session belongs to which agent |
| starts a session, and only if you chose [in every chat](#in-every-chat) | tells the chat that swarmtamer is here, so that the agent asks before a swarm whether to use it. The same words every time; nothing is read |
| gets a prompt, and when it has finished its answer | shows the agent as `working` in between, also while it only waits for the model. It reads the session's id and its folder; the prompt and the answer are not read, kept or sent anywhere |
| is about to run a shell command | lets a light command straight through. A heavy one asks the governor, and waits in line if memory is short |
| is about to start a subagent | checks memory first, and refuses only while memory is critically low |
| has run a shell command | gives the slot back, notes how much memory the command really used, and tells the agent if the command had been paused |
| starts or ends a subagent | shows the subagent under its agent, with the command it runs or waits for (`swarmtamer top --tree`) |

This is the same in the terminal, in the Claude desktop app and in the VS Code extension: all three run the same Claude Code with the same settings. The plugin installs the same calls. If you set swarmtamer up with an older version, run `swarmtamer setup` once more after you update, so that the calls for prompts and answers are added too.

**3. By the agent's own rules. Every other agent tool.** For the other tools no hook is written yet, so there the agent itself puts its heavy commands in the queue: it runs them as `swarmtamer run -- <command>`. The [prompt under Install](#install) writes that rule into the file the agent reads at the start of every session (`AGENTS.md`, `GEMINI.md`, or the one your tool uses). A lead agent of any kind can ask `swarmtamer capacity --json` before it starts subagents or workers.

What that comes to:

| | Claude Code | Any other agent tool |
|---|---|---|
| Shown in `top` and `doctor` | by itself | by itself for the tools known by name; `launch` or `adopt` for the rest |
| Priority lowered, heavy jobs paused under memory pressure | by itself | by itself |
| Leftovers found (`reap`), room for more agents (`capacity`) | by itself | by itself |
| Heavy commands wait their turn before they start | by itself, through hooks | when the agent wraps them in `swarmtamer run --`, which the [pasted prompt](#install) tells it to do |
| `working` while the agent thinks, subagents shown under their agent | by itself, through hooks | not yet: such an agent reads `working` while its processes are busy or its command runs |

Checked against the real programs on a Windows 11 machine: **Claude Code** (started from a script with `claude -p`, in the Claude desktop app and in the VS Code extension), the **Claude desktop app**, **VS Code**.

Recognised by name only, not yet checked against a running copy: Codex (CLI and app), Gemini CLI, Cursor (editor and agent), Windsurf, Antigravity, Zed, Kiro, OpenCode, Aider, Goose, Amp, Droid, Copilot CLI, Qwen Code, Pi. `top` marks these as unverified. Local model servers (Ollama, LM Studio, llama.cpp, KoboldCpp, LocalAI) and the WSL virtual machine are shown but never touched.

A tool that is not on the list needs no update of swarmtamer:

- start it with `swarmtamer launch -- <command>`, and it and everything it starts is tracked as one agent, or
- point at one that is already running: `swarmtamer adopt <pid or program name>`, or
- add its program name to `config.toml` so it is found every time.

`--name` gives the agent the name the views show. The queue works with anything: wrap the command in `swarmtamer run --`. `adopt` and `launch` are tested on Windows with stand-in programs, including one started through a `.cmd` file the way package managers install tools; not yet with a real third-party agent tool.

## A real swarm

The screenshot at the top of this page and the one below are of the same run.

<p align="center">
  <img src="docs/social/terminal-tree.png" alt="A screenshot of swarmtamer top --tree in Windows Terminal during the same run: under each agent, its subagents and the commands they run or wait for" width="100%">
</p>

*`swarmtamer top --tree` at the same moment, also a real screenshot: under each agent, its subagents and the commands they run or wait for.*

<!-- generated:real-swarm:begin -->
One real run on one machine (windows, 2027-01-01; 15.3 GB of memory, 6.1 GB of it available at the start). **12 real Claude Code sessions** (model `sonnet`) were started in steps and did their work on this laptop, up to **6 at the same time**; the next one started when one had finished. They ran inside a memory cage of 2.7 GB, with the governor watching them. The limit of 6 came from the test's cage, not from the governor: the cage may be no larger than this laptop's available memory less 3.5 GB, and the test counts every agent with the commands it runs as 350 MB of it and keeps 400 MB free. Everything in the cage together held at most 2.0 GB. Each had a small coding task of its own in one of 7 small Go projects:

- **The same job, shared out:** 6 agents in one project folder, each writing one package of it, up to 3 of them at the same moment.
- **Different jobs:** 4 agents, each alone in a project of its own (code, a document, a picture).
- **Agents with subagents:** 2 lead agents that handed the work to subagents of their own; at most 4 subagents were at work at once.

| What the run's records show | |
|---|---:|
| Agents running at the same moment, at most | 6 |
| Of them at work at the same moment, at most | 6 |
| Heavy commands (`go test`) the agents ran | 37 |
| Heavy commands running side by side, at most | 6 |
| Heavy commands that waited a second or more for their turn | 1 |
| Longest wait of a heavy command | 2 s |
| Memory level | GREEN the whole time |
| Lowest available memory during the run | 4.6 GB |
| Memory of all agents together, at most | 0.9 GB |
| From the first agent's start to the last one's end | 155 s |
| Agents that ended by themselves with their task done | 12 of 12 |
| The work, tested once more after the run | 15 of 15 packages pass |
| What the sessions cost, at API prices | $1.66 |

An agent is at work while it is in the middle of a turn: thinking, editing files or running a command. Only the heavy commands take turns; everything else the agents do runs side by side.

One of the agents had a picture to draw. This is the logo it left, as it left it:

<p align="center">
  <img src="bench/swarm/logo.svg" alt="The logo one of the agents drew for its task" width="128">
</p>

<details>
<summary>Agent by agent</summary>

| # | Agent | Project | Kind of work | Ran for | Turns | Its last words |
|---:|---|---|---|---:|---:|---|
| 1 | shop-cart | shop | one package of a shared project | 56 s | 7 | DONE cart |
| 2 | storefront | storefront | lead, with subagents | 94 s | 2 | DONE storefront |
| 3 | shop-pricing | shop | one package of a shared project | 25 s | 7 | DONE pricing |
| 4 | blog | blog | alone | 61 s | 5 | DONE blog |
| 5 | shop-tax | shop | one package of a shared project | 30 s | 6 | DONE tax |
| 6 | todo-api | todo-api | lead, with subagents | 117 s | 5 | DONE todo-api |
| 7 | shop-shipping | shop | one package of a shared project | 19 s | 5 | DONE shipping |
| 8 | logo | logo | alone | 58 s | 6 | DONE logo |
| 9 | shop-inventory | shop | one package of a shared project | 33 s | 7 | DONE inventory |
| 10 | csv-report | csv-report | alone | 62 s | 6 | DONE csv-report |
| 11 | shop-search | shop | one package of a shared project | 27 s | 6 | DONE search |
| 12 | docs | docs | alone | 44 s | 7 | DONE docs |

</details>

An earlier real run of the same kind is kept as it was in [`bench/swarm/run-1`](bench/swarm/run-1): 12 real Claude Code sessions, 12 of them ended by themselves with their task done, at most 5 at the same moment, 170 s, $1.64.

What was arranged for this run, and how to repeat it: [examples/swarm](examples/swarm/README.md). The record itself is [`bench/swarm/result.json`](bench/swarm/result.json).
<!-- generated:real-swarm:end -->

## Benchmark

<!-- generated:benchmark:begin -->
Simulated agents in a 3.25 GB memory cage (windows): each holds 162 MB while idle and runs 4 heavy jobs of 780 MB for 6 s. The plan is written for a 5.0 GB cage (agents of 250 MB, jobs of 1200 MB); the test machine could spare 3.25 GB, so every size is scaled by the same factor (0.65).

| Agents | Arm | Runs | Jobs finished | Jobs crashed | Runs with no crash | Median time | Longest wait | Most jobs at once | Peak memory |
|---:|---|---:|---:|---:|---:|---:|---:|---:|---:|
| 2 | no governor | 3 | 24 of 24 | 0 | 3 of 3 | 34 s | 0 s | 2 | 1.92 GB |
| 2 | with the governor | 3 | 24 of 24 | 0 | 3 of 3 | 41 s | 7 s | 2 | 1.94 GB |
| 3 | no governor | 3 | 36 of 36 | 0 | 3 of 3 | 34 s | 0 s | 3 | 2.87 GB |
| 3 | with the governor | 3 | 36 of 36 | 0 | 3 of 3 | 54 s | 14 s | 2 | 2.13 GB |
| 4 | no governor | 3 | 34 of 48 | 14 | 0 of 3 | 34 s | 0 s | 4 | 3.25 GB |
| 4 | with the governor | 3 | 48 of 48 | 0 | 3 of 3 | 66 s | 14 s | 3 | 2.32 GB |
| 6 | no governor | 3 | 24 of 72 | 48 | 0 of 3 | 33 s | 0 s | 6 | 3.26 GB |
| 6 | with the governor | 3 | 72 of 72 | 0 | 3 of 3 | 159 s | 35 s | 2 | 2.32 GB |
| 8 | no governor | 3 | 22 of 96 | 74 | 0 of 3 | 34 s | 0 s | 6 | 3.26 GB |
| 8 | with the governor | 3 | 96 of 96 | 0 | 3 of 3 | 217 s | 50 s | 2 | 2.32 GB |
| 12 | no governor | 3 | 17 of 144 | 127 | 0 of 3 | 30 s | 0 s | 6 | 3.26 GB |
| 12 | with the governor | 3 | 144 of 144 | 0 | 3 of 3 | 331 s | 78 s | 2 | 3.05 GB |
| 16 | no governor | 3 | 19 of 192 | 173 | 0 of 3 | 30 s | 0 s | 7 | 3.26 GB |
| 16 | with the governor | 3 | 156 of 192 | 36 | 0 of 3 | 360 s | 86 s | 2 | 3.26 GB |

- No governor: every job finished in every run up to **3 agents**.
- With the governor: every job finished in every run up to **12 agents**.
- At 16 agents the idle agents (16 x 162 MB) and one job (780 MB) are together more than the cage holds, so jobs fail there with or without the governor.
- The price of waiting: at 3 agents, where neither arm lost a job, the governed run took 54 s against 34 s (1.6 times as long).
- The governor itself used 1.8% of one CPU core on average and at most 11 MB of memory.
- 1 run (no governor) did not end by itself and was stopped at the time limit; its row in the CSV says so.

This is a simulation inside a memory cage, not a measurement of real agents: real jobs differ in size and length, and a real machine swaps before it fails.
<!-- generated:benchmark:end -->

### Every size, in percentages

<!-- generated:by-size:begin -->
| Agents | Finished, no governor | Finished, with swarmtamer | Work finished | Crashed, no governor | Crashed, with swarmtamer | Time, no governor | Time, with swarmtamer |
|---:|---:|---:|---:|---:|---:|---:|---:|
| 2 | 24 of 24 (100%) | 24 of 24 (100%) | the same | 0% | 0% | 34 s | 41 s |
| 3 | 36 of 36 (100%) | 36 of 36 (100%) | the same | 0% | 0% | 34 s | 54 s |
| 4 | 34 of 48 (71%) | 48 of 48 (100%) | **41% more** | 29% | 0% | 34 s | 66 s |
| 6 | 24 of 72 (33%) | 72 of 72 (100%) | **200% more** | 67% | 0% | 33 s | 159 s |
| 8 | 22 of 96 (23%) | 96 of 96 (100%) | **336% more** | 77% | 0% | 34 s | 217 s |
| 12 | 17 of 144 (12%) | 144 of 144 (100%) | **747% more** | 88% | 0% | 30 s | 331 s |
| 16 | 19 of 192 (10%) | 156 of 192 (81%) | **721% more** | 90% | 19% | 30 s | 360 s |
| **All** | 176 of 612 (29%) | 576 of 612 (94%) | **227% more** | 71% | 6% | | |

- "Work finished" compares the heavy jobs that finished with the governor against those that finished without it, at the same number of agents and over the same runs. At 12 agents that is 144 against 17: 127 more on top of 17, which is 747% more.
- Every job is the same size, so jobs finished is work finished. A crashed job's work is lost.
- The price is time: the governed run took longer at every size, from 41 s against 34 s at 2 agents to 360 s against 30 s at 16. The runs with no governor are short because nothing waits there: a job runs at once or crashes at once.
<!-- generated:by-size:end -->

### What a single job sees

<!-- generated:job-times:begin -->
| Agents | Jobs that finished with swarmtamer | Typical wait (p50) | Slow case (p95) | Longest wait | A job's own run time, with swarmtamer | A job's own run time, no governor |
|---:|---:|---:|---:|---:|---:|---:|
| 2 | 24 | 0.0 s | 6.6 s | 6.8 s | 7.15 s | 7.13 s |
| 3 | 36 | 4.8 s | 13.5 s | 13.8 s | 7.15 s | 7.13 s |
| 4 | 48 | 6.3 s | 13.8 s | 14.0 s | 7.16 s | 7.13 s |
| 6 | 72 | 34.4 s | 35.3 s | 35.3 s | 7.15 s | 7.13 s |
| 8 | 96 | 48.8 s | 49.6 s | 49.7 s | 7.16 s | 7.14 s |
| 12 | 144 | 77.6 s | 78.4 s | 78.5 s | 7.16 s | 7.14 s |
| 16 | 156 | 84.7 s | 85.6 s | 85.7 s | 7.17 s | 7.14 s |

- A wait is the time between an agent asking to start a heavy job and the job starting. Without the governor nothing waits: a job starts at once, and crashes when the memory is not there.
- Once a job is running the governor costs it next to nothing: over all sizes a finished job took 7.16 s with the governor (576 jobs) against 7.13 s without it (176 jobs). That is 26 ms more, the governor's check after the job included.
- Worked out from the per-job logs in [`bench/raw/`](bench/raw), one line for every job; p50 and p95 are by the nearest-rank rule.
<!-- generated:job-times:end -->

What these tables show is that no job is lost. They do not show speed: the cage is small, and at the larger sizes the idle agents leave room for only one heavy job at a time, so the governed jobs run one after another there. On a machine with memory to spare the governor runs measured jobs side by side.

How it is measured, the exact commands, the seed and the raw rows: [bench/METHOD.md](bench/METHOD.md), `bench/results.csv` and the per-job logs in `bench/raw/`. The banner, the first line, the numbers under it, the picture, the tables and the sentences under them are generated from those files and from nothing else, and a test fails when one of them differs.

### Next to two other tools

<!-- generated:side-by-side:begin -->
The same test with two other programs in swarmtamer's place. The figure is the time until the last agent was done (the middle one of 3 runs), in a memory box of 3.25 GB. **Every job finished, unless the cell says otherwise.**

| In front of the heavy jobs | 4 agents | 8 agents | 12 agents |
|---|---:|---:|---:|
| **swarmtamer** | **66 s** | **216 s** | **331 s** |
| [agent-loadguard](https://github.com/weivwang/agent-loadguard) 0.1.0, as shipped | 120 s | 236 s | 352 s |
| [heavyq](https://github.com/LysCongThanh/heavyq) v0.5.2, as shipped | 130 s | 265 s | 395 s |
| heavyq v0.5.2, set by hand for this job size | 61 s | 208 s | 329 s, 2 of 144 jobs lost |
| nothing in front of the jobs | 21 s, 40 of 48 jobs lost | 18 s, 88 of 96 jobs lost | 19 s, 134 of 144 jobs lost |

- **With the settings they ship with, all three finished every job.** swarmtamer needed the least time: 45% to 50% less at 4 agents, 8% to 18% less at 8 agents and 6% to 16% less at 12 agents.
- **heavyq set by hand was a little faster than swarmtamer at every size** (2 of 144 jobs lost at 12 agents). It was told how large a job is. swarmtamer was told only how large the box is; it measures the jobs itself.
- Both are made for larger machines. With its own settings heavyq plans 3 GB for a job and keeps 2 GB back, and agent-loadguard runs one job for every 32 GB of memory, so in a box this small they mostly run one job at a time. On a larger machine the difference can be smaller, or gone.
- Both do things this test does not measure: heavyq can reuse a result and send a job to another machine, and agent-loadguard ends a command that takes too much memory. Both name Linux and macOS as their systems; swarmtamer runs on Windows and Linux, and not on macOS yet.
- We made this test and ran it ourselves, on GitHub's Linux machines on 2027-01-02, with pretend agents and one kind of job. How it was done, what went wrong with one of our settings, every row, and how to run it again: [bench/RIVALS.md](bench/RIVALS.md).
<!-- generated:side-by-side:end -->

## How it works

```
  Claude Code ──(hooks: session, prompt, command, subagent)──▶ swarmtamer hook ─┐
  any other tool ── swarmtamer run -- <command> ───────────────────────────────┤
                                                                                ▼
                                                                   the governor (one small
        the machine's programs, memory, pressure ────────────────▶ background process)
                                                                                │
              ┌──────────────────────┬──────────────────────────────────────────┤
              ▼                      ▼                                          ▼
     queue: who may start     priority and pause:                       views: top, doctor,
     a heavy job now          keep the desktop alive                    status line, JSON
```

1. A tiny check runs before each shell command an agent starts. Light commands (`git status`, reading files) pass straight through without talking to anything. Everything else an agent does (thinking, reading, editing, its subagents) is never held up: the governor is only told about it, so that the views can show it.
2. A heavy command asks the governor whether it may start. The governor adds up what every running heavy job is expected to reach, and lets the next one in if that and the new job still leave a safety margin of memory free. If not, the command waits in line, first come first served, with a turn for each agent. A command it has never seen has no measured size yet, so those go a few at a time (one for every 5 GB of memory); it is measured while it runs, and the largest of its last eight runs is what the next one is counted as.
3. The governor reads free memory once a second, four times a second when memory is tight, and the list of processes as often as there is something to follow. It works out a pressure level (green, yellow, orange, red), lowers the priority of agent work, and under orange or red pauses the newest heavy jobs. The oldest heavy job always keeps running, so work always moves forward.
4. Everything it does is written to a log you can read: `swarmtamer log`.

**Safety promises**

- **It fails open.** If the governor is missing, slow, crashed or confused, the check lets the command run. A broken governor can never block your agent. The one deliberate block is starting new subagents while memory is critically low, and that can be switched off.
- **It never kills anything by default.** Pausing is the strongest thing it does unless you opt in to more. Every pause is written down before it happens, and any later command resumes what a dead governor left paused. `swarmtamer thaw --all` always works.
- **It only touches agent work.** Never the agent program itself, never your shell, your editor or system processes, never another user's processes.
- **No network.** No telemetry, no account, no calls home. On Windows the program's parts talk to each other over a local connection on this machine only, guarded by a secret; on Linux and macOS over a local socket file.
- **No administrator rights**, no service, no driver.

## FAQ

**Will ten or fifteen agents crash my PC?** They should not, and that is what swarmtamer is for. Agents that think, read and edit files are light. What fills a PC is what they start: several builds, test suites or browsers at the same moment. Those are the commands swarmtamer lets through only while there is memory for them, and if memory gets short all the same, it pauses the newest heavy job instead of letting the machine freeze. Two limits remain. Every agent needs some memory just to be there, and the governor cannot shrink that: `swarmtamer capacity` says how many more fit right now. And in tools other than Claude Code the agent has to put its heavy commands in the queue itself, which the [pasted prompt](#install) tells it to do.

**Does it make my agents wait for each other?** No. Agents think, edit and run light commands side by side, always. Only heavy commands wait, and only while memory is short: [what runs side by side](#what-runs-side-by-side-and-what-takes-turns). In the [real run](#a-real-swarm) on this page memory was never short; its table says how many of the agents' test runs had to wait at all, and for how long.

**Does it use my GPU?** It does not use it, and it does not govern it. It shows it: how full and how busy each graphics card is, and which agent, command and program uses it ([Graphics cards](#graphics-cards)). Agents that call a model over the internet do their thinking on someone else's machine; what fills your PC is ordinary memory and CPU from builds, tests, browsers and the agent programs themselves, and that is what the queue and the pause go by. A local model server (llama.cpp, Ollama, LM Studio) is shown with the graphics memory it holds and is never touched.

**Will it slow my builds?** A build that has to wait starts later; that is the trade. The benchmark above shows the price next to what it buys. What the check before each command costs is measured on both systems:

<details>
<summary>The check before a command, timed</summary>

<!-- generated:hook-speed:begin -->
| System | What was timed | Runs | Typical (p50) | Slow case (p95) |
|---|---|---:|---:|---:|
| linux, 2026-12-29 | starting the program and nothing else | 200 | 3.4 ms | 3.7 ms |
| linux, 2026-12-29 | the check before a light command (`git status`) | 200 | 3.8 ms | 4.2 ms |
| linux, 2026-12-29 | the check before a heavy command, with a slot free | 200 | 4.8 ms | 5.2 ms |
| windows, 2026-12-29 | starting the program and nothing else | 200 | 13.8 ms | 15.0 ms |
| windows, 2026-12-29 | the check before a light command (`git status`) | 200 | 14.3 ms | 16.5 ms |
| windows, 2026-12-29 | the check before a heavy command, with a slot free | 200 | 27.4 ms | 29.7 ms |

Each run starts the program fresh, as an agent tool does. The first row is the cost of starting any program of this size; the rows below it are what the check adds on top.
<!-- generated:hook-speed:end -->

</details>

**What does the governor itself cost?** A small share of one CPU core and a few megabytes of memory:

<details>
<summary>The governor's own cost, row by row</summary>

<!-- generated:governor-cost:begin -->
| System | While | Reads of every process, per second | Share of one CPU core | Memory | Processes on the machine |
|---|---|---:|---:|---:|---:|
| linux, 2026-12-29 | memory is calm, nothing is queued, no view is open | 0.5 | 0.19% | 9.9 MB | 65 |
| windows, 2026-12-29 | memory is calm, nothing is queued, no view is open | 0.5 | 0.35% | 6.4 MB | 373 |
| linux, 2026-12-29 | memory is getting tight (YELLOW), nothing is queued | 0.9 | 0.44% | 11.0 MB | 65 |
| windows, 2026-12-29 | memory is getting tight (YELLOW), nothing is queued | 1.0 | 0.79% | 7.7 MB | 370 |
| linux, 2026-12-29 | memory is calm; a view is open or a heavy command is running | 1.0 | 0.28% | 10.0 MB | 65 |
| windows, 2026-12-29 | memory is calm; a view is open or a heavy command is running | 1.0 | 0.62% | 6.6 MB | 370 |
| linux, 2026-12-29 | commands are queued, or memory is tight and there is work to follow | 3.5 | 0.95% | 11.1 MB | 65 |
| windows, 2026-12-29 | commands are queued, or memory is tight and there is work to follow | 4.0 | 2.10% | 7.8 MB | 368 |
| linux, 2026-12-29 | memory is calm, a view is open, 16 agents in view | 0.9 | 0.38% | 11.1 MB | 83 |
| windows, 2026-12-29 | memory is calm, a view is open, 16 agents in view | 1.0 | 0.66% | 8.2 MB | 387 |
| linux, 2026-12-29 | commands are queued or memory is tight, 16 agents in view | 4.0 | 1.12% | 11.5 MB | 83 |
| windows, 2026-12-29 | commands are queued or memory is tight, 16 agents in view | 4.0 | 2.08% | 8.7 MB | 387 |
| linux, 2026-12-29 | under churn, first 10 s | 1.0 | 0.41% | 10.0 MB | 71 |
| linux, 2026-12-29 | under churn, after 50 s more | 1.0 | 0.40% | 11.6 MB | 71 |

Reading the list of every process is nearly all of the cost, so the governor does it only as often as it has something to follow; in between it reads the memory figure alone. The share of a core is the system's exact count of the governor's CPU time (processor cycles on Windows) over 20 to 40 seconds, on one machine.
<!-- generated:governor-cost:end -->

</details>

**How do I show it on a stream?** `swarmtamer overlay` writes one web page to disk and prints where it is. Add it to your streaming program as a browser source (in OBS: Browser source, tick "Local file"). The background is transparent and the page refreshes itself once a second. It is a file on your disk, not a server: nothing listens on a port and nothing is sent anywhere. It shows each agent's folder name and what it is running, never a full path; `?where=0` and `?now=0` after the address hide those too. Checked in two Chromium-based browsers, opened straight from disk; not yet tried inside OBS itself.

**Can I decide for each swarm whether to use it?** Yes: [in every chat](#in-every-chat). Your agent then asks before it swarms, and a no turns swarmtamer off for that one chat.

**How do I turn it off?** For one chat: `swarmtamer chat off`, run by the agent in that chat. For one shell: set `SWARMTAMER_DISABLE=1`. To only watch and never act: `swarmtamer mode observe`. To stop the governor: `swarmtamer down`. To remove it: `swarmtamer uninstall`.

**What if it pauses something and then dies?** The next `swarmtamer` command of any kind, including the check before an agent's next command, resumes it. `swarmtamer thaw --all` does it by hand.

**Can it run a huge number of agents?** No, and it does not claim to. It lets a machine run several times more agents than it could unmanaged, by letting their heaviest work start only while there is memory for it. An agent still needs its own memory while idle, and that the governor cannot shrink.

<!-- generated:host-capacity:begin -->
One measurement on one machine (windows, 2026-12-29; 15.3 GB of memory, 7.4 GB of it available at the start): with the governor running, idle pretend agents holding 300 MB each were started one after another. The memory level left GREEN with 15 of them up, at 3.1 GB available, and everything was stopped there. They only sat idle: no builds, no tests, no browsers. With the first one up, `swarmtamer capacity` had said "room for about 6 more": it keeps memory back for the heavy work that real agents do.
<!-- generated:host-capacity:end -->

## Commands

| Command | What it does |
|---|---|
| `top` | live view of every agent (`--once`, `--tree`, `--json`) |
| `doctor` | one-shot audit: where the memory is (agents, other programs, the system itself), the graphics cards, duplicated tool servers, leftovers, capacity |
| `gpu` | the graphics cards: how full, how busy, and which agents and programs use them (`--json`) |
| `capacity` | room for about how many more agents right now |
| `run -- <command>` | run a command through the queue |
| `launch -- <command>` | start any tool and track it as an agent (`--name`) |
| `adopt <pid or name>` | track a running program as an agent (`--name`) |
| `status`, `log` | one-line summary; what the governor did recently |
| `mode` | `balanced`, `background` (stay out of my way) or `observe` (watch only) |
| `chat off`, `chat on` | turn the governor off, and on again, for the one chat the command is run in |
| `overlay` | a local web page of the swarm for stream overlays; `--off` removes it |
| `reap` | list processes that outlived their agent, ask, then end them; `--yes` skips the question (for scripts and agents) |
| `thaw --all` | resume everything that was paused |
| `setup`, `uninstall` | connect to your agent tools, and undo it exactly (`setup --every-chat`: also have your agent ask before it swarms) |
| `up`, `down` | start and stop the governor (it also starts by itself when needed) |
| `demo` | the pretend swarm |

## Honest limits and roadmap

- The benchmark is a simulation in a memory cage, not a measurement of real agents on a real project.
- The real swarm in the screenshots is one run on one machine, with small tasks and a set-up that [examples/swarm](examples/swarm/README.md) describes. It shows the parts working together on real agents. It is not a measurement of speed or of safety.
- An agent reads `working` while it thinks, and its subagents are shown, only where hooks say so: in Claude Code. An agent in another tool reads `working` while its processes are busy or its command runs, and `idle` in between.
- A turn whose end never arrives (the user pressed Esc, the connection to the model broke) is forgotten after ten quiet minutes, so such an agent can read `working` that long after it stopped.
- Tested on Windows 11 and on Linux (one distribution, Ubuntu under WSL2, with systemd). Real Claude Code sessions were tried on Windows only.
- **macOS does not work yet.** Nobody has used it on a Mac. Its only run so far is the test job on GitHub's macOS machine: most unit tests pass there, and more than half of the real-process tests fail (pausing, lower priority, the queue, catching heavy commands that never asked). The macOS build is in the release for whoever wants to fix it, not to rely on. The same test job runs the Windows and Linux tests on every change, and those must pass.
- Only Claude Code is wired in automatically (through its hooks). In other tools a heavy command goes through the queue only when the agent wraps it, which the pasted prompt asks it to do. An agent can forget a rule; then the pause under memory pressure is what protects the machine, not the queue. Adapters for other tools' own hook systems are not written, and the pasted prompt has not yet been tried inside agents other than Claude Code.
- [In every chat](#in-every-chat) tells the agent to ask; whether it asks is up to the agent, and an agent can forget a note in a long chat. Checked with the real Claude Code program: it runs the call at the start of a session and puts the note into the chat. For the other tools the block is written where each tool's own documentation says its user-level instructions are read, and it has not yet been tried inside those tools. Cursor, Windsurf, Aider, Goose, Zed and Droid get no block: add the note to their rules by hand.
- Graphics cards are shown, not governed: a card that is full does not queue or pause anything. Tried on one Windows 11 laptop with two cards (one NVIDIA, one built-in AMD) while a local model computed on the NVIDIA card, against Windows' own counters and `nvidia-smi`. Compute work on an AMD or Intel card on Windows is counted only as far as Windows' counters count it, and a machine with two NVIDIA cards has not been tried. On Linux only NVIDIA cards are read, through `nvidia-smi`. The card's totals were read inside WSL on the same laptop; the part that reads what each process uses is tested against a stand-in for `nvidia-smi` and not on a Linux machine with a card of its own (the driver names no process inside WSL). Nothing about cards on macOS.
- `adopt` is forgotten when the governor restarts; give it again, or use `launch`, which re-registers by itself.
- Commands started by Claude Code's PowerShell tool cannot be recognised from the process table, so they are matched to their place in the queue by timing.
- From Windows, everything inside WSL shows as one virtual machine. Run swarmtamer inside WSL to see the agents there.
- The first run of a kind of command is counted by a guess, so those start a few at a time (one for every 5 GB of memory; one at a time under 10 GB). From the second run on, memory decides. `slots = <number>` in `config.toml` sets a fixed limit instead.
- A measured size is the past, not a promise: a command can need more than it did last time. Then the pause under memory pressure is what protects the machine, not the queue.
- The governor has to be running to protect anything. The check before a command starts it but never waits for it, so on a machine that is busy with something else the first heavy commands after a cold start can run unguarded. In Claude Code the governor is started when a session starts, well before the first heavy command; `swarmtamer up` starts it by hand.
- Not built yet: sharing one copy of a tool server between agents.

## Build from source

Go 1.27.5 or newer, and nothing else:

```sh
git clone https://github.com/Abdullahzg/swarmtamer
cd swarmtamer
go run ./tools/dev build   # bin/swarmtamer and the test harness
go run ./tools/dev test    # unit tests
go run ./tools/dev lint
```

The run behind the screenshots can be rehearsed with pretend agents, which spends nothing (Windows): `go run ./tools/dev swarm --rehearse sim`. What it does and how the real one is started: [examples/swarm](examples/swarm/README.md).

## Contributing

Issues and pull requests are welcome. The most useful report is what `swarmtamer doctor` prints on a machine or with an agent tool that is not on the tested list (it holds program and folder names, so read it before you post it).

Three rules hold for every change: the check before a command fails open, nothing is killed by default, and the program makes no network call. A number in this README is never typed by hand: it comes from a recorded file, and `go run ./tools/dev readme` writes it here.

If swarmtamer saved your machine a freeze, a star helps other people find it.

## License

MIT. See [LICENSE](LICENSE).
