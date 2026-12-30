# The first benchmark run, kept for the record

These are the files of the stress ramp and the benchmark as they were first run on 2026-12-29 (the `when` column of each CSV has the time of every run). Nothing in them has been edited.

They were made with the governor's first rule for heavy jobs: a fixed number of slots, which in a memory cage this small was one. Every governed run in these files therefore shows one heavy job at a time.

The governor was changed after this run. A heavy job whose size has been measured now starts beside the ones already running whenever there is memory for it (see `DECISIONS.md`, D-062). The benchmark in the folder above was run again with that rule, and those are the figures the README shows.

What is here:

- `ladder.csv`, `ladder.log`: the stress ramp, governed, 1 to 12 agents.
- `results.csv`, `results.log`: the benchmark, 2 to 16 agents, with and without the governor, three runs each.
- `summary.md`: the table and sentences generated from `results.csv`.
- `raw/`: one file of result lines for every run.

The plan, the sizes, the cage and the seed are the same as in the run above, so the two can be compared row by row. The run above has one more size, 3 agents.
