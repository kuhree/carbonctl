// Decides how a past print is played again from its G-code. Pure.
import { layerSpan } from "./follow.js";

export const wholeSeconds = 60;
// Above this many times the real speed the head hops faster than an eye can
// follow, so it is drawn drifting over where it works.
const steadyRateMaximum = 12;
const driftSeconds = 0.5;

// startOf begins the replay of a job. It ends where the job ended.
export function startOf(toolpath, job) {
  const last = job.outcome === "complete" ? toolpath.layerCount : job.current_layer;
  const startSeconds = layerSpan(toolpath, 1).start;
  return { seconds: startSeconds, startSeconds, endSeconds: layerSpan(toolpath, last).end };
}

// rateOf turns the speed chosen into a rate; 0 is the whole print in
// wholeSeconds.
export function rateOf(speed, { startSeconds, endSeconds }) {
  return speed > 0 ? speed : Math.max(1, (endSeconds - startSeconds) / wholeSeconds);
}

// played is the replay a moment later. It stops at its end.
export function played(replay, passedSeconds) {
  if (!replay.isPlaying) return replay;
  const seconds = Math.min(replay.endSeconds, replay.seconds + passedSeconds * rateOf(replay.speed, replay));
  return { ...replay, seconds, isPlaying: seconds < replay.endSeconds };
}

export const isSteady = (replay) => rateOf(replay.speed, replay) <= steadyRateMaximum;

// drifted is where the head is drawn on its way to a place.
export function drifted(from, to, passedSeconds) {
  const part = 1 - Math.exp(-passedSeconds / driftSeconds);
  return from.map((value, axis) => value + (to[axis] - value) * part);
}
