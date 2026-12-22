import assert from "node:assert/strict";
import test from "node:test";
import { approach, beadsBefore, carried, carryMaximumSeconds, follow, moveAt, placeAt } from "./page/follow.js";
import { readGcode } from "./page/gcode.js";

// Two layers of a comb: long lines, 10 mm apart in time by one second.
const comb = (number) => `;LAYER_CHANGE\nG1 Z${number * 0.2}\n${Array.from({ length: 20 }, (_, row) =>
  `G1 X${row % 2 ? 10 : 60} Y${20 + row} E1 F3000\nG1 Y${21 + row} E0.1\n`).join("")}`;
const toolpath = readGcode(new TextEncoder().encode(`M83\nG1 X10 Y20 Z0.2 F3000\n${comb(1)}${comb(2)}`));
const end = toolpath.times.at(-1);
const layerAt = (move) => (move >= toolpath.layerMoves[2] ? 2 : 1);

const readingAt = (seconds, atSeconds, changes = {}) => {
  const { move, position } = placeAt(toolpath, seconds);
  return { layer: layerAt(move), x: position[0], y: position[1], speedPercent: 100, isMoving: true, atSeconds, layerAgeSeconds: -1, ...changes };
};

test("the head is followed through both layers from sparse readings", () => {
  let track = null;
  for (let seconds = 2; seconds < end - 1; seconds += 1.7) {
    track = follow(track, toolpath, readingAt(seconds, seconds));
    assert.ok(track.isOnPath);
    assert.ok(Math.abs(track.seconds - seconds) < 0.05, `at ${seconds} the track says ${track.seconds}`);
  }
});

test("a page opened in the middle of a layer starts from the layer's age", () => {
  const start = toolpath.times[toolpath.layerMoves[2] - 1];
  const track = follow(null, toolpath, readingAt(start + 9, 500, { layerAgeSeconds: 9 }));
  assert.ok(Math.abs(track.seconds - (start + 9)) < 0.05);
});

test("a head away from the path is said to be off it", () => {
  const track = follow(null, toolpath, readingAt(4, 4, { x: 202, y: 264.5 }));
  assert.equal(track.isOnPath, false);
});

test("between readings the head moves at the print's speed, then waits", () => {
  const track = follow(null, toolpath, readingAt(3, 100, { speedPercent: 50, layerAgeSeconds: 6 }));
  assert.ok(Math.abs(carried(track, 102) - carried(track, 100) - 1) < 1e-6);
  assert.equal(carried(track, 100 + carryMaximumSeconds), carried(track, 1000));
  const paused = follow(track, toolpath, { ...readingAt(3, 101), isMoving: false });
  assert.equal(carried(paused, 200), paused.seconds);
});

test("the head is never carried past the layer the printer reports", () => {
  const last = toolpath.times[toolpath.layerMoves[2] - 1];
  const track = follow(null, toolpath, readingAt(last - 0.2, 0, { layer: 1, layerAgeSeconds: last }));
  assert.ok(carried(track, 4) <= last + 1e-6);
});

test("a layer the file does not have is taken as the nearest it has", () => {
  assert.equal(follow(null, toolpath, readingAt(end, 0, { layer: 3 })).layer, 2);
});

test("a small correction is caught up with and a large one is a jump", () => {
  assert.equal(approach(10, 10.5, 0.1, 1), 10.3);
  assert.equal(approach(10, 9.9, 0.1, 1), 9.9);
  assert.equal(approach(10, 60, 0.1, 1), 60);
  assert.equal(approach(-1, 3, 0.1, 1), 3);
});

test("moves and beads are found at the edges", () => {
  assert.equal(moveAt(toolpath.times, -5), 0);
  assert.equal(moveAt(toolpath.times, end + 5), toolpath.times.length - 1);
  assert.equal(beadsBefore(toolpath.shell, 0), 0);
  assert.equal(beadsBefore(toolpath.shell, 1e9), toolpath.shell.moves.length);
});
