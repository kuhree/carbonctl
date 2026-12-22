import assert from "node:assert/strict";
import test from "node:test";
import { readGcode } from "./page/gcode.js";
import { modelFacts } from "./page/view.js";
import { pathOf } from "./page/operations.js";

test("the slicer's estimate is distinct from replay timing", () => {
  const read = (extra) => readGcode(new TextEncoder().encode("M83\n;LAYER_CHANGE\nG1 Z0.2\nG1 X10 E1\nG1 Y20 E1\n" + extra));
  const bare = read("");
  assert.ok(bare.totalSeconds > 0);
  assert.deepEqual(modelFacts(bare), [["Path span (mm)", "10.0 × 20.0 × 0.2"], ["Layers", 1]]);
  const full = read("; filament_type = PLA\n; filament used [g] = 5; total filament used [g] = 5\n; estimated printing time (normal mode) = 1h 3m");
  assert.deepEqual(modelFacts(full).slice(1, 3), [["Est. time", "1 h 03 min"], ["Filament", "PLA · 5 g"]]);
});

test("the picture and model refer to the same version even with punctuation in the name", () => {
  const file = {path: "/local/a #&?.gcode", size_bytes: 31, created_at: "2026-12-01T01:20:00Z"};
  for (const operation of ["get_thumbnail", "get_gcode"]) {
    const query = new URLSearchParams(pathOf(operation, {file}).split("?")[1]);
    assert.equal(query.get("path"), file.path);
    assert.equal(query.get("size_bytes"), "31");
    assert.equal(query.get("created_at"), file.created_at);
    assert.equal(query.has("at"), false);
  }
});
