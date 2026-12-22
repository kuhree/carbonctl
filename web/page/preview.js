// The preview: the printer as it stands and the part as far as it is laid.
// Shell: it holds the canvas, the worker and the clock, and asks scene.js,
// follow.js and camera.js what to show.

import { blend, cameraOf, pitchMaximum, pitchMinimum } from "./camera.js";
import { channels, isColour, lookOf } from "./colours.js";
import { approach, beadAt, carried, follow, layerSpan, placeAt } from "./follow.js";
import { readModel } from "./glb.js";
import { drifted, isSteady, played, startOf } from "./replay.js";
import { Renderer } from "./renderer.js";
import { laidUpTo, layerOf, leash, movingPartsFor, orbitFor, stageOf, stillPartsFor, stretchesOf, veiledPartsFor, views } from "./scene.js";

const modelPath = "/page/printer.glb";
const frameIntervalMilliseconds = 33;
// A device that takes this long for this many frames in a row gets a simpler
// picture. It is measured only while frames follow one another.
const slowFrameMilliseconds = 70;
const slowFramesMaximum = 15;
const cameraSettleMilliseconds = 160;
const radiansPerPixel = 0.008;
const radiansPerKey = 0.12;
const retryDelayMilliseconds = 60000;
const retriesMaximum = 5;
const reportIntervalMilliseconds = 250;

export class Preview {
  // elements: { canvas, note }. gcodePathOf(job) is where a job's file is
  // read, or null when the server has no such operation.
  constructor(elements, gcodePathOf) {
    Object.assign(this, { ...elements, gcodePathOf });
    this.chosenView = "printer";
    this.paint = "filament";
    this.heldLayer = null;
    this.replay = null;
    this.replaySpeed = 0;
    this.followed = null;
    this.onShown = () => {};
    this.onReplayFailed = () => {};
    this.reported = { at: 0 };
    this.angles = structuredClone(views);
    this.status = null;
    this.isCurrent = false;
    this.toolpath = null;
    this.file = { key: "", state: "none", tries: 0 };
    this.track = null;
    this.shownSeconds = -1;
    this.orbit = null;
    this.stale = { still: true, ghost: true };
    this.lastFrameAt = 0;
    this.slowFrames = 0;
    this.spoolColours = [];
    this.layerBegan = { layer: 0, taskID: "", at: 0 };
    this.stillMotion = matchMedia("(prefers-reduced-motion: reduce)");
    this.begin();
  }

  // job is the one whose part is drawn.
  get job() {
    if (this.replay) return this.replay.job;
    return this.stage === "none" ? null : this.status.job;
  }

  get stage() {
    if (this.replay) return "replay";
    return this.status ? stageOf(this.status.phase, this.status.job) : "none";
  }

  // view is the one chosen, while there is a part to look at.
  get view() {
    return this.toolpath && this.stage !== "none" ? this.chosenView : "printer";
  }

  begin() {
    try {
      this.renderer = new Renderer(this.canvas);
    } catch (failure) {
      console.warn(failure);
      return;
    }
    this.readColours();
    this.loadModel();
    this.bindPointer();
    this.canvas.addEventListener("webglcontextlost", (event) => {
      event.preventDefault();
      this.renderer = null;
    });
    this.canvas.addEventListener("webglcontextrestored", () => {
      this.renderer = new Renderer(this.canvas);
      this.renderer.setToolpath(this.toolpath);
      this.loadModel();
    });
    matchMedia("(prefers-color-scheme: dark)").addEventListener("change", () => {
      this.readColours();
      this.redraw();
    });
    this.stillMotion.addEventListener("change", () => this.redraw());
    new ResizeObserver(() => this.redraw()).observe(this.canvas);
    new IntersectionObserver(([entry]) => {
      this.isSeen = entry.isIntersecting;
      this.request();
    }).observe(this.canvas);
    document.addEventListener("visibilitychange", () => this.request());
  }

  readColours() {
    const style = getComputedStyle(this.canvas);
    const read = (name) => channels(style.getPropertyValue(name).trim());
    this.ink = read("--preview-ink");
    this.ghostInk = read("--preview-ghost");
    this.lineStrength = Number(style.getPropertyValue("--preview-line"));
  }

  async loadModel() {
    try {
      const response = await fetch(modelPath);
      if (!response.ok) throw new Error(`the printer's model answered ${response.status}`);
      this.renderer?.setModel(readModel(await response.arrayBuffer()));
    } catch (failure) {
      console.warn(failure);
    }
    this.canvas.hidden = false;
    this.redraw();
  }

  // update takes a status of the API. isCurrent is whether the page still
  // believes it.
  update(status, isCurrent) {
    const isNew = status !== this.status;
    this.isCurrent = isCurrent;
    this.status = status;
    if (!this.renderer || !status) return;
    this.chooseFile();
    if (isNew) this.followStatus(status);
    this.describe();
    this.request();
  }

