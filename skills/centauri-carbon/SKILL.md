---
name: centauri-carbon
description: The Elegoo Centauri Carbon as carbonctl reports it. Use when reading the printer's phase, deciding whether to pause, resume or stop, or explaining what the printer is doing.
license: MIT
compatibility: Elegoo Centauri Carbon. Act through carbonctl.
metadata:
  author: kuhree
---

# Centauri Carbon

Act on this printer through carbonctl only; load that skill to reach it.

## Read the phase

`phase` is carbonctl's reading of the printer's own codes, which the status also carries (`machine_states`, `print_status`).

| phase | meaning | what can be sent |
|---|---|---|
| idle | nothing is running | a print can be started |
| preparing | may be checking, homing, leveling or heating; `preparation_stalled` reports a hang even after a stop on the screen | pause, or stop with the owner's word |
| printing | layers are going down, or the last one is down and the printer is finishing: it stays at 95 % for about a minute and a half before `complete` | pause, or stop with the owner's word |
| feeding | the feeder is loading or unloading filament mid-job | wait |
| pausing, resuming, stopping | a command was accepted and is not finished | wait, then read again |
| paused | the job is held | resume, or stop with the owner's word |
| complete, stopped | the job ended; the printer keeps its last numbers | a print can be started |
| failed | the printer reports a failure | clear the error when `error_number` is not 0; otherwise a print can be started |
| busy | the printer is working outside a print: calibration, a file transfer, a test | wait |
| unknown | carbonctl has not heard from the printer, or does not know the code | send nothing; report the codes |

A filename, a layer count or a progress figure can remain after a job ends. The phase says whether it is running.

After a file transfer the phase reads `stopped` for under a second and then `idle`: that is the printer's word for the transfer's end, and no job stopped. A job's end is a `job-ended` event.

`failed` comes with `error_number`: report it.

## Temperatures

Each of nozzle, bed and chamber has `current_celsius` and `target_celsius`. A target is not a reading. A target of 0 means the heater is off.

## Camera

`get_snapshot` shows the chamber. A picture is the check for what numbers cannot say: whether the first layer stuck, whether the part came loose, whether filament is piling on the nozzle. With the light off the picture is nearly black (`is_light_on`; `set_machine_settings` turns the light on).

## Feeder

`has_feeder` says whether the CANVAS feeder is attached. `get_materials` lists its trays with the filament in each; a single colour uses the active tray. Multi-colour is unproven here and needs an explicit tray per colour.

## Pause is not stop

Pause parks the head and keeps the heat: the job can go on. Stop ends the job and cannot be undone. When a print looks wrong, pause and ask; stop only on the owner's word.
