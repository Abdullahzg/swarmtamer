# Hook input fixtures

These files are the JSON a hook receives on stdin.

- Files named `real-*.json` were captured from a real Claude Code 2.1.358 session on Windows on 2026-12-29 (probe T-REAL-04: two parallel `echo` commands, then one subagent). Paths, session ids, tool-use ids and agent ids are redacted; everything else is as sent. `TestRealHookInputs` runs the hook against them.
- The other files were written from the published hook reference before any real session had been run (DECISIONS.md D-002). They carry heavy commands for the queue tests.
- `user-prompt-submit.json` and `stop.json` are the two events that open and close a turn, written from the published hook reference on 2027-01-01. Both carry a marker text where the prompt and the answer are: `TestTurnHooksOpenAndCloseATurn` checks that the marker is in no file the governor writes, because the hook reads the session id and the folder and nothing else. A rehearsal with the real program the same day (made-up key, no account) showed that the prompt event does arrive in `claude -p` runs.