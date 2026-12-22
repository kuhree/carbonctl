import assert from "node:assert/strict";
import test from "node:test";
import { viewOfStatus } from "./page/view.js";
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
