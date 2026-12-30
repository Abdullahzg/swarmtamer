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