  // layerChanged takes a stored event, for the time a layer began.
  layerChanged(event) {
    if (event?.kind !== "layer-changed" || !event.job) return;
    const at = Date.parse(event.at);
    if (at < this.layerBegan.at) return;
    this.layerBegan = { layer: event.job.current_layer, taskID: event.job.task_id, at };
  }

  // setSpools takes the feeder's trays, for the colours on the printer's side.
  setSpools(materials) {
    this.spoolColours = [];
    for (const tray of materials?.feeders?.[0]?.trays ?? []) {
      const isKnown = isColour(tray.color) && /[a-z]/i.test(tray.filament_type);
      if (isKnown) this.spoolColours[tray.tray_id] = channels(tray.color);
    }
    this.redraw();
  }

  // startReplay plays a past job again from its file.
  startReplay(job) {
    this.replay = { job, seconds: 0, startSeconds: 0, endSeconds: 0, isPlaying: false, speed: this.replaySpeed };
    this.heldLayer = null;
    if (this.toolpath && this.file.key === this.keyOf(job)) this.beginReplay();
    else this.chooseFile();
    this.describe();
    this.redraw();
  }

  beginReplay() {
    Object.assign(this.replay, startOf(this.toolpath, this.replay.job));
    if (this.stillMotion.matches) this.replay.seconds = this.replay.endSeconds;
    else this.replay.isPlaying = true;
    this.lastFrameAt = performance.now();
    this.drift = null;
  }

  togglePlaying() {
    if (!this.replay || !this.toolpath) return;
    if (!this.replay.isPlaying && this.replay.seconds >= this.replay.endSeconds) Object.assign(this.replay, startOf(this.toolpath, this.replay.job));
    this.replay.isPlaying = !this.replay.isPlaying;
    this.lastFrameAt = performance.now();
    this.request();
  }

  setReplaySpeed(speed) {
    this.replaySpeed = speed;
    if (this.replay) this.replay.speed = speed;
  }

  keyOf(job) {
    return job ? `${job.started_at} ${job.filename}` : "";
  }

  chooseFile() {
    const { job } = this;
    const key = this.keyOf(job);
    if (key === this.file.key) return;
    clearTimeout(this.retry);
    this.worker?.terminate();
    this.toolpath = null;
    this.track = null;
    this.shownSeconds = -1;
    this.heldLayer = null;
    this.renderer.setToolpath(null);
    this.file = { key, state: "none", tries: 0 };
    this.redraw();
    if (job?.filename) this.readFile(job);
  }

  readFile(job) {
    const path = this.gcodePathOf(job);
    if (!path) {
      this.file.state = "unavailable";
      return;
    }
    this.file.state = "reading";
    this.file.tries++;
    this.worker = new Worker("/page/gcode-worker.js", { type: "module" });
    this.worker.addEventListener("message", ({ data }) => {
      this.worker.terminate();
      if (data.toolpath) this.takeToolpath(data.toolpath);
      else this.fileFailed(job, data);
      this.describe();
    });
    this.worker.addEventListener("error", () => {
      this.fileFailed(job, { problem: "failed" });
      this.describe();
    });
    this.worker.postMessage({ path: new URL(path, location.href).href });
  }

  fileFailed(job, { problem, statusCode }) {
    if (this.replay) {
      this.holdLayer(null);
      this.onReplayFailed(job);
      return;
    }
    this.file.state = problem === "failed" ? "unavailable" : problem;
    const isLasting = problem === "unreadable" || (statusCode >= 400 && statusCode < 500);
    if (isLasting || this.file.tries >= retriesMaximum) return;
    this.retry = setTimeout(() => this.readFile(job), retryDelayMilliseconds);
  }

  takeToolpath(toolpath) {
    this.toolpath = toolpath;
    this.file.state = "ready";
    this.renderer.setToolpath(toolpath);
    if (this.replay) this.beginReplay();
    else if (this.status) this.followStatus(this.status);
    this.redraw();
  }

  followStatus(status) {
    if (!this.toolpath || this.stage !== "printing") return;
    const began = this.layerBegan;
    const isKnown = began.taskID === status.job.task_id && began.layer === status.job.current_layer;
    this.track = follow(this.track, this.toolpath, {
      layer: status.job.current_layer,
      x: status.position_millimetres.x,
      y: status.position_millimetres.y,
      speedPercent: status.speed_percent,
      isMoving: status.phase === "printing" && this.isCurrent,
      atSeconds: performance.now() / 1000 - (Number(status.age_seconds) || 0),
      layerAgeSeconds: isKnown ? (Date.parse(status.observed_at) - began.at) / 1000 : -1,
    });
  }

