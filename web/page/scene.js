// Decides what the preview shows: which part of the print is laid, where the
// head and the bed are, which panels of the printer are open to the viewer
// and what the camera looks at. Pure.

import { cornersOf, framing, pitchMaximum } from "./camera.js";
import { beadsBefore, layerSpan } from "./follow.js";
import { isJobUnderway } from "./view.js";

// The body, the spools and the feeder with its tubes, as the model has them.
const printerBoxes = [
  { lowest: [-68, -101, -345], highest: [331, 356, 145] },
  { lowest: [340, -113, -306], highest: [407, 419, 114] },
  { lowest: [240, 60, 145], highest: [420, 300, 328] },
];
const plateSize = 256;
const emptyPlateHeight = 60;
// Layers this far under the top can still be seen between the lines above.
const insideLayersShown = 12;
const followDistance = 170;
const leashMillimetres = 14;

export const views = {
  printer: { yaw: -0.5, pitch: 0.42 },
  part: { yaw: -0.5, pitch: 0.5 },
  top: { yaw: 0, pitch: pitchMaximum },
  follow: { yaw: -0.5, pitch: 0.6 },
};

// stageOf says how much of the job's part to draw:
//   none: no job, or one whose end the printer has since moved on from
//   waiting: the job is preparing, nothing is laid yet
//   printing: up to the head
//   ended: up to the last layer the printer reported
//   whole: all of it
export function stageOf(phase, job) {
  if (!job || (isJobUnderway(phase) && job.outcome)) return "none";
  if (isJobUnderway(phase)) return job.current_layer > 0 ? "printing" : "waiting";
  if (phase === "complete") return "whole";
  if (phase === "stopped" || phase === "failed") return "ended";
  return "none";
}

// laidUpTo is the time of the path up to which the part is drawn as laid.
export function laidUpTo(stage, toolpath, job, shownSeconds) {
  if (stage === "printing") return shownSeconds;
  if (stage === "whole") return toolpath.times[toolpath.layerMoves[toolpath.layerCount + 1] - 1];
  if (stage === "ended") return layerSpan(toolpath, job.current_layer).end;
  return 0;
}

// The skins of the body are drawn from inside only, so the printer is open
// on the sides that face the viewer.
const skins = { panel_left: [-1, 0, 0], panel_right: [1, 0, 0], panel_back: [0, 1, 0], panel_floor: [0, 0, -1] };
const stillParts = ["frame", "rails", "screws", "camera", "aux_fan", "spool_hubs", "feeder"];
// The feeder's trays 0 to 3. A spool is drawn where the printer says what
// filament the tray holds.
const spools = ["spool_1", "spool_2", "spool_3", "spool_4"];

export function stillPartsFor(back, view, spoolColours) {
  if (view !== "printer") return [];
  const parts = stillParts.map((name) => ({ name }));
  for (const [name, out] of Object.entries(skins)) {
    if (out[0] * back[0] + out[1] * back[1] + out[2] * back[2] < 0) parts.push({ name });
  }
  for (const [index, name] of spools.entries()) {
    if (spoolColours[index]) parts.push({ name, colour: spoolColours[index] });
  }
  return parts;
}

export function movingPartsFor(head, bed, view) {
  const parts = [{ name: "bed", offset: [0, 0, -bed] }];
  if (!head) return parts;
  parts.push({ name: "nozzle", offset: [head[0], head[1], 0] });
  if (view === "printer") {
    parts.push(
      { name: "head", offset: [head[0], head[1], 0] },
      { name: "gantry", offset: [0, head[1], 0] },
      { name: "bed_carriage", offset: [0, 0, -bed] },
    );
  }
  return parts;
}

// veiledPartsFor is what is drawn see-through: near the part the head would
// hide what it is making.
export function veiledPartsFor(head, view) {
  return view === "follow" && head ? [{ name: "head", offset: [head[0], head[1], 0] }] : [];
}

// stretchesOf cuts the beads at a place of the path. `still` is every
// finished layer, `moving` the layer underway up to the head, and `ghost`
// what is still to come, without what the finished part would hide.
export function stretchesOf(toolpath, place, layer) {
  const cut = { still: [], moving: [], ghost: [] };
  for (const run of ["shell", "inside"]) {
    const beads = toolpath[run];
    const laid = beadsBefore(beads, place.move);
    const layerStart = Math.min(laid, beads.layerStarts[layer]);
    const lowestShown = run === "inside" ? beads.layerStarts[Math.max(0, layer - insideLayersShown)] : 0;
    const isOnBead = beads.moves[laid] === place.move;
    cut.still.push({ run, from: Math.min(lowestShown, layerStart), to: layerStart });
    cut.moving.push({ run, from: layerStart, to: laid });
    if (isOnBead) cut.moving.push({ run, from: laid, to: laid + 1, lastPart: place.part });
    if (run === "shell") cut.ghost.push({ run, from: Math.max(laid, beads.layerStarts[1]), to: beads.moves.length });
  }
  return cut;
}

// layerOf is the layer a move belongs to.
export function layerOf(toolpath, move) {
  let [low, high] = [0, toolpath.layerCount];
  while (low < high) {
    const middle = (low + high + 1) >> 1;
    if (toolpath.layerMoves[middle] <= move) low = middle;
    else high = middle - 1;
  }
  return low;
}

// leash moves the followed point only as far as the head pulls it. While the
// head stays near, the picture stands still.
export function leash(point, head) {
  if (!point) return head;
  const [dx, dy] = [head[0] - point[0], head[1] - point[1]];
  const distance = Math.hypot(dx, dy);
  if (distance <= leashMillimetres) return point;
  const pull = 1 - leashMillimetres / distance;
  return [point[0] + dx * pull, point[1] + dy * pull];
}

// orbitFor frames a view: the whole printer, the part on its bed, or the
// followed point under the nozzle.
export function orbitFor(view, angle, { bounds, bed, followed }, aspect) {
  if (view === "follow") return { ...angle, distance: followDistance / Math.min(1, aspect), target: [...followed, 0] };
  if (view === "printer") return framing(printerBoxes.flatMap(cornersOf), angle, aspect);
  const { lowest, highest } = bounds ?? { lowest: [0, 0, 0], highest: [plateSize, plateSize, emptyPlateHeight] };
  return framing(cornersOf({ lowest: [lowest[0], lowest[1], -bed], highest: [highest[0], highest[1], highest[2] - bed] }), angle, aspect, 1.15);
}
