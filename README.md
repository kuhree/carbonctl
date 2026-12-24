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
  S -->|WebSocket, SDCP<br/>upload, camera| P[Printer]
  S --> E[(Event log)]
  S -->|OTLP| T[Traces, metrics, logs]
```

## Use

```sh
carbonctl serve --printer 192.168.1.50   # the server, on 127.0.0.1:9086
carbonctl help                            # every operation
carbonctl get-status
carbonctl upload-file --name part.gcode --file part.gcode
carbonctl start --filename part.gcode     # answers once the job is at work
carbonctl wait                            # one line for each change, until the job ends
carbonctl get-snapshot --output chamber.jpg
carbonctl get-gcode --path part.gcode     # the file's text, on standard output
carbonctl watch                           # the printer on a full-screen terminal page
carbonctl send-command --command 258 --parameters '{"Url":"/local"}'
```

Each operation of the API has one identity, and that is its name everywhere:
`get_status` is `GET /status`, the MCP tool `carbonctl_get_status` and the
command `carbonctl get-status`. The API describes itself at `/openapi.json`
and `/docs`; MCP is at `/mcp`.

The server's own address, <http://127.0.0.1:9086/>, is the page: what the
printer is doing, its temperatures and events, and the controls the API
offers. `carbonctl watch` shows the same status in a terminal and redraws as
it changes; piped, it prints one line for each change.

In Files, choose a picture to turn the planned part by dragging or using
arrow keys. The dimensions are the span of the extrusion paths, including
supports, not the finished part's exact size. Download is in the preview;
Start stays outside and asks for confirmation. Jobs use saved pictures.

`get-thumbnail --path part.gcode` returns the slicer's PNG or a projection
of the layers (up to 64 MiB of G-code). The server caches 128 pictures by
content. It reads missing files only while idle, one at a time at up to
512 KiB/s, and keeps up to 512 MiB compressed. Refresh Files once idle if
a picture was unavailable. A print started elsewhere may not have a saved
copy until the printer returns to idle.

In a UTF-8 terminal, watch draws the planned extrusion on the reported layer
from the server's saved G-code. The diamond marks the reported nozzle position
when it is in view, not an estimate of how much has printed. With no print
underway it opens the layer with the longest extrusion path of the last
job, or lists recent jobs if its file is unavailable. The read-only keys are:

- `h` / `l`: previous / next layer. The top line still follows the printer.
- `k` / `j`: older / newer job among the last 50.
- `f`: follow the latest job and layer again. `q` or Ctrl-C: quit.

Watch never fetches files from the printer. A preview needs a saved copy
with `;LAYER_CHANGE` markers and supported extrusion moves (G1 or I/J arcs).
Without one, the status and events still work. Set `NO_COLOR=1` for monochrome.

The print job, the files, the history, the camera, the feeder's filament and
the machine's settings have operations of their own. `send_command` sends any
other SDCP command, so nothing the printer can do is out of reach. carbonctl refuses a command only where it would wreck a running print:
moving or homing an axis, or starting a second print. Everything else goes to
the printer, which answers for itself.

## Skills

```sh
npx skills add kuhree/carbonctl
```

`carbonctl` is how an agent uses the server. `centauri-carbon` is the printer:
its phases and when a pause is not a stop.

## Who it answers

The API has no sign-in, so it listens on loopback only. It answers requests
for a loopback name or one given with `--allowed-host`, and refuses a browser's
request from any page but its own.

## Run on NixOS

`nixosModules.default` runs the server sandboxed: it may reach the printer and
this machine, nothing else.

```nix
services.carbonctl = {
  enable = true;
  printer = "192.168.1.50";
  allowedHosts = [ "print.example.com" ]; # the name a proxy serves it under
  telemetryEndpoint = "http://127.0.0.1:4318";
};
```

## Develop

`nix develop`, then `go test ./...`. The tests run the whole server against a
simulated printer; none needs the real one. `nix flake check` builds the
package. The rules are in
[AGENTS.md](AGENTS.md).
