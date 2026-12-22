---
name: carbonctl
description: carbonctl is the server that owns an Elegoo Centauri Carbon printer, with an HTTP API, MCP tools and a command line. Use when tools are named carbonctl_*, the command is carbonctl, or a task needs the printer.
license: MIT
compatibility: A running carbonctl server on loopback, pointed at one printer.
metadata:
  author: kuhree
---

# carbonctl

carbonctl holds the only connection to the printer. Go through it for everything: do not open the printer's websocket, its upload URL or its camera yourself. If carbonctl cannot do something, say so.

## Reach

The server listens on loopback, usually `http://127.0.0.1:9086`. Three ways in, all the same operations:

- MCP tools at `/mcp`, named `carbonctl_<operation>`.
- The command line: `carbonctl <operation> --name value`. `carbonctl help` lists the operations; `carbonctl help <operation>` shows its arguments, and so does `carbonctl <operation> --help`.
- HTTP: `/openapi.json` describes every operation; `/docs` renders it.

List the operations from the live server and call only what it lists.

## Read

1. `get_status` is the printer now. Trust `phase`, and only when `is_connected` is true and `age_seconds` is small. A false `is_connected` means the numbers are the last ones seen. `disconnect_reason` then says why: `program-not-listening` is the printer on the network with its own program down (the owner restarts the printer), `unreachable` is the printer off or off the network, `dropped` is a connection that just ended, so read again.
2. `list_events` is what happened, oldest first; `--newest --limit 20` is the recent end. An `unexpected-transition` event is the printer doing something carbonctl did not expect: report it. A finished print dismissed on the printer's screen reads `complete`, `stopping`, `stopped`, `idle`, and is expected.
3. `list_jobs` is every print carbonctl watched and how each ended; the one underway is listed as it stands now.
4. `get_snapshot` is one picture from the camera: an image over MCP, `--output chamber.jpg` on the command line. Look before you judge a print.
5. `list_files` is what the printer can print; `get_history` is the printer's own record of past prints, newest first; `get_materials` is the filament in the feeder's trays: a tray's `state` is `loaded` (it holds filament), `in-use` (its filament is in the nozzle) or `not-loaded`. A tray keeps the name of its last filament when it holds none, so read the state, not the name.
6. `get_gcode` is a file's text (`carbonctl get-gcode --path part.gcode`, or `GET /files/gcode?path=/local/part.gcode`); `--at` with a job's `started_at` gives the file as it stood then. It is not an MCP tool: the text can be tens of megabytes. A file the server has not kept is read slowly from the printer only while idle, which can take minutes. `get_thumbnail` takes `path` and returns a PNG of the planned part; with `at` it uses only a saved copy. Pass `created_at` and `size_bytes` from `list_files` for a particular version of the picture or `get_gcode`. `carbonctl get-kept-gcode --path part.gcode` accepts the same `--at` and never contacts the printer. `carbonctl watch` uses only this saved copy to draw the planned layer (the longest extrusion path when idle); the diamond is the reported nozzle, not proof of extrusion. `m` switches to a growing 3D estimate (finished layers solid, plan dotted); arrows turn and tilt. `b` lists files, `/` filters by name, Esc clears the filter, Enter opens, Backspace goes back, `f` follows and `q` quits outside the filter.
7. To watch a print, run `carbonctl wait` in the background instead of polling `get_status`. It prints one JSON line for each change and exits when the job ends; with no job underway it says so and exits at once. `--layers` adds a line for each layer: use it when something is due at a layer.

## Print

1. Send the file: `carbonctl upload-file --name part.gcode --file ./part.gcode`. Uploading is on the command line and HTTP (`PUT /files/{name}`, the body is the file); it is not an MCP tool, because a tool call cannot carry a file.
2. After approval and a finished upload, use `carbonctl start --filename part.gcode --is-bed-leveling-on`. Use the loaded filament for one colour: omit `slots`. Multi-colour is unproven here; explicitly choose one tray per colour.
3. Report the answer. **Working** means the printer showed work, even if it has not named the job yet. **Refused:** follow the reason. carbonctl has already sent a "file not found" refusal up to three times. A file with no kept copy (USB, or the slicer's own upload) is first read from the printer, which takes a while. For a final M749, start automatically checks and uses a `-no-unload.gcode` copy as a precaution since December 14. Report the name that ran. **Hung** or `preparation_stalled`: the printer needs a restart; tell the owner. A stop can still show Preparing. A stop accepted while preparing answers `is_pending`: it acts when leveling ends.
4. Run `carbonctl wait` as soon as `start` reports work and report each line that matters. It follows a job that has no name yet. When something is due at a layer, such as a picture of the first layers, run `carbonctl wait --layers` and act on the line with that `current_layer`; do not poll `get_status` for it.
5. After an upload and after a start, read `list_events --newest --limit 10` and report any `unexpected-transition`.

## Act

1. Read the status first and say what you are about to do to which job.
2. `pause` holds the job and `resume` continues it. `stop` ends it for good: get the owner's word before sending it, and never send it twice to be sure. Report the before and after phases. Pausing, resuming and stopping confirm a change, not completion.
3. A call that fails says why. `the printer refused ...` is the printer's own answer: read the status and report it; do not retry blindly.
4. A conflict that names a guard (moving an axis, homing, or starting a print while one is underway) is carbonctl refusing before anything was sent. Do not look for a way around it.
5. `set_machine_settings` changes the temperature targets, fans, light or print speed that you give and leaves the rest; it works during a print. `move_axis` and `home_axes` are for an idle printer.
6. While a Home runs, a nozzle target under 140 °C is held and applied when the Home ends; the answer carries a `note`. A Home whose nozzle is turned off while heating waits until 140 °C is set again (seen 2026-12-22); that a print start waits behind it is inferred. A start or Home sent while an earlier Home is unfinished waits for it, and sets 140 °C again if it is stuck (about 1 min, `home_note`). Never retry while it waits; stop or pause cancels it. Only when that release does not end in 3 minutes does `restart_reason` appear, and starts are refused until the printer is restarted. A stop accepted while leveling shows `stop_note`; do not send it again.
6. `delete_files` and `delete_history` cannot be undone: name what you will delete and get the owner's word.
7. After any command, read the status again and report the phase you see.

`send_command` takes the SDCP command number and its parameters in the printer's own field names. Use it for what no named operation covers, and prefer the named operation when there is one.
