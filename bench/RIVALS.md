# Side by side with two other programs

Everything above "Results" was written before the first full run. The workload, the sizes and the seeds are those of [METHOD.md](METHOD.md); nothing was changed for this comparison.

| Arm | What is in front of every heavy job | Settings |
|---|---|---|
| `none` | nothing | |
| `hook` | swarmtamer, through its Claude Code hook | as shipped |
| `heavyq` | [heavyq](https://github.com/LysCongThanh/heavyq) v0.5.2: `heavyq 4 --max-wait 300s -- <job>`, what its Claude Code hook makes of a command | as shipped |
| `loadguard` | [agent-loadguard](https://github.com/weivwang/agent-loadguard) 0.1.0 (commit `29e1131`): `loadguard run -- <job>`, what its Claude Code hook tells the agent to run | as shipped |
| `heavyq-set` | the same | set by hand by someone who knows the job's size: 4 slots, `job_mb` = the job, `reserve_mb` = 15% of the box, `hold_for` 2 s, `poll` 500 ms |
| `loadguard-set` | the same | set by hand: 4 slots, a job starts only when its own size and 15% of the box are free |

**The box.** The test runs in a memory cage. swarmtamer is told the cage's size (and plans with 85% of it, as in METHOD.md). The other two read the machine's memory from `/proc/meminfo`, which knows nothing of a cage, and would overfill it through no fault of their own. So for them that file shows the cage: its limit as the total, what is left of it as available, renewed every 50 ms. They get 100% of it, not 85%. Neither program is changed.

**What is counted:** jobs finished, jobs crashed or stopped, time for the whole run, most jobs at once.

**What this does not show.** Both programs do things that are not measured here: heavyq reuses results, proves which commit passed and sends jobs to other machines; agent-loadguard puts a ceiling on a single command. They are made for larger machines: with their own settings one plans 3 GB for a job and 2 GB in reserve, and the other runs one job for every 32 GB of memory. In a box this small both run one job at a time. Pretend agents, one kind of job, Linux only.

## Results

One run of the plan on 2027-01-02: three GitHub Linux machines, one repeat each, 54 runs, no watchdog trip. Box 3,328 MB, a job 780 MB, an agent 162 MB. The rows are in `bench/rivals/`.

<!-- generated:side-by-side-table:begin -->
| Agents | In front of the jobs | Jobs finished | Median time | Longest wait | Most jobs at once |
|---:|---|---:|---:|---:|---:|
| 4 | swarmtamer | 48 of 48 | 66 s | 14 s | 2 |
| 4 | agent-loadguard, as shipped | 48 of 48 | 120 s | 51 s | 1 |
| 4 | heavyq, as shipped | 48 of 48 | 130 s | 26 s | 1 |
| 4 | heavyq, set by hand | 48 of 48 | 61 s | 8 s | 3 |
| 4 | nothing | 8 of 48 | 21 s | 0 s | 4 |
| 8 | swarmtamer | 96 of 96 | 216 s | 50 s | 2 |
| 8 | agent-loadguard, as shipped | 96 of 96 | 236 s | 161 s | 1 |
| 8 | heavyq, as shipped | 96 of 96 | 265 s | 60 s | 1 |
| 8 | heavyq, set by hand | 96 of 96 | 208 s | 52 s | 2 |
| 8 | nothing | 8 of 96 | 18 s | 0 s | 7 |
| 12 | swarmtamer | 144 of 144 | 331 s | 79 s | 2 |
| 12 | agent-loadguard, as shipped | 144 of 144 | 352 s | 321 s | 2 |
| 12 | heavyq, as shipped | 144 of 144 | 395 s | 92 s | 1 |
| 12 | heavyq, set by hand | 142 of 144 | 329 s | 83 s | 2 |
| 12 | nothing | 10 of 144 | 19 s | 0 s | 10 |
<!-- generated:side-by-side-table:end -->

The table is generated from those rows (`go run ./tools/dev readme`), and a test fails when it differs. One thing written above turned out otherwise: with 12 agents, agent-loadguard as shipped had two jobs running at once in two of its three runs.

**The `loadguard-set` arm does not count.** Its settings were ours and they were wrong: with 12 agents it waited for 38% of the box to be free and 37% was the most there was, so nearly nothing started; with 4 and 8 agents four slots let several jobs start on the same free memory (38 of 48 and 48 of 96 finished). The rows are kept in the CSVs. It says nothing about agent-loadguard as its author ships it, which finished everything.

## Run it again

The run is a GitHub workflow, [`.github/workflows/rivals.yml`](../.github/workflows/rivals.yml). Fork the repository, open Actions, choose "side by side" and press "Run workflow"; it takes about an hour and keeps its rows as downloads. It fetches the two programs at the versions above and checks their checksums. If a setting here is unfair to one of them, please open an issue with the setting you would use.
