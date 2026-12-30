# How the benchmark is run

Everything the README says about the benchmark (the one-line headline, the picture, the table and the sentences under it) is generated from `bench/results.csv` by `go run ./tools/dev readme`. This file says how that CSV is made, so anyone can make it again.

## What is measured

A pretend swarm inside a hard memory limit ("the cage"). Two arms:

- `none`: the agents start their heavy jobs whenever they like.
- `hook`: every heavy job first asks the governor, exactly as a real agent's command does through the hook.

For each arm and each number of agents: how many jobs finished, how many crashed, how long the whole run took, the longest any job waited, the most jobs that ran at the same moment, the peak memory in the cage, and what the governor itself cost in CPU and memory.

A job "crashes" when it cannot get its memory because the cage is full. On a real machine the same moment shows up as swapping and a frozen desktop long before anything fails; a cage has no swap of its own, so the failure is clean and countable.

## The workload

| Setting | Value |
|---|---|
| Cage | 5 GB when the machine has room, smaller when it has not (see below) |
| Agents | 2, 4, 6, 8, 12, 16 (the run in this repository adds 3, see below) |
| Each agent holds while idle | 250 MB |
| Heavy jobs per agent | 4 |
| Each heavy job | 1.2 GB for 6 s, taken at 1.2 GB/s |
| Think time between jobs | 0.48 to 1.92 s, random |
| Repeats | 3 per arm and number of agents |
| Seed | 20261229 (the same think times in both arms) |
| Governor's budget | 85% of the cage |
| Order | rising number of agents; the two arms alternate; 20 s of rest between runs |

If the machine cannot spare 5 GB, the cage is smaller and every size above is scaled by the same factor. The cage is chosen once, when the plan starts (what the safety rule allows at that moment, rounded down to 256 MB, or `--cage`), and every run uses exactly that cage: a run that cannot get it waits up to 10 minutes for room and then the plan stops. The CSV records the cage and the sizes actually used in every row.

**One change from the original plan:** jobs run for 6 s, not 25 s. A stress run on the test machine is limited to 10 minutes, and with 25 s jobs a governed run with many agents does not fit. The memory shape is the same; only the time a job holds its memory is shorter. Shorter jobs make the governor look slower than it would with long jobs, because the fixed costs around each job (asking, starting, noticing the end) are a larger share.

## What the governor does with the jobs

The `hook` arm runs the governor with the settings it ships with. Nothing is tuned for the benchmark.

- Every run starts a new governor that has never seen the job. So in every run the first job runs alone: its size is a guess, and a box this small gets one such job at a time.
- That job is measured while it runs. From then on the governor lets a job in when the memory still free in its budget, less what the running jobs are still expected to take, less the new job's measured size, leaves the margin free (15% of the budget). As many run side by side as that allows.
- With many idle agents in the box there is room for one job only, and the jobs then run one after another.
- Below GREEN (less than 20% of the budget free) one heavy job runs at a time, and under ORANGE or RED the newest jobs are paused until the pressure has passed.

## Safety rules the harness keeps

- It refuses to start unless the machine has at least 6 GB of memory available.
- The cage is never larger than what is available minus 3.5 GB, and never above 5 GB.
- An independent watchdog ends everything if the machine's own free memory falls below its line.
- The number of agents only rises; the run stops at the first unsafe step.
- No run lasts more than 10 minutes; after every run it checks that nothing was left behind.
- The jobs burn no CPU (they hold memory and wait), so the machine stays usable.

## Commands

```
go run ./tools/dev build
go run ./tools/dev triptest
go run ./tools/dev ladder
go run ./tools/dev bench
go run ./tools/dev readme
```

`ladder` is the governed arm alone, once per step from 1 to 16 agents, as a safety ramp before the benchmark; its rows go to `bench/ladder.csv`. `bench --dry-run` prints the plan and whether the machine has room, and starts nothing. `bench --n 4,8,12 --repeats 2` is the short form; `--n` takes any rising list of sizes and `--cage` fixes the cage in MB. The benchmark adds its rows to `bench/results.csv`: move an older file away before a new run.

## The rehearsal (not the benchmark)

The benchmark needs a machine with 6 GB of memory to spare. When the test machine does not have that, the same harness can run the same plan in a small cage:

```
go run ./tools/dev rehearse --ladder
go run ./tools/dev rehearse
```

| Setting | Rehearsal | Benchmark |
|---|---|---|
| Cage | 320 MB, exactly | 5 GB |
| Rule it runs under | the small-cage rule of the integration tests: a full cage must leave the machine 300 MB above the watchdog's line | the stress rules above |
| Each agent is told to hold | 1 MB | 250 MB |
| Each heavy job is told to hold | 56 MB for 2 s | 1.2 GB for 6 s |
| Agents, arms, jobs per agent, seed | the same | |
| Repeats | 2 | 3 |

What makes it a rehearsal and not a small benchmark: at this size, what a process costs before it holds anything is a large part of the cage, and the jobs are so short that every fixed delay around a job counts for a lot. The sizes were chosen so that an idle agent and a job are about the same share of the cage as in the benchmark, with that cost counted in. It shows what happens (who crashes, who waits); it does not show how much a machine can carry.