  describe() {
    const { state } = this.file;
    let text = "";
    if (state === "reading") text = "Reading the G-code of this print.";
    else if (state === "unavailable") text = "This print's G-code is not available, so only the printer is drawn.";
    else if (state === "unreadable") text = "This print's file holds no path to draw, so only the printer is drawn.";
    else if (this.replay) text = "Played again from its G-code, with the times the slicer expected. It is not a recording.";
    else if (this.heldLayer !== null) text = "This is the layer you chose, not where the print is now.";
    else if (this.stage === "printing") text = "The head is where the printer last said; between its reports the path is estimated. The speed is what the file asks for.";
    if (this.note.textContent !== text) this.note.textContent = text;
    this.note.hidden = text === "";
    const { job } = this;
    const part = this.toolpath && job ? `, with ${job.filename}${this.replay ? " played again" : ` at layer ${job.current_layer} of ${job.total_layers}`}` : "";
    const label = `The printer${part}`;
    if (this.canvas.getAttribute("aria-label") !== label) this.canvas.setAttribute("aria-label", label);
  }

  // setView also turns the view back to where it began.
  setView(view) {
    this.chosenView = view;
    this.angles[view] = { ...views[view] };
    this.followed = null;
    this.settleFrom = this.stillMotion.matches ? null : { orbit: this.orbit, at: performance.now() };
    this.redraw();
  }

  setPaint(paint) {
    this.paint = paint;
    this.redraw();
  }

  // holdLayer shows the part as it is when a layer is done, or for null the
  // print as it is now.
  holdLayer(layer) {
    if (this.replay && layer !== null) this.replay.seconds = Math.min(this.replay.endSeconds, layerSpan(this.toolpath, layer).end);
    else {
      this.replay = null;
      this.heldLayer = layer;
      this.chooseFile();
    }
    this.describe();
    this.request();
  }

  redraw() {
    this.stale.still = this.stale.ghost = true;
    this.request();
  }

  request() {
    if (this.requested || !this.renderer || !this.isSeen || document.hidden) return;
    this.requested = true;
    requestAnimationFrame((now) => {
      this.requested = false;
      this.frame(now);
    });
  }

  // isLive says whether the picture changes by itself between two readings.
  isLive() {
    if (this.replay) return this.replay.isPlaying;
    return this.stage === "printing" && this.heldLayer === null && this.isCurrent && this.track?.isMoving && !this.stillMotion.matches;
  }

  frame(now) {
    if (!this.renderer) return;
    if (this.isLive() && now - this.lastFrameAt < frameIntervalMilliseconds - 4 && !this.settleFrom && !this.isDragging) {
      this.request();
      return;
    }
    this.watchPace(now);
    const passed = Math.min(1, (now - this.lastFrameAt) / 1000);
    this.lastFrameAt = now;
    const box = this.canvas.getBoundingClientRect();
    if (box.width === 0) return;
    if (this.renderer.resize(box.width, box.height, devicePixelRatio)) this.stale.still = this.stale.ghost = true;
    this.draw(now, passed, box.width / box.height);
    if (this.isLive() || this.settleFrom) this.request();
  }

  watchPace(now) {
    const took = now - this.lastFrameAt;
    if (took < slowFrameMilliseconds || took > 1000) this.slowFrames = 0;
    else if (this.isLive() || this.isDragging) this.slowFrames++;
    if (this.slowFrames > slowFramesMaximum) this.renderer.simplify();
  }

  // place is where the path stands in this frame.
  place(now, passed) {
    if (this.replay) {
      this.replay = played(this.replay, passed);
      return placeAt(this.toolpath, this.replay.seconds);
    }
    if (this.heldLayer !== null) return placeAt(this.toolpath, layerSpan(this.toolpath, this.heldLayer).end);
    if (this.stage === "printing" && this.track) {
      const found = this.stillMotion.matches ? this.track.seconds : carried(this.track, now / 1000);
      this.shownSeconds = this.stillMotion.matches ? found : approach(this.shownSeconds, found, passed, this.track.rate);
    }
    return placeAt(this.toolpath, laidUpTo(this.stage, this.toolpath, this.status.job, this.shownSeconds));
  }

