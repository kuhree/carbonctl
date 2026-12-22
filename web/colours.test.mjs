import assert from "node:assert/strict";
import test from "node:test";
import { legendOf, lookOf, paints, paletteSize } from "./page/colours.js";
import { beadAt, layerSpan, placeAt } from "./page/follow.js";
import { features, readGcode } from "./page/gcode.js";

const toolpath = readGcode(new TextEncoder().encode(`M83
G1 X10 Y10 F6000
;LAYER_CHANGE
G1 Z0.2
;TYPE:Outer wall
G1 X20 Y10 E1 F3000
;TYPE:Sparse infill
T1
G1 X20 Y20 E1 F12000
G1 X30 Y30 F30000
;LAYER_CHANGE
G1 Z0.4
;TYPE:Top surface
G1 X10 Y30 E1 F1500
; filament_colour = #112233;#445566FF
`));

test("every feature has a colour and a name", () => {
  assert.ok(features.length <= paletteSize);
  const { entries } = legendOf("feature", { ...toolpath, features });
  assert.equal(new Set(entries.map(({ colour }) => colour)).size, features.length);
  assert.equal(new Set(entries.map(({ name }) => name)).size, features.length);
});

test("the legend holds what the file has, and nothing for one filament", () => {
  assert.deepEqual(legendOf("feature", toolpath).entries.map(({ key }) => key), ["outer-wall", "top", "sparse-infill"]);
  assert.deepEqual(legendOf("filament", toolpath).entries.map(({ colour }) => colour), ["#112233", "#445566"]);
  assert.deepEqual(legendOf("filament", { ...toolpath, tools: [0] }).entries, []);
  assert.equal(legendOf("speed", toolpath).ramp.highest, "200 mm/s");
  for (const paint of paints) assert.deepEqual(legendOf(paint, null), { entries: [], ramp: null });
});

test("the look names its paint and holds only real colours", () => {
  for (const [index, paint] of paints.entries()) {
    const look = lookOf(paint, toolpath);
    assert.equal(look.paint, index);
    assert.ok([...look.palette, ...look.ramp].every((value) => value >= 0 && value <= 1));
  }
});

test("the line being laid has the file's type and speed, and a travel keeps the one before", () => {
  const at = (seconds) => { const { feature, speed } = beadAt(toolpath, placeAt(toolpath, seconds).move); return [feature, speed]; };
  const [first, second] = [layerSpan(toolpath, 1), layerSpan(toolpath, 2)];
  assert.deepEqual(at(first.end), ["sparse-infill", 200]);
  assert.deepEqual(at(second.end), ["top", 25]);
  assert.equal(beadAt(toolpath, 0), null);
});
