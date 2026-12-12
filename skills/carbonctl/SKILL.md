---
name: carbonctl
description: carbonctl is the server that owns an Elegoo Centauri Carbon printer, with an HTTP API, MCP tools and a command line. Use when tools are named carbonctl_*, the command is carbonctl, or a task needs the printer.
license: MIT
compatibility: A running carbonctl server on loopback, pointed at one printer.
metadata:
  author: kuhree
---

# carbonctl

carbonctl holds the only connection to the printer. Go through it for everything: do not open the printer's websocket, its upload URL or its camera yourself. If carbonctl cannot do something, say so; `send_command` reaches every command the printer has.

## Reach

The server listens on loopback, usually `http://127.0.0.1:9086`. Three ways in, all the same operations:

- MCP tools at `/mcp`, named `carbonctl_<operation>`.
- The command line: `carbonctl <operation> --name value`. `carbonctl help` lists the operations; `carbonctl help <operation>` shows its arguments.
- HTTP: `/openapi.json` describes every operation; `/docs` renders it.

List the operations from the live server and call only what it lists.

## Read

1. `get_status` is the printer now. Trust `phase`, and only when `is_connected` is true and `age_seconds` is small. A false `is_connected` means the numbers are the last ones seen.
2. `list_events` is what happened, oldest first; `--newest --limit 20` is the recent end. An `unexpected-transition` event is the printer doing something carbonctl did not expect: report it.
3. `list_jobs` is every print carbonctl watched and how each ended.
4. To watch a print, follow `carbonctl stream-events` instead of polling `get_status`.

## Act

1. Read the status first and say what you are about to do to which job.
2. `pause` holds the job and `resume` continues it. `stop` ends it for good: get the owner's word before sending it, and never send it twice to be sure.
3. A call that fails says why. `the printer refused ...` is the printer's own answer: read the status and report it; do not retry blindly.
4. A conflict that names a guard (moving an axis, homing, or starting a print while one is underway) is carbonctl refusing before anything was sent. Do not look for a way around it.
5. After any command, read the status again and report the phase you see.

`send_command` takes the SDCP command number and its parameters in the printer's own field names. Use it for what no named operation covers, and prefer the named operation when there is one.
