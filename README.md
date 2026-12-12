# carbonctl

The server that owns an Elegoo Centauri Carbon 3D printer. It holds the one
connection to the printer, records what the printer does, and serves all of it
over a plain HTTP API. Everything else is a client of that API.

```mermaid
flowchart LR
  M[MCP tools<br/>assistants] --> A
  L[Command line] --> A
  W[Pages] --> A
  A[HTTP API<br/>openapi.json] --> S[carbonctl server]
  S -->|WebSocket, SDCP| P[Printer]
  S --> E[(Event log)]
  S -->|OTLP| T[Traces, metrics, logs]
```

## Use

```sh
carbonctl serve --printer 192.168.1.50   # the server, on 127.0.0.1:9086
carbonctl help                            # every operation
carbonctl get-status
carbonctl stream-events                   # follow the printer as it changes
carbonctl send-command --command 258 --parameters '{"Url":"/local"}'
```

Each operation of the API has one identity, and that is its name everywhere:
`get_status` is `GET /status`, the MCP tool `carbonctl_get_status` and the
command `carbonctl get-status`. The API describes itself at `/openapi.json`
and `/docs`; MCP is at `/mcp`.

`send_command` sends any SDCP command, so nothing the printer can do is out of
reach. carbonctl refuses a command only where it would wreck a running print:
moving or homing an axis, or starting a second print. Everything else goes to
the printer, which answers for itself.

## Skills

```sh
npx skills add kuhree/carbonctl
```

`carbonctl` is how an agent uses the server. `centauri-carbon` is the printer:
its phases and when a pause is not a stop.

## Run on NixOS

`nixosModules.default` runs the server sandboxed: it may reach the printer and
this machine, nothing else.

```nix
services.carbonctl = {
  enable = true;
  printer = "192.168.1.50";
  telemetryEndpoint = "http://127.0.0.1:4318";
};
```

## Develop

`nix develop`, then `go test ./...`. The tests run the whole server against a
simulated printer; none needs the real one. `nix flake check` builds the
package and a NixOS VM test of the module. The rules are in
[AGENTS.md](AGENTS.md).