  draw(now, passed, aspect) {
    const measured = this.status?.position_millimetres ?? { x: 128, y: 128, z: 0 };
    let [head, bed] = [[measured.x, measured.y], Math.max(0, measured.z)];
    let cut = { still: [], moving: [], ghost: [] };
    if (this.toolpath && this.stage !== "none") {
      const place = this.place(now, passed);
      const isHeld = this.heldLayer !== null;
      const layer = this.stage === "waiting" && !isHeld ? 0 : layerOf(this.toolpath, place.move);
      cut = stretchesOf(this.toolpath, place, layer);
      // The bed stands at its layer. The short dips the file makes for a
      // travel are left out: each would draw the whole printer again.
      if (isHeld || this.replay || (this.stage === "printing" && this.track?.isOnPath)) [head, bed] = [place.position, this.toolpath.layerHeights[layer] || place.position[2]];
      if (this.replay?.isPlaying && !isSteady(this.replay)) head = this.drift = drifted(this.drift ?? head, head, passed);
      this.invalidate(layer, bed);
      this.report(now, layer, place);
    } else {
      this.invalidate(0, bed);
      this.report(now, 0, null);
    }
    this.followed = leash(this.followed, head);
    this.aim(now, bed, aspect);
    const camera = cameraOf(this.orbit, aspect);
    const still = stillPartsFor(camera.back, this.view, this.spoolColours);
    const moving = movingPartsFor(head, bed, this.view);
    const bedParts = new Set(["bed", "bed_carriage"]);
    this.renderer.draw({
      camera,
      look: lookOf(this.paint, this.toolpath),
      bedPlace: [0, 0, -bed],
      still: { isStale: this.stale.still, parts: [...still, ...moving.filter(({ name }) => bedParts.has(name))], beads: cut.still },
      ghost: { isStale: this.stale.ghost, parts: [], beads: cut.ghost },
      moving: { parts: moving.filter(({ name }) => !bedParts.has(name)), beads: cut.moving },
      veil: { parts: veiledPartsFor(head, this.view) },
      ink: this.ink,
      ghostInk: this.ghostInk,
      lineStrength: this.lineStrength,
    });
    this.stale.still = this.stale.ghost = false;
  }

  // report says what is on the picture, a few times a second.
  report(now, layer, place) {
    const isHeld = this.heldLayer !== null || this.replay !== null;
    const isSame = this.reported.layer === layer && this.reported.isHeld === isHeld;
    if (isSame && this.isLive() && now - this.reported.at < reportIntervalMilliseconds) return;
    this.reported = { at: now, layer, isHeld };
    const isReadable = this.isLive() && (!this.replay || isSteady(this.replay));
    const bead = place && isReadable ? beadAt(this.toolpath, place.move) : null;
    if (bead && !this.replay) bead.speed *= this.track.rate;
    const replay = this.replay && { name: this.replay.job.filename, isPlaying: this.replay.isPlaying };
    this.onShown({ toolpath: place ? this.toolpath : null, paint: this.paint, layer, isHeld, bead, replay });
  }

  // invalidate marks the still pictures as out of date when what they show
  // has changed.
  invalidate(layer, bed) {
    if (layer === this.drawnLayer && Math.abs(bed - this.drawnBed) < 0.02) return;
    [this.drawnLayer, this.drawnBed] = [layer, bed];
    this.stale.still = this.stale.ghost = true;
  }

  aim(now, bed, aspect) {
    const bounds = this.toolpath && this.stage !== "none" ? this.toolpath.bounds : null;
    const goal = orbitFor(this.view, this.angles[this.view], { bounds, bed, followed: this.followed }, aspect);
    let next = goal;
    if (this.settleFrom?.orbit) {
      const part = Math.min(1, (now - this.settleFrom.at) / (cameraSettleMilliseconds * 2));
      next = blend(this.settleFrom.orbit, goal, 1 - (1 - part) ** 3);
      if (part >= 1) this.settleFrom = null;
    } else this.settleFrom = null;
    if (JSON.stringify(next) !== JSON.stringify(this.orbit)) this.stale.still = this.stale.ghost = true;
    this.orbit = next;
  }

  turn(yaw, pitch) {
    const angle = this.angles[this.view];
    angle.yaw += yaw;
    angle.pitch = Math.max(pitchMinimum, Math.min(pitchMaximum, angle.pitch + pitch));
    this.redraw();
  }

  bindPointer() {
    const { canvas } = this;
    let last = null;
    canvas.addEventListener("pointerdown", (event) => {
      if (!event.isPrimary || event.button !== 0) return;
      last = [event.clientX, event.clientY];
      canvas.setPointerCapture(event.pointerId);
      this.isDragging = true;
    });
    canvas.addEventListener("pointermove", (event) => {
      if (!last || !event.isPrimary) return;
      this.turn((last[0] - event.clientX) * radiansPerPixel, (event.clientY - last[1]) * radiansPerPixel);
      last = [event.clientX, event.clientY];
    });
    for (const kind of ["pointerup", "pointercancel"]) {
      canvas.addEventListener(kind, () => {
        last = null;
        this.isDragging = false;
      });
    }
    canvas.addEventListener("keydown", (event) => {
      const turns = { ArrowLeft: [-1, 0], ArrowRight: [1, 0], ArrowUp: [0, 1], ArrowDown: [0, -1] };
      const turn = turns[event.key];
      if (!turn) return;
      event.preventDefault();
      this.turn(turn[0] * radiansPerKey, turn[1] * radiansPerKey);
    });
  }
}

