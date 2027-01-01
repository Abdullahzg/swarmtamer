# The swarm in the pictures

The terminal screenshots in the [main README](../../README.md) are taken of one real run: real Claude Code sessions, each with a small real coding task, working side by side on one laptop, with swarmtamer watching them. This folder holds what they worked on, and this page says what was real, what was arranged, and how to repeat it.

What the run showed, in numbers, is in the main README under [A real swarm](../../README.md#a-real-swarm). Those numbers are written there by a program from the run's own record, [`bench/swarm/result.json`](../../bench/swarm/result.json).

## What the agents work on

Seven small Go projects, standard library only. In each, the code or the files are missing and the tests are the specification: an agent reads `TASK.md`, runs the tests, does the work and runs the tests again until they pass.

| Project | What is to do | Who works on it |
|---|---|---|
| [`shop`](shop) | six independent packages of a shop backend: cart, pricing, tax, shipping, inventory, search | six agents in the same folder, one package each, as many of them at the same moment as there is room for |
| [`storefront`](storefront) | JSON handlers and an HTML page for a shop front | one lead agent that hands the two packages to two subagents |
| [`todo-api`](todo-api) | an in-memory todo store and a JSON API over it | one lead agent that hands the two packages to two subagents |
| [`blog`](blog) | a small Markdown to HTML converter | one agent |
| [`csv-report`](csv-report) | an expense report from a CSV file | one agent |
| [`logo`](logo) | draw a logo and a favicon as SVG files | one agent |
| [`docs`](docs) | write the README and the API notes of a finished package | one agent |

So the run has the three kinds of parallel work side by side: several agents on **the same job**, agents on **different jobs**, and agents that **fan out into subagents**.

The projects are kept here unfinished, so their tests fail in this repository. That is on purpose. Each is a Go module of its own, so the tests of swarmtamer itself do not run them.

## What is real

- The agents are real Claude Code sessions (`claude -p`), started the way a script starts them. Each reads its task, writes the code and runs the tests by itself. Nothing is replayed and nothing is scripted beyond the first prompt.
- The governor is the ordinary program, started in the terminal you see with `swarmtamer up`. The projects are connected to it by the ordinary `swarmtamer setup --project <folder>`, nothing else.
- Every test run is a real `go test`, which swarmtamer counts as a heavy command: it starts at once while there is room and waits its turn when there is not.
- The screenshots are captures of real Windows Terminal windows during the run: `swarmtamer up` and the live `swarmtamer top` in one, `swarmtamer top --tree` in the other. Nothing in them is drawn, pasted or edited.
- After everything has ended, the runner tests every package itself once more. That result is in the record.

## What was arranged

A picture needs a run that fits on one laptop and shows something. These things were set up for it, and none of them is hidden:

- **A home folder of its own.** The projects are copied into a fresh folder that the governor is told is the home folder, so the views show `~/code/shop` and not a private path. The governor is also told to look only at this run's processes (`SWARMTAMER_SCOPE_ROOT`), so nothing else on the laptop appears in the picture.
- **An empty build cache for every project.** Each project starts with its own, empty Go build cache, as on a fresh checkout, and the agents that share a project share its cache. The first `go test` in a project therefore compiles what it needs and is a heavy command worth queueing; with a warm cache these tests are over in a moment and there would be little to see. Each agent's Go is also held to one compile at a time on two threads (`GOFLAGS=-p=1`, `GOMAXPROCS=2`), so that twelve agents do not take the whole processor of a laptop somebody is using.
- **A fixed set of tools.** A session may read and edit files in its folder and run `go test`, `go vet`, `go build`, `gofmt` and a few commands that only read (`ls`, `cat`, `head`, `tail`, `grep`, `wc`). The two lead agents may also start subagents. Each session has a spending limit; a lead's is twice as high, because its subagents spend from it.
- **A start in steps.** The sessions are not started all at once: one alone first, which must have started its first Go command before any other session is started, then more in steps of a few, and only while there is memory for the next one. When nothing more fits, the next session waits until one of the running ones has finished and left its room. This is what the README tells a lead agent to do with `swarmtamer capacity`: start what fits, and ask again before the next wave. A session that could not be started in the first five minutes (seven, when the sessions before it turned out short) is not started at all, and the record says how many ran and how many of them ran at the same time. The room is counted with caution: the cage may be no larger than the laptop's available memory less 3.5 GB, and in it every agent with the commands it runs is taken as 350 MB (what the first run of this kind measured), with 400 MB kept free. That is why fewer agents run at the same moment than the laptop's memory alone would allow; the record shows how much of the cage was really used.
- **A memory cage and a watchdog.** The sessions and everything they start live in a Windows job object with a hard memory limit, and a separate watchdog ends the run if the machine's memory gets low. The run also ends by itself the moment the governor's memory level leaves GREEN, and after nine minutes at the latest. This is the same safety rig the benchmark uses; it is there because the run is on a laptop in daily use, not because swarmtamer needs it.
- **Small tasks.** Each task is sized to be finished in a few minutes. A real project is larger and its builds are heavier; the [benchmark](../../README.md#benchmark) is where heavier jobs and the comparison without the governor are measured.

It is one run on one machine. It shows that the parts work together on real agents; it does not measure how much faster or safer anything is.

## Run it yourself

The runner is a task of the project's own build tool, on Windows:

```sh
go run ./tools/dev triptest                 # once after each restart: proves the watchdog works
go run ./tools/dev swarm --rehearse sim     # pretend agents, nothing is spent
go run ./tools/dev swarm --rehearse nokey --claude <path to claude.exe>
                                            # the real program with a made-up key: no account is used
go run ./tools/dev swarm --claude <path to claude.exe>
                                            # the real thing: every session spends Claude usage
```

`--agents <n>` starts fewer than twelve, `--budget` sets the spending limit of each session in US dollars, `--model` picks the model. A real run needs about 6 GB of memory available before it starts and refuses to start with less.

Every run leaves a folder under `.tmp/` with its records: `result.json` (the summary), `timeline.jsonl` (one line a second: how many agents were working, waiting, how much memory was available), each session's own log, and the governor's event log.
