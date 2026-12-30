---
name: swarm-safely
description: Use on a computer where several AI agents work at once, before running builds, tests, installs, browsers or dev servers, and before starting subagents or parallel workers. Queues heavy commands through swarmtamer and sizes fan-out to the memory that is actually free, so the machine does not freeze.
---

# Swarm safely

Several AI agents share this computer. What freezes it is heavy work starting at the same moment in every agent: five builds, five test runs, five browsers. `swarmtamer` is a small local governor that makes heavy work take turns and keeps memory out of the red.

Check that it is installed: `swarmtamer version` prints a version. If the command is not found, this skill does not apply; work as usual.

## 1. Run heavy commands through the queue

Run builds, test suites, package installs, bundlers, containers and browsers like this:

```
swarmtamer run -- <command>
```

Examples: `swarmtamer run -- npm test`, `swarmtamer run -- cargo build --release`, `swarmtamer run -- pytest -n 4`.

- Output, input and the exit code pass straight through. Nothing else changes.
- If there is memory for the command it starts at once, beside whatever else is running. If not, it waits its turn; that is normal and can take minutes. Do not cancel it, do not start a second copy, do not retry in parallel.
- Light commands (`git status`, `ls`, reading files) do not need the wrapper.
- In Claude Code with swarmtamer's hooks installed, shell commands are queued for you. Using the wrapper as well is harmless.

## 2. Ask before fanning out

Before starting subagents or parallel workers, ask how many the machine can take:

```
swarmtamer capacity --json
```

Read `room` and start at most that many. Ask again before each new wave. If `room` is 0, do the work yourself in sequence or wait a minute and ask again. The `advice` field says the same in words.

## 3. Leave nothing running

Never start a dev server, watcher or browser and leave it running. If you need one for a check, stop it before you finish, and say so if you could not.

## If something waits or stops

- A command that seems stuck in the queue: `swarmtamer status` shows what is running and what is waiting.
- If a job was paused under memory pressure it resumes by itself. Do not restart it.
- A person can switch everything off for one shell with `SWARMTAMER_DISABLE=1`. Do not set this yourself.