# swarmtamer plugin for Claude Code

Lets one computer run several Claude Code sessions at once without running out of memory. Heavy shell
commands (builds, test runs, installs) wait their turn instead of all starting together, and a new subagent
is held back while memory is critically low.

This plugin is only the connection to Claude Code. The work is done by the `swarmtamer` program, which
you install separately: https://github.com/Abdullahzg/swarmtamer#install

- With the program installed, the plugin's hooks call it. Nothing else to set up.
- Without the program, the hooks do nothing. The session start prints one line saying so.

## Install

First the program (see the link above), then the plugin, inside Claude Code:

```
/plugin install swarmtamer --marketplace Abdullahzg/swarmtamer
```

## What it adds

- Hooks on shell tools (`Bash`, `PowerShell`) and on subagent starts (`Agent`, `Task`). Reads and edits
  are not hooked and cost nothing.
- The skill `swarm-safely`: three habits for an agent that shares the machine with other agents.
- The command `/swarmtamer:status`: what is running, what is waiting and how much memory is free.

## Safety

- If anything goes wrong, a hook exits quietly and the command runs as if the plugin were not there.
- The only thing it ever blocks is a new subagent while memory is critically low. Turn that off with
  `block_spawn_at_red = false` in the config file.
- No network calls. No account. Nothing leaves your computer.
- Turn everything off for one session by setting the environment variable `SWARMTAMER_DISABLE=1`.

## Windows

The hooks here are short shell lines and need Git for Windows (Git Bash). If you do not have it, skip
the plugin and run `swarmtamer setup` instead: it writes hooks that call the program directly.