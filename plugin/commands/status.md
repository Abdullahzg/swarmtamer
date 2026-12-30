---
description: Show what swarmtamer sees right now (agents, memory, queue)
allowed-tools: Bash(swarmtamer top:*), Bash(swarmtamer status:*), Bash(swarmtamer capacity:*)
---

Run `swarmtamer top --once --plain` and show its output to the user exactly as printed, in a code block. Do not summarise it unless asked.

If the command is not found, tell the user that the swarmtamer program is not installed (the plugin only connects Claude Code to it) and point them to https://github.com/Abdullahzg/swarmtamer#install.