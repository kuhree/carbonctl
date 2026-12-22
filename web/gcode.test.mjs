import assert from "node:assert/strict";
import test from "node:test";
import { arcPoints, beadBytes, beadOffsetMillimetres, beadUnitsPerMillimetre, durationOf, readGcode, stretch } from "./page/gcode.js";

const bytes = (text) => new TextEncoder().encode(text);
const layer = (number, body, z = number * 0.2) => `;LAYER_CHANGE
;Z:${z}
;HEIGHT:0.2
G92 E0
SET_PRINT_STATS_INFO TOTAL_LAYER=9 CURRENT_LAYER=${number}
G1 Z${z}
${body}`;
const square = `;TYPE:Outer wall
;WIDTH:0.42
G1 X10 Y10 F9000
G1 X20 Y10 E1 F3000
G1 X20 Y20 E1
G1 X10 Y20 E1
G1 X10 Y10 E1
`;
const part = (count) => `M83
SET_PRINT_STATS_INFO TOTAL_LAYER=9 CURRENT_LAYER=0
G1 X0 Y0 Z0.3 F6000
G1 X50 E5 ; the first line, before the part
${Array.from({ length: count }, (_, index) => layer(index + 1, square)).join("")}`;

const beadAt = (run, bead) => {
  const at = (bead * beadBytes) / 2;
  const place = (word) => word / beadUnitsPerMillimetre - beadOffsetMillimetres;
  const words = run.beads.subarray(at, at + 8);
  return { from: [place(words[0]), place(words[1])], to: [place(words[2]), place(words[3])], width: words[6] & 255, feature: words[7] & 255, tool: words[7] >> 8 };
};

test("layers follow the printer's own count and what comes first is not the part", () => {
  const toolpath = readGcode(bytes(part(3)));
  assert.equal(toolpath.layerCount, 3);
  assert.deepEqual([...toolpath.layerHeights].map((height) => Number(height.toFixed(2))), [0, 0.2, 0.4, 0.6]);
  assert.deepEqual([...toolpath.shell.layerStarts], [0, 1, 5, 9, 13]);
  assert.deepEqual(toolpath.bounds.lowest, [10, 10, 0]);
  assert.deepEqual(toolpath.bounds.highest.map((value) => Number(value.toFixed(2))), [20, 20, 0.6]);
  assert.deepEqual(toolpath.features, ["other", "outer-wall"]);
});

test("a file without the printer's count uses the slicer's layer marks", () => {
  const text = part(3).replace(/SET_PRINT_STATS_INFO.*\n/g, "");
  assert.equal(readGcode(bytes(text)).layerCount, 3);
});

test("a bead keeps its ends, width, feature and tool", () => {
  const toolpath = readGcode(bytes(part(1).replace(";TYPE:Outer wall", "T2\n;TYPE:Outer wall")));
  const bead = beadAt(toolpath.shell, 1);
  assert.deepEqual(bead, { from: [10, 10], to: [20, 10], width: 42, feature: 1, tool: 2 });
  assert.deepEqual(toolpath.tools, [0, 2]);
});

test("absolute and relative extrusion give the same beads, and a retraction none", () => {
  const relative = "M83\n;LAYER_CHANGE\nG1 X10 Y0 E1 F600\nG1 E-0.8\nG1 X20 Y5\nG1 E0.8\nG1 X30 Y5 E1\n";
  const absolute = "M82\n;LAYER_CHANGE\nG1 X10 Y0 E1 F600\nG1 E0.2\nG1 X20 Y5\nG1 E1\nG1 X30 Y5 E2\n";
  const [first, second] = [relative, absolute].map((text) => readGcode(bytes(text)));
  assert.equal(first.beadCount, 2);
  assert.deepEqual([...first.shell.beads], [...second.shell.beads]);
});

test("a straight run cut into pieces is one bead that ends where the run ends", () => {
  const toolpath = readGcode(bytes("M83\n;LAYER_CHANGE\nG1 X1 Y0 E1 F600\nG1 X2 E1\nG1 X3 E1\nG1 X3 Y5 E1\n"));
  assert.equal(toolpath.beadCount, 2);
  assert.deepEqual(beadAt(toolpath.shell, 0).to, [3, 0]);
  assert.deepEqual([...toolpath.points.subarray(0, 3)], [3, 0, 0]);
});

test("arcs keep their radius, their direction and their end", () => {
  const quarter = arcPoints(10, 0, 0, 10, -10, 0, false);
  assert.deepEqual(quarter.slice(-2), [0, 10]);
  for (let at = 0; at < quarter.length; at += 2) assert.ok(Math.abs(Math.hypot(quarter[at], quarter[at + 1]) - 10) < 1e-9);
  assert.ok(quarter.every((value) => value > -1e-9));
  assert.ok(arcPoints(10, 0, 0, 10, -10, 0, true).some((value) => value < -9), "clockwise goes the long way");
  const circle = arcPoints(1, 0, 1, 0, -1, 0, false);
  assert.ok(Math.min(...circle.filter((_, at) => at % 2 === 0)) < -0.99, "the same start and end is a whole circle");
});

test("what is buried goes to the inside run and what stays open does not", () => {
  const filled = `${square};TYPE:Sparse infill\nG1 X11 Y15 F9000\nG1 X19 Y15 E1 F6000\n`;
  const text = `M83\n${Array.from({ length: 8 }, (_, index) => layer(index + 1, filled)).join("")}`;
  const toolpath = readGcode(bytes(text));
  assert.deepEqual([...toolpath.inside.layerStarts], [0, 0, 1, 2, 3, 4, 4, 4, 4, 4]);
  assert.equal(toolpath.shell.moves.length + toolpath.inside.moves.length, toolpath.beadCount);
});

test("times are stretched to the slicer's marks", () => {
  const times = Float64Array.from([10, 20, 30, 40]);
  assert.deepEqual([...stretch(times, [[1, 90], [3, 20]], 100)], [10, 45, 80, 100]);
  assert.deepEqual([...stretch(times, [[1, 90], [2, 20], [3, 0]], 100)], [10, 80, 90, 100], "what is laid after the last mark has its time");
  assert.deepEqual([...stretch(times, [], 100)], [10, 20, 30, 40]);
  assert.equal(durationOf("1d 2h 3m 4s"), 93784);
});

test("a file that lays nothing is no toolpath", () => {
  for (const text of ["", "PK\u0003\u0004 not gcode", "G28\nM104 S200\n", ";LAYER_CHANGE\nG1 X1 Y1\n"]) assert.equal(readGcode(bytes(text)), null);
});

test("damaged lines are passed over", () => {
  const text = `${part(2)}\nG1 X Y E\nG1\nG9999 X1\nT99\nM73 P R\n;TYPE:\nG1 X..5\nG2 I J\nSET_PRINT_STATS_INFO CURRENT_LAYER=999999`;
  assert.equal(readGcode(bytes(text)).layerCount, 2);
});
