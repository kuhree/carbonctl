import assert from "node:assert/strict";
import test from "node:test";
import { layerSpan } from "./page/follow.js";
import { readGcode } from "./page/gcode.js";
import { drifted, isSteady, played, rateOf, startOf, wholeSeconds } from "./page/replay.js";

const layers = [1, 2, 3, 4].map((layer) => `;LAYER_CHANGE\nG1 Z${layer * 0.2}\n;TYPE:Outer wall\nG1 X${layer % 2 ? 200 : 10} Y10 E1 F60\n`);
const toolpath = readGcode(new TextEncoder().encode(`M83\nG1 X10 Y10 F3000\n${layers.join("")}`));
const begin = (job, speed = 0) => ({ job, ...startOf(toolpath, job), isPlaying: true, speed });

test("a replay ends where the job ended", () => {
  assert.equal(begin({ outcome: "complete", current_layer: 4 }).endSeconds, layerSpan(toolpath, 4).end);
  assert.equal(begin({ outcome: "stopped", current_layer: 2 }).endSeconds, layerSpan(toolpath, 2).end);
});

test("the whole print plays in its time, whatever the frames, then stops", () => {
  for (const frame of [0.016, 0.033, 0.25]) {
    let replay = begin({ outcome: "complete" });
    let passed = 0;
    for (; replay.isPlaying && passed < 2 * wholeSeconds; passed += frame) replay = played(replay, frame);
    assert.equal(replay.seconds, replay.endSeconds);
    assert.ok(Math.abs(passed - wholeSeconds) < 1, `${passed} s`);
    assert.equal(played(replay, 1), replay);
  }
});

test("a short print is never played slower than it was", () => {
  assert.equal(rateOf(0, { startSeconds: 0, endSeconds: 12 }), 1);
  assert.equal(rateOf(10, { startSeconds: 0, endSeconds: 12 }), 10);
  assert.ok(isSteady({ speed: 10, startSeconds: 0, endSeconds: 9000 }));
  assert.ok(!isSteady({ speed: 0, startSeconds: 0, endSeconds: 9000 }));
});

test("the drifting head nears its place and never passes it", () => {
  let at = [0, 0];
  for (let step = 0; step < 100; step++) {
    const next = drifted(at, [100, 50], 0.03);
    assert.ok(next[0] > at[0] && next[0] <= 100);
    at = next;
  }
  assert.ok(at[0] > 99);
});
