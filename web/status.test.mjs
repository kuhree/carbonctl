import assert from "node:assert/strict";
import test from "node:test";
import { describeMaterials, formatClock, problemDetail, sortAndFilterFiles, viewOfStatus, visibleFiles } from "./page/view.js";
import { stageOf } from "./page/scene.js";

test("a start does not inherit the last print, even when the printer stalls", () => {
  const status = { is_connected: true, phase: "preparing", job: { outcome: "complete", current_layer: 32 }, starting_filename: "part.gcode" };
  const view = () => viewOfStatus(status, 0, new Date(0));
  assert.equal(stageOf(status.phase, status.job), "none");
  assert.equal(view().job, null);
  assert.equal(view().startingFilename, "part.gcode");
  assert.equal(view().note, "");
});

test("a stale report still offers pause and stop but not resume", () => {
  const status = { is_connected: true, phase: "paused", age_seconds: 60 };
  assert.deepEqual(viewOfStatus(status, 0, new Date(0)).actions, ["pause", "stop"]);
});

test("idle and ended phases offer no print actions when live", () => {
  for (const phase of ["idle", "complete", "stopped", "failed", "stopping"]) {
    const status = { is_connected: true, phase };
    assert.deepEqual(viewOfStatus(status, 0, new Date(0)).actions, []);
  }
  assert.deepEqual(viewOfStatus({ is_connected: true, phase: "printing" }, 0, new Date(0)).actions, ["pause", "stop"]);
  assert.deepEqual(viewOfStatus({ is_connected: true, phase: "paused" }, 0, new Date(0)).actions, ["resume", "stop"]);
});

test("multiple safety notes stay visible together with semantic tones", () => {
  const status = {
    is_connected: true,
    phase: "preparing",
    restart_reason: "a Home did not finish within 3 minutes; the printer needs a restart",
    stop_note: "Stopping after leveling, about 6 min left",
    held_note: "Homing needs 140 °C; turning off when it finishes",
  };
  const view = viewOfStatus(status, 0, new Date(0));
  assert.equal(view.notes.length, 3);
  assert.equal(view.notes[0].tone, "bad");
  assert.match(view.notes[0].text, /^A Home did not finish/);
  assert.equal(view.notes[1].tone, "held");
  assert.equal(view.notes[2].tone, "held");
});

test("files sort newest first and filter case-insensitively", () => {
  const files = [
    { name: "older.gcode", created_at: "2026-12-20T10:00:00Z" },
    { name: "folder", is_folder: true, created_at: "2026-12-22T10:00:00Z" },
    { name: "Gridfinity-Bin.gcode", created_at: "2026-12-22T10:00:00Z" },
  ];
  assert.deepEqual(
    sortAndFilterFiles(files, "").map((f) => f.name),
    ["Gridfinity-Bin.gcode", "older.gcode"],
  );
  assert.deepEqual(
    sortAndFilterFiles(files, "grid").map((f) => f.name),
    ["Gridfinity-Bin.gcode"],
  );
});

test("materials respect tray state rather than stale names", () => {
  const trays = describeMaterials({
    feeders: [
      {
        trays: [
          { tray_id: 0, state: "in-use", is_active: true, filament_name: "PLA Basic", color: "#FFFFFF" },
          { tray_id: 1, state: "not-loaded", is_active: false, filament_name: "Old PETG", color: "#FF0000" },
        ],
      },
    ],
  });
  assert.equal(trays.length, 2);
  assert.equal(trays[0].label, "PLA Basic");
  assert.equal(trays[0].stateText, "In use");
  assert.equal(trays[0].color, "#FFFFFF");
  assert.equal(trays[1].label, "Empty");
  assert.equal(trays[1].color, null);
});

test("problemDetail cleans internal package prefixes", () => {
  const body = JSON.stringify({ detail: "session: the printer is not connected" });
  assert.equal(problemDetail(503, body), "The printer is not connected");
});

test("waiting for an earlier home surfaces stop and disables starting another print", () => {
  const finishing = viewOfStatus(
    { is_connected: true, phase: "idle", home_note: "Finishing an earlier home first, about 1 min" },
    0,
    new Date(0),
  );
  assert.equal(finishing.isFinishingHome, true);
  assert.equal(finishing.phaseTitle, "Finishing home");
  assert.equal(finishing.tone, "held");
  assert.deepEqual(finishing.actions, ["stop"]);
  assert.equal(finishing.canStart, false);
  assert.equal(finishing.canMove, false);
  assert.equal(finishing.notes[0].text, "Finishing an earlier home first, about 1 min");

  const stuck = viewOfStatus(
    { is_connected: true, phase: "idle", home_note: "A Home is stuck; the next start or Home finishes it first" },
    0,
    new Date(0),
  );
  assert.equal(stuck.isFinishingHome, false);
  assert.equal(stuck.canStart, true);
  assert.deepEqual(stuck.actions, []);
  assert.equal(stuck.notes[0].tone, "held");
});

test("phone file list shows newest 8 until expanded, while filter searches all files", () => {
  const files = Array.from({ length: 22 }, (_, index) => ({
    name: index === 0 ? "needle-part.gcode" : `part-${index}.gcode`,
    created_at: new Date(Date.UTC(2026, 11, 1 + index)).toISOString(),
  }));
  const collapsed = visibleFiles(files, "", { isDesktop: false, showAll: false, mobileLimit: 8 });
  assert.equal(collapsed.shown.length, 8);
  assert.equal(collapsed.total, 22);
  assert.equal(collapsed.hiddenCount, 14);

  const filtered = visibleFiles(files, "needle", { isDesktop: false, showAll: false, mobileLimit: 8 });
  assert.equal(filtered.shown.length, 1);
  assert.equal(filtered.shown[0].name, "needle-part.gcode");
  assert.equal(filtered.hiddenCount, 0);

  const expanded = visibleFiles(files, "", { isDesktop: false, showAll: true, mobileLimit: 8 });
  assert.equal(expanded.shown.length, 22);
  assert.equal(expanded.hiddenCount, 0);

  const desktop = visibleFiles(files, "", { isDesktop: true, showAll: false, mobileLimit: 8 });
  assert.equal(desktop.shown.length, 22);
  assert.equal(desktop.hiddenCount, 0);
});

test("formatClock omits a leading zero on single-digit hours", () => {
  const rendered = formatClock(new Date(2026, 11, 22, 7, 43));
  assert.match(rendered, /^7:43/);
});
