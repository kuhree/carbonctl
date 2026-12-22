// Decides the colours of the part: by its filament, by what each line is for
// or by how fast it is laid, and the legend that explains them. Pure.
import { features } from "./gcode.js";

export const paints = ["filament", "feature", "speed"];
export const paletteSize = 16;
const filamentDefault = "#f2754e";

// Close to the slicer's own colours, each light enough to stand on the bed.
const featureLooks = {
  "other": ["Other", "#a3a8a5"],
  "outer-wall": ["Outer wall", "#f2754e"],
  "inner-wall": ["Inner wall", "#f0c052"],
  "overhang": ["Overhang", "#4f7df0"],
  "top": ["Top surface", "#e8467f"],
  "bottom": ["Bottom surface", "#8f74e8"],
  "solid-infill": ["Solid infill", "#c069d6"],
  "sparse-infill": ["Sparse infill", "#b8604f"],
  "bridge": ["Bridge", "#5fb4ee"],
  "gap-fill": ["Gap fill", "#e8ece9"],
  "support": ["Support", "#4cb782"],
  "support-interface": ["Support interface", "#a5d65a"],
  "brim": ["Brim and skirt", "#4fc3c0"],
  "prime-tower": ["Prime tower", "#d99ab8"],
};

// Slow to fast. Each step is also lighter or darker than the one before it.
const speedRamp = ["#4a55c8", "#2f93c9", "#46bd92", "#ecc94b", "#ee5f3c"];

export const channels = (colour) => [1, 3, 5].map((at) => parseInt(colour.slice(at, at + 2), 16) / 255);
export const isColour = (colour) => /^#[0-9a-f]{6}/i.test(colour ?? "");
export const featureName = (feature) => (featureLooks[feature] ?? featureLooks.other)[0];

const filamentColour = (toolpath, tool) => (isColour(toolpath?.colours[tool]) ? toolpath.colours[tool].slice(0, 7) : filamentDefault);

// lookOf is what the renderer needs to colour the beads.
export function lookOf(paint, toolpath) {
  const palette = new Float32Array(paletteSize * 3);
  for (let index = 0; index < paletteSize; index++) {
    const colour = paint === "feature" ? featureLooks[features[index] ?? "other"][1] : filamentColour(toolpath, index);
    palette.set(channels(colour), index * 3);
  }
  return { paint: paints.indexOf(paint), palette, ramp: Float32Array.from(speedRamp.flatMap(channels)), speedMaximum: toolpath?.speedMaximum || 1 };
}

// legendOf explains the colours: entries, each a colour with its name, or a
// ramp with the numbers at its ends. One filament needs no legend.
export function legendOf(paint, toolpath) {
  if (!toolpath) return { entries: [], ramp: null };
  if (paint === "speed") return { entries: [], ramp: { colours: speedRamp, lowest: "0", highest: `${Math.round(toolpath.speedMaximum)} mm/s` } };
  if (paint === "feature") return { entries: toolpath.features.map((feature) => ({ key: feature, name: featureName(feature), colour: featureLooks[feature][1] })), ramp: null };
  const tools = toolpath.tools.length > 1 ? toolpath.tools : [];
  return { entries: tools.map((tool) => ({ key: String(tool), name: `Filament ${tool + 1}`, colour: filamentColour(toolpath, tool) })), ramp: null };
}
