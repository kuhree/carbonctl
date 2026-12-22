// Fetches a print's G-code and reads it away from the page's own thread.
// Live and replay receive arrays uncopied. A file preview keeps the renderer
// here too, handing the page only facts and the frame it requested.
import { readGcode } from "./gcode.js";
import { modelFacts } from "./view.js";
import { cameraOf } from "./camera.js";
import { lookOf } from "./colours.js";
import { Renderer } from "./renderer.js";
import { orbitFor } from "./scene.js";

const detailedBeadsMaximum = 250000;
const readTimeoutMilliseconds = 16 * 60 * 1000;
let model;

function prepare(part) {
  self.postMessage({ facts: modelFacts(part) });
  const renderer = new Renderer(new OffscreenCanvas(1, 1));
  if (part.beadCount > detailedBeadsMaximum) renderer.simplify();
  renderer.setToolpath(part);
  const { bounds, shell } = part;
  const beads = [{ run: "shell", from: shell.layerStarts[1], to: shell.moves.length }];
  model = { renderer, bounds, beads, look: lookOf("filament", part) };
}

function draw({ angle, width, height, ratio, zoom }) {
  if (!model) return;
  const { renderer, bounds, beads, look } = model;
  renderer.resize(width, height, ratio);
  const orbit = orbitFor("part", angle, { bounds, bed: 0 }, width / height);
  renderer.draw({
    camera: cameraOf({ ...orbit, zoom }, width / height), look, bedPlace: [0, 0, 0],
    still: { isStale: true, parts: [], beads }, ghost: { isStale: true, parts: [], beads: [] },
    moving: { parts: [], beads: [] }, veil: { parts: [] },
    ink: [0.08, 0.13, 0.11], ghostInk: [0, 0, 0], lineStrength: 0.5,
  });
  const frame = renderer.canvas.transferToImageBitmap();
  self.postMessage({ frame }, [frame]);
}

self.addEventListener("message", async ({ data }) => {
  try {
    if (data.angle) return draw(data);
    const response = await fetch(data.path, { signal: AbortSignal.timeout(readTimeoutMilliseconds) });
    if (!response.ok) {
      self.postMessage({ problem: "unavailable", statusCode: response.status });
      return;
    }
    const toolpath = readGcode(new Uint8Array(await response.arrayBuffer()));
    if (!toolpath) {
      self.postMessage({ problem: "unreadable" });
      return;
    }
    if (data.model) {
      try { prepare(toolpath); } catch { self.postMessage({ problem: "graphics" }); }
      return;
    }
    const runs = [toolpath.shell, toolpath.inside].flatMap((run) => [run.beads, run.moves, run.layerStarts]);
    const arrays = [toolpath.points, toolpath.times, toolpath.kinds, toolpath.layerMoves, toolpath.layerHeights, ...runs];
    self.postMessage({ toolpath }, arrays.map((array) => array.buffer));
  } catch (failure) {
    self.postMessage({ problem: "failed", detail: failure.message });
  }
});
