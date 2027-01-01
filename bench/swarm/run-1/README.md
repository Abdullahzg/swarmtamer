# The first real run

This folder keeps the first real swarm run as it was (2027-01-01, 03:40): its record (`result.json`), its timeline (`timeline.jsonl`), the logo one of its agents drew (`logo.svg`) and the two terminal screenshots taken of it (`terminal.png`, `terminal-tree.png`).

It was the same kind of run as the one the [main README](../../../README.md#a-real-swarm) shows: the same 12 tasks, real Claude Code sessions, the same cage and watchdog. Two things in its screenshots were wrong, and both were faults of swarmtamer, not of the agents:

- A command that an agent ran through Claude Code's shell was named `shopt extglob`. That is the first word of the shell set-up Claude Code puts in front of every command; the command itself (`go test`) comes after it.
- A row that was wider than the window wrapped onto a second line.

Both were fixed, with tests, and the run was then repeated. The second run is the one in the main README. Its log showed one more naming fault, which is fixed as well: a command that writes a file with a here-document and then runs the tests was named by a line of that file.

The test also planned this run with more caution than it needed: it counted more memory for each agent than the agents used, so fewer of them ran at the same moment than in the second run. What it measured is what the second run was planned with.
