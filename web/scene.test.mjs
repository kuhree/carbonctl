import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import test from "node:test";
import { Preview } from "./page/preview.js";
import { zoomBy } from "./page/camera-controls.js";
import { cameraOf } from "./page/camera.js";
import { placeAt } from "./page/follow.js";
import { readGcode } from "./page/gcode.js";
import { readModel } from "./page/glb.js";
import { laidUpTo, layerOf, leash, movingPartsFor, orbitFor, stageOf, stillPartsFor, stretchesOf, views } from "./page/scene.js";

const job = { current_layer: 2, total_layers: 5 };
const square = "G1 X20 Y10 E1\nG1 X20 Y20 E1\nG1 X10 Y20 E1\nG1 X10 Y10 E1\n";
const toolpath = readGcode(new TextEncoder().encode(
  `M83\nG1 X10 Y10 F3000\n${[1, 2, 3, 4, 5].map((layer) => `;LAYER_CHANGE\nG1 Z${layer * 0.2}\n;TYPE:Outer wall\n${square}`).join("")}`,
));
const drawn = (stretches) => stretches.reduce((sum, { from, to }) => sum + Math.max(0, to - from), 0);

test("the stage says how much of the part to draw", () => {
  const expected = { idle: "none", unknown: "none", preparing: "printing", printing: "printing", paused: "printing", feeding: "printing", complete: "whole", stopped: "ended", failed: "ended" };
  for (const [phase, stage] of Object.entries(expected)) assert.equal(stageOf(phase, job), stage, phase);
  assert.equal(stageOf("printing", null), "none");
  assert.equal(stageOf("printing", { ...job, current_layer: 0 }), "waiting");
});

test("each stage lays the part up to its own place", () => {
  const laidLayer = (stage) => layerOf(toolpath, placeAt(toolpath, laidUpTo(stage, toolpath, job, 0)).move);
  assert.equal(laidLayer("whole"), 5);
  assert.equal(laidLayer("ended"), 2);
  assert.equal(laidUpTo("waiting", toolpath, job, 9), 0);
  assert.equal(laidUpTo("printing", toolpath, job, 9), 9);
});

test("a bead is either laid, being laid or still to come", () => {
  const all = toolpath.beadCount;
  for (let seconds = 0; seconds <= toolpath.times.at(-1); seconds += 0.13) {
    const place = placeAt(toolpath, seconds);
    const cut = stretchesOf(toolpath, place, layerOf(toolpath, place.move));
    const partly = cut.moving.filter(({ lastPart }) => lastPart !== undefined).length;
    assert.equal(drawn(cut.still) + drawn(cut.moving) + drawn(cut.ghost), all + partly, `at ${seconds}`);
  }
});

test("the printer is open on the sides that face the viewer", () => {
  const skinsFrom = (yaw) => {
    const { back } = cameraOf({ yaw, pitch: 0.4, distance: 1000, target: [0, 0, 0] }, 1.6);
    return stillPartsFor(back, "printer", []).map(({ name }) => name).filter((name) => name.startsWith("panel_"));
  };
  assert.deepEqual(skinsFrom(-0.5), ["panel_right", "panel_back", "panel_floor"]);
  assert.deepEqual(skinsFrom(0.5), ["panel_left", "panel_back", "panel_floor"]);
});

test("the head moves across, the beam back and forth, the bed down", () => {
  const offsets = Object.fromEntries(movingPartsFor([30, 40], 12, "printer").map(({ name, offset }) => [name, offset]));
  assert.deepEqual(offsets, { nozzle: [30, 40, 0], head: [30, 40, 0], gantry: [0, 40, 0], bed: [0, 0, -12], bed_carriage: [0, 0, -12] });
});

test("every view keeps what it is about in the picture", () => {
  for (const aspect of [0.7, 1.6, 2.4]) for (const view of ["printer", "part", "top", "follow"]) {
    const orbit = orbitFor(view, views[view], { bounds: toolpath.bounds, bed: 1, followed: [15, 15] }, aspect);
    const { matrix } = cameraOf(orbit, aspect);
    for (const x of [10, 20]) for (const y of [10, 20]) for (const z of [-1, 0]) {
      const at = (row) => matrix[row] * x + matrix[4 + row] * y + matrix[8 + row] * z + matrix[12 + row];
      assert.ok(Math.abs(at(0) / at(3)) <= 1 && Math.abs(at(1) / at(3)) <= 1);
    }
  }
});

