Simulated agents in a 3.25 GB memory cage (windows): each holds 162 MB while idle and runs 4 heavy jobs of 780 MB for 6 s. The plan is written for a 5.0 GB cage (agents of 250 MB, jobs of 1200 MB); the test machine could spare 3.25 GB, so every size is scaled by the same factor (0.65).

| Agents | Arm | Runs | Jobs finished | Jobs crashed | Runs with no crash | Median time | Longest wait | Most jobs at once | Peak memory |
|---:|---|---:|---:|---:|---:|---:|---:|---:|---:|
| 2 | no governor | 3 | 24 of 24 | 0 | 3 of 3 | 34 s | 0 s | 2 | 1.92 GB |
| 2 | with the governor | 3 | 24 of 24 | 0 | 3 of 3 | 59 s | 7 s | 1 | 1.18 GB |
| 4 | no governor | 3 | 36 of 48 | 12 | 0 of 3 | 34 s | 0 s | 4 | 3.26 GB |
| 4 | with the governor | 3 | 48 of 48 | 0 | 3 of 3 | 116 s | 21 s | 1 | 1.55 GB |
| 6 | no governor | 3 | 22 of 72 | 50 | 0 of 3 | 33 s | 0 s | 6 | 3.26 GB |
| 6 | with the governor | 3 | 72 of 72 | 0 | 3 of 3 | 173 s | 35 s | 1 | 1.93 GB |
| 8 | no governor | 3 | 20 of 96 | 76 | 0 of 3 | 28 s | 0 s | 6 | 3.26 GB |
| 8 | with the governor | 3 | 96 of 96 | 0 | 3 of 3 | 230 s | 50 s | 1 | 2.30 GB |
| 12 | no governor | 3 | 18 of 144 | 126 | 0 of 3 | 28 s | 0 s | 6 | 3.26 GB |
| 12 | with the governor | 3 | 144 of 144 | 0 | 3 of 3 | 346 s | 78 s | 1 | 3.04 GB |
| 16 | no governor | 3 | 26 of 192 | 166 | 0 of 3 | 33 s | 0 s | 5 | 3.26 GB |
| 16 | with the governor | 3 | 156 of 192 | 36 | 0 of 3 | 374 s | 86 s | 1 | 3.26 GB |

- No governor: every job finished in every run up to **2 agents**.
- With the governor: every job finished in every run up to **12 agents**.
- At 16 agents the idle agents (16 x 162 MB) and one job (780 MB) are together more than the cage holds, so jobs fail there with or without the governor.
- The price of waiting: at 2 agents, where neither arm lost a job, the governed run took 59 s against 34 s (1.7 times as long).
- The governor itself used 1.7% of one CPU core on average and at most 11 MB of memory.
- 1 run (no governor) did not end by itself and was stopped at the time limit; its row in the CSV says so.

This is a simulation inside a memory cage, not a measurement of real agents: real jobs differ in size and length, and a real machine swaps before it fails.
