# AGENTS.md

carbonctl is the server that owns one 3D printer (Elegoo Centauri Carbon): it holds the only connection to it, records what it does, and serves it over an HTTP API. MCP, the command line and the pages are clients of that API. Go, Nix flake. [`README.md`](README.md) shows the parts.

## Check

- `nix develop -c go test ./...` while working.
- `nix develop -c node --test web/*.test.mjs` tests the page's pure modules.
- `nix flake check` before pushing: it builds the package, which runs the tests.
- `nix fmt -- *.nix` formats the Nix files (bare `nix fmt` reads stdin).

## The parts

The core is pure and the shell is thin: a package either decides (no clock, no socket) or does input and output (no rule).

- `sdcp`: the protocol. Requests encode, messages decode. Pure.
- `printer`: the printer's phase, its job and the events between two observations; the few commands carbonctl refuses (`Permit`); when a start is sent again and when it has happened (`ShouldRetryStart`, `HasStarted`). Pure.
- `simulation`: a model of the printer for tests, with the faults the real one has shown. `Handle` answers a request frame as the printer would; `Host` serves the model as the printer does, over a websocket, its upload URL and its camera.
- `session`: the one websocket to the printer. It connects and reconnects, matches each reply to its request and hands every message to a handler. Shell: it decides nothing about the printer.
- `store`: the append-only log of events. `Store` is the interface; `File` (JSON lines) and `Memory` are its adapters, and every adapter passes `testStore`. Jobs are derived from the events, never stored beside them.
- `service`: the printer as clients see it. It feeds the session's messages through `printer.Observe` into the store, applies `printer.Permit` before a command, starts a print and waits for the job to show, and exposes the state as metrics. Shell: it holds no rule of its own.
- `upload`: sends a file to the printer in pieces over its upload URL. `Pieces` and `ValidName` are pure.
- `gcode`: the G-code of what is printed, kept in the state directory: from uploads, and read gently from the printer's web server. `Choose`, `Drop` and `Follow` are pure; the store and the reads are the shell.
- `camera`: the printer's camera. It asks the printer to turn the video on before every read, then takes one frame or passes the stream on. `FirstFrame` is pure.
- `api`: the HTTP API, plain JSON, registered with huma. `openapi.json` is generated from the registered operations and committed; a test fails when the two differ, and `go test ./api -update` rewrites it. An operation's identity (`get_status`) is its name everywhere: the MCP tool `carbonctl_get_status`, the command `carbonctl get-status`.
- `client`: calls the API from the OpenAPI document alone. It knows no operation by name. Pure, but for `Call`.
- `mcp`: one MCP tool for each operation the document lists, through `client`.
- `web`: the page a browser opens at `/`, embedded in the binary: plain HTML, CSS and JavaScript modules with no build step and no request to another origin. `page/operations.js` is the one table of the calls it makes; it offers an operation only when `/openapi.json` lists it. `page/view.js` is pure; `page/page.js` is the shell. The preview is `page/preview.js` (shell) with `page/preview-controls.js` (its buttons and layer slider), `page/renderer.js` (WebGL 2) and `page/gcode-worker.js`; what it shows is decided by pure modules: `gcode.js` reads a file into a toolpath, `follow.js` finds the head on it, `scene.js` says what is drawn, `colours.js` in which colours, `replay.js` how a past print plays again, `camera.js` and `glb.js` do what they are named for.
- `cmd/carbonctl`: `serve` joins the parts; every other command is one operation, through `client`. Two commands are made of an operation, `stream_events`: `wait` follows it until the job ends, and `watch` is the terminal page, whose rendering is pure (`watch_view.go`).
- `telemetry`: OpenTelemetry for the process. Traces, metrics and logs go over OTLP to the collector the standard `OTEL_*` variables name; logs also go to standard error.

Rules, in part from TigerBeetle's TigerStyle:

- **The API is the only way in.** A new ability is an operation in `api`; MCP and the command line gain it from the document. Never add a tool or a command beside the API, and never let a client reach the service or the printer around it.

- **A state is written down.** A thing with states is an explicit type with a table of its transitions, as `printer.Phase` and `expectedNext` are. No state is spread over booleans.
- **The printer is the truth.** A message that fits no table is followed and reported (`unknown`, `unexpected-transition`), never dropped or corrected.
- **Guards are for catastrophes only.** `Permit` refuses a command only where it would wreck a print. Anything else goes to the printer, which answers for itself. Add a guard only with the damage it prevents named beside it.
- **Every limit is a named constant with its unit**: a size, a count, a duration, an age. Nothing waits, grows or retries without one.
- **A broken invariant panics; a bad input is an error.** What the printer or a client sends is input.
- **The core reads no clock and no randomness.** The caller passes the time and the identities in.
- **Tests are fast and the same on every run.** A random test takes its seed from its name and prints it. Each behaviour is tested on a recorded message, on the simulated printer, and on random histories with invariants checked after every step; each decoder has a fuzz target.
- **A fault seen on the real printer becomes a fault of the simulation** (`simulation.Fault`), with the date it was seen.
- **An operation has a name only when its parameters are known.** A named operation's SDCP parameters (`sdcp/parameters.go`) are the ones the printer's own web page sends. A command whose parameters nobody has read stays with `send_command`.
- **The printer's acceptance is not the outcome.** A start is done when the status shows the job at work (`printer.HasStarted`), an upload when the last piece is answered. Say what was seen, never what was sent.
- **The camera serves nothing until asked.** The video URL answers with no bytes until command 386 turns the stream on (seen 2026-12-12), so `camera` sends it before every read.
- **A number from the printer may carry a fraction.** The elapsed seconds do while a print runs (seen 2026-12-12), and one field that fails to decode loses the whole status. Decode a count as a float unless a recorded message from a print shows otherwise.
- **The printer's UDP discovery is not relied on.** It stopped answering on 2026-12-12 while the websocket worked. The session names no mainboard in its first requests and learns the identity from the answers.
- **An estimate is called one.** The printer reports its layer and the head's position; the path between two reports is worked out from the G-code. The page says which is which, and draws no part when it does not have the file.
- **The printer's model is generated.** `web/page/printer.glb` is built by the scripts in `web/printer-model`, in millimetres and the printer's own axes, with the G-code origin at zero. Change it there.
- **What is not measured cannot be fixed.** Everything the shell does to the printer is a span and a metric with its outcome as a label; a new shell package brings its instruments with it.
- **A function fits on a screen** (about 70 lines) and the standard library is preferred to a dependency.

`nix develop -c go test ./sdcp ./printer ./simulation` runs in under a second; `./session` talks to the simulated printer over a real websocket and takes about a second, and is run with `-race`. `CARBONCTL_PRINTER_ADDRESS=<address> go test -run TestLiveReadOnly ./session` reads the real printer with commands that change nothing. `./cmd/carbonctl` runs the whole server against the simulated printer over a websocket, with the command line and MCP over HTTP. A fuzz target runs with `go test ./sdcp -run XXX -fuzz FuzzDecode -fuzztime 30s`.

## Skills

Agent skills live in `skills/`: `carbonctl` is how to use the server, `centauri-carbon` is the printer. Update a skill in the same change that alters an operation, a phase or an outcome it describes. The listener stays on loopback (`errNotLoopback` in `cmd/carbonctl/serve.go`): the API has no sign-in of its own.
