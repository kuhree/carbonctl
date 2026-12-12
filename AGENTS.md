# AGENTS.md

carbonctl is an MCP server that lets an assistant watch, pause, resume and stop a real 3D printer (Elegoo Centauri Carbon, OpenCentauri) and nothing else. Go, Nix flake. [`README.md`](README.md) has the tools and the safety design.

## Check

- `nix develop -c go test ./...` while working.
- `nix flake check` before pushing: it builds the package (which runs the tests) and a NixOS VM test of the module.
- `nix fmt -- *.nix` formats the Nix files (bare `nix fmt` reads stdin).

## The rewrite (issue #8)

carbonctl is being rebuilt as a server that owns the printer, with an HTTP API and MCP, the command line and the pages as its clients. New code goes in the packages below; `internal/` and `cmd/` are the old server, which runs until the new one replaces it.

- `sdcp`: the protocol. Requests encode, messages decode. Pure.
- `printer`: the printer's phase, its job and the events between two observations; the few commands carbonctl refuses (`Permit`). Pure.
- `simulation`: a model of the printer for tests, with the faults the real one has shown. `Handle` answers a request frame as the printer would.
- `session`: the one websocket to the printer. It connects and reconnects, matches each reply to its request and hands every message to a handler. Shell: it decides nothing about the printer.
- `store`: the append-only log of events. `Store` is the interface; `File` (JSON lines) and `Memory` are its adapters, and every adapter passes `testStore`. Jobs are derived from the events, never stored beside them.
- `service`: the printer as clients see it. It feeds the session's messages through `printer.Observe` into the store, applies `printer.Permit` before a command, and exposes the state as metrics. Shell: it holds no rule of its own.
- `telemetry`: OpenTelemetry for the process. Traces, metrics and logs go over OTLP to the collector the standard `OTEL_*` variables name; logs also go to standard error.

Rules for new code, in part from TigerBeetle's TigerStyle:

- **A state is written down.** A thing with states is an explicit type with a table of its transitions, as `printer.Phase` and `expectedNext` are. No state is spread over booleans.
- **The printer is the truth.** A message that fits no table is followed and reported (`unknown`, `unexpected-transition`), never dropped or corrected.
- **Guards are for catastrophes only.** `Permit` refuses a command only where it would wreck a print. Anything else goes to the printer, which answers for itself. Add a guard only with the damage it prevents named beside it.
- **Every limit is a named constant with its unit**: a size, a count, a duration, an age. Nothing waits, grows or retries without one.
- **A broken invariant panics; a bad input is an error.** What the printer or a client sends is input.
- **The core reads no clock and no randomness.** The caller passes the time and the identities in.
- **Tests are fast and the same on every run.** A random test takes its seed from its name and prints it. Each behaviour is tested on a recorded message, on the simulated printer, and on random histories with invariants checked after every step; each decoder has a fuzz target.
- **A fault seen on the real printer becomes a fault of the simulation** (`simulation.Fault`), with the date it was seen.
- **What is not measured cannot be fixed.** Everything the shell does to the printer is a span and a metric with its outcome as a label; a new shell package brings its instruments with it.
- **A function fits on a screen** (about 70 lines) and the standard library is preferred to a dependency.

`nix develop -c go test ./sdcp ./printer ./simulation` runs in under a second; `./session` talks to the simulated printer over a real websocket and takes about a second, and is run with `-race`. `CARBONCTL_PRINTER_ADDRESS=<address> go test -run TestLiveReadOnly ./session` reads the real printer with commands that change nothing. A fuzz target runs with `go test ./sdcp -run XXX -fuzz FuzzDecode -fuzztime 30s`.

## Laws of the old server

- Only `internal/control.Manager` may change the printer, and only through
  `printer.Commander.Send`, which allowlists SDCP commands 129/130/131.
  Read-only queries (320/321, history) go through `printer.Querier`, a separate
  allowlist; never add a command to both, and never add a mutation to `Querier`.
- A command goes out only if `Manager` re-read the status just before sending
  and the same task is still printing or paused. Keep that recheck.
- `internal/state.Store` is the only source of truth for printer status. Write
  through it; don't cache status elsewhere.
- The HTTP listener stays loopback-only (`server.ErrNonLoopback` in
  `cmd/carbonctl/main.go`). Never widen it.
- Agent skills live in `skills/`. `carbonctl` is the server.
  `centauri-carbon` is the printer. Update a skill when a tool, state,
  or outcome changes. The allowlist and the recheck stay in this repo.
  Do not add a second control path to a skill. The one exception is
  uploading and starting a print the owner approved (`centauri-carbon`).
