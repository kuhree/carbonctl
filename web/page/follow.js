import { beadBytes, beadSpeedUnits, features } from "./gcode.js";

// Finds where on its toolpath the printer is. The printer says its layer and
// the head's position every second or so; between two readings the head is
// carried along the path at the speed the file gives. Pure: the caller passes
// the time in.

// A reading's position is on a move when it is this close to it.
export const onPathMillimetres = 0.6;
// Without a new reading the head is carried on for this long, then waits.
export const carryMaximumSeconds = 5;
// The head shown catches up with the head found at this many times its speed,
// and jumps when it is further behind than the limit.
const catchUpRate = 3;
const jumpSeconds = 6;

// moveAt is the index of the move underway at this time of the path.
export function moveAt(times, seconds) {
  let [low, high] = [0, times.length - 1];
  while (low < high) {
    const middle = (low + high) >> 1;
    if (times[middle] < seconds) low = middle + 1;
    else high = middle;
  }
  return low;
}

// placeAt is the point of the path at this time: its move, how much of the
// move is done, and where that is.
export function placeAt(toolpath, seconds) {
  const move = moveAt(toolpath.times, seconds);
  const start = move === 0 ? 0 : toolpath.times[move - 1];
  const span = toolpath.times[move] - start;
  const part = span > 0 ? Math.max(0, Math.min(1, (seconds - start) / span)) : 1;
  const [from, to] = [Math.max(0, move - 1) * 3, move * 3];
  const along = (axis) => toolpath.points[from + axis] + (toolpath.points[to + axis] - toolpath.points[from + axis]) * part;
  return { move, part, position: [along(0), along(1), along(2)] };
}

// layerSpan is the time of the path from the first move of a layer to its
// last. Layers the file does not have are clamped to those it has.
export function layerSpan(toolpath, layer) {
  const known = Math.max(0, Math.min(toolpath.layerCount, layer));
  const [first, next] = [toolpath.layerMoves[known], toolpath.layerMoves[known + 1]];
  return {
    layer: known,
    first,
    next,
    start: first === 0 ? 0 : toolpath.times[first - 1],
    end: next === 0 ? 0 : toolpath.times[next - 1],
  };
}

// nearestOnPath looks through one layer's moves for the place of a position.
// A path crosses itself, so of the places close enough the one nearest in
// time to the expected one is taken.
export function nearestOnPath(toolpath, layer, x, y, expectedSeconds) {
  const span = layerSpan(toolpath, layer);
  const { points, times } = toolpath;
  let best = null;
  for (let move = Math.max(1, span.first); move < span.next; move++) {
    const [fromX, fromY, toX, toY] = [points[move * 3 - 3], points[move * 3 - 2], points[move * 3], points[move * 3 + 1]];
    const [dx, dy] = [toX - fromX, toY - fromY];
    const squared = dx * dx + dy * dy;
    const part = squared > 0 ? Math.max(0, Math.min(1, ((x - fromX) * dx + (y - fromY) * dy) / squared)) : 1;
    const distance = Math.hypot(fromX + dx * part - x, fromY + dy * part - y);
    if (distance > onPathMillimetres) continue;
    const seconds = times[move - 1] + (times[move] - times[move - 1]) * part;
    const cost = Math.abs(seconds - expectedSeconds) + distance * 2;
    if (!best || cost < best.cost) best = { cost, seconds, distance };
  }
  return best;
}

const clamp = (value, low, high) => Math.max(low, Math.min(high, value));

// carried is the time of the path a while after a track was made.
export function carried(track, nowSeconds) {
  if (!track.isMoving) return track.seconds;
  const passed = clamp(nowSeconds - track.atSeconds, 0, carryMaximumSeconds);
  return clamp(track.seconds + passed * track.rate, track.earliest, track.latest);
}

// follow folds a reading into the track.
//   reading: { layer, x, y, speedPercent, isMoving, atSeconds, layerAgeSeconds }
// layerAgeSeconds is how long ago the printer began the layer, when that is
// known: it says where in the layer to look first.
export function follow(track, toolpath, reading) {
  const span = layerSpan(toolpath, reading.layer);
  const rate = Math.max(0.1, reading.speedPercent / 100);
  const isSameLayer = track !== null && track.layer === span.layer;
  let expected = span.start;
  if (isSameLayer) expected = carried(track, reading.atSeconds);
  else if (reading.layerAgeSeconds >= 0) expected = span.start + reading.layerAgeSeconds * rate;
  expected = clamp(expected, span.start, span.end);
  const found = nearestOnPath(toolpath, span.layer, reading.x, reading.y, expected);
  return {
    layer: span.layer,
    seconds: found ? found.seconds : expected,
    isOnPath: found !== null,
    isMoving: reading.isMoving,
    rate,
    atSeconds: reading.atSeconds,
    earliest: span.start,
    latest: span.end,
  };
}

// approach moves the time shown toward the time found, so a correction reads
// as a head that hurries and not as one that jumps.
export function approach(shownSeconds, foundSeconds, passedSeconds, rate) {
  const behind = foundSeconds - shownSeconds;
  if (shownSeconds < 0 || Math.abs(behind) > jumpSeconds) return foundSeconds;
  const step = passedSeconds * rate * catchUpRate;
  return shownSeconds + clamp(behind, -step, step);
}

// beadsBefore counts the beads of a run that are laid before a move.
export function beadsBefore(run, move) {
  let [low, high] = [0, run.moves.length];
  while (low < high) {
    const middle = (low + high) >> 1;
    if (run.moves[middle] < move) low = middle + 1;
    else high = middle;
  }
  return low;
}

// beadAt is the line being laid at a move: what it is for and the speed the
// file asks for, in mm/s. During a travel it is the line before it.
export function beadAt(toolpath, move) {
  let found = null;
  for (const run of [toolpath.shell, toolpath.inside]) {
    const bead = beadsBefore(run, move + 1) - 1;
    if (bead < 0 || (found && run.moves[bead] < found.move)) continue;
    const at = (bead * beadBytes) / 2;
    found = { move: run.moves[bead], feature: features[run.beads[at + 7] & 255], speed: run.beads[at + 5] / beadSpeedUnits };
  }
  return found;
}
