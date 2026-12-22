// Fetches a print's G-code and reads it away from the page's own thread.
// It answers { toolpath } or { problem }, and hands the arrays over uncopied.
import { readGcode } from "./gcode.js";

self.addEventListener("message", async ({ data: { path } }) => {
  try {
    const response = await fetch(path);
    if (!response.ok) {
      self.postMessage({ problem: "unavailable", statusCode: response.status });
      return;
    }
    const toolpath = readGcode(new Uint8Array(await response.arrayBuffer()));
    if (!toolpath) {
      self.postMessage({ problem: "unreadable" });
      return;
    }
    const runs = [toolpath.shell, toolpath.inside].flatMap((run) => [run.beads, run.moves, run.layerStarts]);
    const arrays = [toolpath.points, toolpath.times, toolpath.kinds, toolpath.layerMoves, toolpath.layerHeights, ...runs];
    self.postMessage({ toolpath }, arrays.map((array) => array.buffer));
  } catch (failure) {
    self.postMessage({ problem: "failed", detail: failure.message });
  }
});