A rehearsal run starts only when the machine can spare the whole 320 MB cage and waits up to 15 minutes for that. If it gives up, the same command goes on where it stopped: runs already in the file are not repeated. The benchmark and the ladder never do that; they always start from the smallest step.

Its rows go to `bench/rehearsal.csv` (ladder: `bench/rehearsal-ladder.csv`), its job lines to `bench/raw-rehearsal/`, its summary to `bench/rehearsal-summary.md`. The README shows the rehearsal only while there is no benchmark, under words that say what it is.

## The run in this repository

`bench/results.csv` is one run of the plan above, on 2026-12-29 from 18:29 to 20:05, on one machine: a Windows 11 laptop with 16 GB of memory and 12 logical processors. The command was `swarmtamer-sim bench --n 2,3,4,6,8,12,16 --cage 3328 --out bench`.

- The machine could spare a cage of 3,328 MB, not 5 GB, so every size is the plan's times 0.65: an agent holds 162 MB, a job 780 MB.
- It has one size more than the plan: 3 agents. Without it the most agents that survive with no governor would have been read off the gap between 2 and 4, not measured.
- The safety ramp before it (`bench/ladder.csv`, 18:05 to 18:28) ran the governed arm at 1, 2, 4, 6, 8, 12 and 16 agents with no watchdog trip.
- All 42 runs happened; the watchdog never tripped; the machine's lowest available memory was 4,315 MB.
- In a cage this small two jobs fit side by side only up to 4 agents. From 6 agents up the idle agents leave room for one job and the governor's margin, so governed jobs run one after another there, about 7 s each. What the benchmark shows is that no job is lost; it does not show the governor running many jobs at once, which needs spare memory.
- One run with no governor (8 agents, first repeat) did not end by itself and was stopped at the 9 min 30 s limit. Its row says so in the `note` column, and its `peak_cage_mb` reads 0. The cause is not known.
- This is the second run of the benchmark. The first (13:56 to 15:25 the same day, 36 runs, no 3-agent size) was made before the governor let measured jobs run side by side; it ran every governed job alone. It is kept unchanged in `bench/first-run/`. Its outcome was the same from 4 agents up (jobs crash at 4 without the governor, none are lost up to 12 with it); the governed runs at 2 and 4 agents took 59 s and 116 s then, 41 s and 66 s now.
- `bench/perf/host-capacity-windows.json` is a different measurement on the same machine, without a cage limit on the count: idle pretend agents of 300 MB were added one every 10 s until the machine's memory level left GREEN, and then everything was stopped. 15 were up when it did.
- The `peak_cage_mb` column reads up to 3,336 MB in some rows, 8 MB above the 3,328 MB cage. A Windows cage's recorded peak can read above its limit by as much as one request (the harness asks for memory 8 MB at a time); every request beyond the limit was refused, which is what the crashed jobs in those rows are.

## The cage on Windows and on Linux

The cage is a job object on Windows and a systemd scope with `MemoryMax` and no swap on Linux. Both end only what goes over: on Windows the process that asks for memory the cage does not have is refused and fails; on Linux the kernel ends one process in the cage, the largest one, which is not always the one that asked. So with no governor the job that fails can differ between the two systems. A test (`TestCageOutlivesAnOutOfMemoryKillInsideIt`) checks on both that everything else in the cage goes on. On Linux that needs systemd to be told so (`OOMPolicy=continue`, from systemd 253): left alone, it stops the whole scope at the first such kill.

## Files

- `bench/results.csv`: one row per run. Columns: `when, os, arm, agents, repeat, seed, cage_mb, idle_mb, job_mb, jobs_per_agent, job_work_s, jobs, completed, failed, alloc_failed, max_at_once, peak_cage_mb, oom_kills, wall_s, longest_wait_s, mean_wait_s, forced_admissions, daemon_cpu_pct, daemon_rss_mb, watchdog_tripped, lowest_host_avail_mb, note`.
- `bench/raw/<arm>-nNN-rR.jsonl`: every job of every run, as the agents reported it.
- `bench/summary.md`: the same text the README shows.
- `bench/chart.svg`: the picture at the top of the README, drawn from `bench/results.csv` by `go run ./tools/dev readme`: for every number of agents, the share of jobs that finished in each arm.
- `bench/ladder.csv`, `bench/ladder.log`: the safety ramp before the benchmark.
- `bench/first-run/`: the first run of the ramp and the benchmark, made before the governor ran measured jobs side by side. Kept unchanged; its own note says what it is.
- `bench/perf/soak-windows.json`: the 30-minute soak (five rounds of about seven minutes, a new governor in each), written by the test `TestSoak`.
- `bench/perf/hook-latency-<os>.json`: the hook speed measurement (200 warm runs per row), written by the test `TestHookLatency`.

## What this does not show

- Real agents. Real jobs differ in size and length, and their memory use is not a flat block.
- A real machine without a cage, where the cost of too many jobs is swapping and a frozen desktop, not a clean failure.
- Linux or macOS, unless the `os` column says so.