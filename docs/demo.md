# Demo script for a live stream

About ten minutes. Two terminal panes side by side, font large enough to read on a phone.

**Before you go live**

- Close what you do not need. The pretend swarm needs free memory to spare (on a 16 GB machine about 2.3 GB for its smallest box and about 3.5 GB for its largest) and says so if it is missing.
- Have a small real project open that has a test suite which takes at least 20 seconds.
- Decide whether you want `setup` to touch your real Claude Code settings on stream. It shows every change and asks first, and `uninstall` puts the file back exactly.
- Optional: the overlay. Run `swarmtamer overlay`, add the file it prints to your streaming program as a browser source (in OBS: Browser source, tick "Local file", about 820 x 420), and start the governor with `swarmtamer up`. It shows the memory bar, the level and one row per agent on a transparent background, with folder names only. Add `?where=0` to the address to hide those as well. Try it before you go live: it was checked in browsers, not inside OBS.

## 1. Install (1 minute)

Windows:

```powershell
irm https://raw.githubusercontent.com/Abdullahzg/swarmtamer/main/install.ps1 | iex
```

Linux and macOS:

```sh
curl -fsSL https://raw.githubusercontent.com/Abdullahzg/swarmtamer/main/install.sh | sh
```

Say while it runs: no administrator rights, it checks the download against a published checksum, and the setup step that follows shows every change before it makes one.

## 2. The pretend swarm (2 minutes)

```
swarmtamer demo
```

Point at three things as they appear:

1. **Round one, no governor.** Six pretend agents in a box (up to 1.5 GB; smaller when the machine has less to spare, and the first line says which) all start their heavy jobs when they like. Jobs crash: the box is full.
2. **Round two, with the governor.** Same agents, same jobs, same box. They take turns. Watch the "running" and "waiting" counts on the status line.
3. **The closing table.** Crashes in each round, the most jobs at once, the longest wait, and the time each round took. Say the trade out loud: the governed round takes longer and loses nothing.

Say: this is a simulation in a small box so it is safe to run anywhere; nothing real was touched.

## 3. The real thing (5 minutes)

Left pane:

```
swarmtamer top
```

Right pane: your agent, in the real project. Ask it something like:

> Start four subagents. Each one runs the full test suite and reports the slowest test. Do it in parallel.

What to show in the left pane:

- The agents appear by name, each with its memory, CPU and what it is running **now**.
- The first test runs start and take the slots. The others show `queued #1`, `queued #2`: the queue forming.
- The memory bar at the top. It moves, and it stays out of red. That is the point of the whole tool.
- When a run finishes, the next one in line starts.
- Press `t` for the tree: under each agent, every subagent with the command it is running or waiting for, and its place in line.

If the bar does reach orange, say what happens: the newest heavy job is paused, the oldest keeps going, and the paused one continues by itself when there is room. Nothing is killed.

Then, in a third pane or after stopping `top`:

```
swarmtamer log -n 20
```

Every decision it took, in plain words: who was let in, who waited and why, how long.

```
swarmtamer capacity
```

"Room for about N more agents." A lead agent can ask the same question before it fans out.

## 4. Leftovers (1 minute)

Ask the agent to start a dev server, then close the agent's session.

```
swarmtamer doctor
```

The server is listed as a leftover with its memory.

```
swarmtamer reap
```

It lists what it found and asks. Type `y` and only the processes on that list are ended.

## 5. Off switch and undo (30 seconds)

```
swarmtamer mode observe
```

Watch only, act on nothing. And to remove every trace:

```
swarmtamer uninstall
```

## If something goes wrong on stream

- The demo refuses to start: it says how much free memory it is missing. Close something and run it again.
- A command seems stuck: `swarmtamer status` shows what holds the slots.
- Anything paused that should be running: `swarmtamer thaw --all`.
- Turn everything off for the current shell: set `SWARMTAMER_DISABLE=1`.

## After the stream

`swarmtamer overlay --off` removes the overlay page. `swarmtamer down` stops the governor.