const trianglesMaximum = 16000;
const modelBytesMaximum = 450e3;

test("the printer's model holds every part the page moves, within its budget", () => {
  const file = readFileSync(new URL("./page/printer.glb", import.meta.url));
  assert.ok(file.length <= modelBytesMaximum, `${file.length} bytes`);
  const model = readModel(file.buffer.slice(file.byteOffset, file.byteOffset + file.length));
  const named = new Set(["head", "nozzle", "gantry", "bed", "bed_carriage"]);
  for (const x of [-1, 1]) for (const y of [-1, 1]) for (const { name } of stillPartsFor([x, y, 1], "printer", [])) named.add(name);
  for (const name of named) assert.ok(model[name], `the model has no ${name}`);
  const count = Object.values(model).flatMap(({ surfaces }) => surfaces).reduce((sum, { indices }) => sum + indices.length / 3, 0);
  assert.ok(count <= trianglesMaximum, `${count} triangles`);
  const lowest = (name, axis) => Math.min(...model[name].surfaces.flatMap(({ positions }) => [...positions].filter((_, at) => at % 3 === axis)));
  const highest = (name, axis) => Math.max(...model[name].surfaces.flatMap(({ positions }) => [...positions].filter((_, at) => at % 3 === axis)));
  assert.ok(Math.abs(lowest("nozzle", 2)) < 0.01, "the nozzle's tip is at zero");
  assert.ok(Math.abs(highest("bed", 2)) < 0.01, "the bed's top is at zero");
});

test("the followed point moves only when the head pulls it, and never lets it far", () => {
  assert.deepEqual(leash(null, [5, 5]), [5, 5]);
  const still = [50, 50];
  assert.equal(leash(still, [55, 50]), still);
  const [x, y] = leash(still, [150, 50]);
  assert.equal(y, 50);
  assert.ok(x > 100 && x < 150);
});

test("a fresh reading draws its own layer and XY, not the previous estimate", () => {
  // 2026-12-22, one row per report. Connect the measured points to
  // stand in for the private file; every xy is on the estimated path.
  const rows = readFileSync(new URL("./testdata/positions.tsv", import.meta.url), "utf8").trim().split("\n");
  const reports = rows.map((row) => {
    const [time, layer, x, y, z] = row.split("\t");
    return { time, layer: Number(layer), position: { x: Number(x), y: Number(y), z: Number(z) } };
  });
  const path = reports.map(({ layer, position: { x, y } }, index) => {
    const start = layer === reports[index - 1]?.layer ? "" : ";LAYER_CHANGE\n";
    return start + `G1 X${x} Y${y} Z${layer / 5} E1\n`;
  });
  const toolpath = readGcode(new TextEncoder().encode("M83\nG1 X128 Y128 F6000\n" + path.join("")));
  const preview = Object.create(Preview.prototype);
  let head, layer;
  Object.assign(preview, {
    toolpath, heldLayer: null, replay: null, chosenView: "part", isCurrent: true,
    status: { phase: "printing", job: { total_layers: 102 }, speed_percent: 100 },
    layerBegan: {}, track: null, shownSeconds: 0, stillMotion: { matches: false },
    angles: structuredClone(views), paint: "filament", stale: {}, spoolColours: [],
    renderer: { draw(frame) { head = frame.moving.parts.find((part) => part.name === "nozzle")?.offset; } },
    report(_, shown) { layer = shown; },
  });
  assert.equal(reports.length, 429);
  for (const reading of reports) {
    preview.status.position_millimetres = reading.position;
    preview.status.job.current_layer = reading.layer;
    preview.followStatus(preview.status);
    preview.draw(performance.now(), 0.016, 1);
    assert.equal(layer, reading.layer, reading.time);
    assert.deepEqual(head, [reading.position.x, reading.position.y, 0], reading.time);
  }
  preview.heldLayer = 3;
  preview.draw(performance.now(), 0.016, 1);
  assert.equal(head, undefined);
  assert.equal(layer, 3);
});

test("both cameras magnify about the same target without clipping the front", () => {
  const orbit = orbitFor("printer", views.printer, {}, 1);
  const normal = cameraOf(orbit, 1);
  const close = cameraOf({ ...orbit, zoom: zoomBy(1, 2) }, 1);
  assert.equal(close.scale, 2 * normal.scale);
  assert.deepEqual(close.eye, normal.eye);
  assert.equal(zoomBy(1, 100), 8);
  assert.equal(zoomBy(1, 0), 0.5);
});
