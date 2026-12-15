import assert from "node:assert/strict";
import test from "node:test";
import { sceneOf } from "./page/view.js";

const job = { current_layer: 42, total_layers: 120, progress_percent: 31.5 };
const empty = { height: 0, progress: 0 };

test("waiting and idle clear the stack even with a previous job", () => {
  assert.deepEqual(sceneOf(null), empty);
  assert.deepEqual(sceneOf({ phase: "idle", job }), empty);
});

test("the highlighted layer and progress follow independent readings", () => {
  for (const phase of ["printing", "paused", "stopped", "failed", "complete"]) {
    assert.deepEqual(sceneOf({ phase, job }), { height: 0.35, progress: 0.315 });
  }
  assert.deepEqual(sceneOf({ phase: "complete", job: { ...job, current_layer: 120, progress_percent: 100 } }),
    { height: 1, progress: 1 });
});

test("unknown totals and out-of-range readings keep geometry bounded", () => {
  const scene = (changes) => sceneOf({ phase: "printing", job: { ...job, ...changes } });
  assert.deepEqual(scene({ total_layers: 0 }), { height: 0, progress: 0.315 });
  assert.deepEqual(scene({ current_layer: -1, progress_percent: -5 }), empty);
  assert.deepEqual(scene({ current_layer: 121, progress_percent: 101 }), { height: 1, progress: 1 });
});
