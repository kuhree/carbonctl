# AGENTS.md

carbonctl is the server that owns one 3D printer (Elegoo Centauri Carbon): it holds the only connection to it, records what it does, and serves it over an HTTP API. MCP, the command line and the pages are clients of that API. Go, Nix flake. [`README.md`](README.md) shows the parts.

## Check

- `nix develop -c go test ./...` while working.
- `nix flake check` before pushing: it builds the package (which runs the tests) and a NixOS VM test of the module.
- `nix fmt -- *.nix` formats the Nix files (bare `nix fmt` reads stdin).

## The parts

The core is pure and the shell is thin: a package either decides (no clock, no socket) or does input and output (no rule).

- `sdcp`: the protocol. Requests encode, messages decode. Pure.
- `printer`: the printer's phase, its job and the events between two observations; the few commands carbonctl refuses (`Permit`). Pure.
- `simulation`: a model of the printer for tests, with the faults the real one has shown. `Handle` answers a request frame as the printer would.
- `session`: the one websocket to the printer. It connects and reconnects, matches each reply to its request and hands every message to a handler. Shell: it decides nothing about the printer.
- `store`: the append-only log of events. `Store` is the interface; `File` (JSON lines) and `Memory` are its adapters, and every adapter passes `testStore`. Jobs are derived from the events, never stored beside them.
- `service`: the printer as clients see it. It feeds the session's messages through `printer.Observe` into the store, applies `printer.Permit` before a command, and exposes the state as metrics. Shell: it holds no rule of its own.
- `api`: the HTTP API, plain JSON, registered with huma. `openapi.json` is generated from the registered operations and committed; a test fails when the two differ, and `go test ./api -update` rewrites it. An operation's identity (`get_status`) is its name everywhere: the MCP tool `carbonctl_get_status`, the command `carbonctl get-status`.
- `client`: calls the API from the OpenAPI document alone. It knows no operation by name. Pure, but for `Call`.
- `mcp`: one MCP tool for each operation the document lists, through `client`.
- `cmd/carbonctl`: `serve` joins the parts; every other command is one operation, through `client`.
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
- **The printer's UDP discovery is not relied on.** It stopped answering on 2026-12-12 while the websocket worked. The session names no mainboard in its first requests and learns the identity from the answers.
- **What is not measured cannot be fixed.** Everything the shell does to the printer is a span and a metric with its outcome as a label; a new shell package brings its instruments with it.
- **A function fits on a screen** (about 70 lines) and the standard library is preferred to a dependency.

`nix develop -c go test ./sdcp ./printer ./simulation` runs in under a second; `./session` talks to the simulated printer over a real websocket and takes about a second, and is run with `-race`. `CARBONCTL_PRINTER_ADDRESS=<address> go test -run TestLiveReadOnly ./session` reads the real printer with commands that change nothing. `./cmd/carbonctl` runs the whole server against the simulated printer over a websocket, with the command line and MCP over HTTP. A fuzz target runs with `go test ./sdcp -run XXX -fuzz FuzzDecode -fuzztime 30s`.

## Skills

Agent skills live in `skills/`: `carbonctl` is how to use the server, `centauri-carbon` is the printer. Update a skill in the same change that alters an operation, a phase or an outcome it describes. The listener stays on loopback (`errNotLoopback` in `cmd/carbonctl/serve.go`): the API has no sign-in of its own.
