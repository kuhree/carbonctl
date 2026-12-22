// Reads G-code into what the preview draws and follows. Pure: bytes in,
// typed arrays out. A move is one straight piece of the nozzle's path, in the
// order it is made; a bead is a move that lays filament.

// The order is the number a bead carries to the graphics card.
export const features = [
  "other", "outer-wall", "inner-wall", "overhang", "top", "bottom", "solid-infill",
  "sparse-infill", "bridge", "gap-fill", "support", "support-interface", "brim", "prime-tower",
];

// The slicer's own words after ;TYPE: (OrcaSlicer, Elegoo's slicer) or
// ; FEATURE: (Bambu Studio), in lower case.
const featureOfWords = {
  "outer wall": "outer-wall",
  "inner wall": "inner-wall",
  "overhang wall": "overhang",
  "top surface": "top",
  "ironing": "top",
  "bottom surface": "bottom",
  "internal solid infill": "solid-infill",
  "sparse infill": "sparse-infill",
  "bridge": "bridge",
  "internal bridge": "bridge",
  "gap infill": "gap-fill",
  "support": "support",
  "support transition": "support",
  "support interface": "support-interface",
  "brim": "brim",
  "skirt": "brim",
  "prime tower": "prime-tower",
};
const insideFeatures = new Set(["inner-wall", "solid-infill", "sparse-infill", "gap-fill"].map((name) => features.indexOf(name)));

// One bead is beadBytes long: start x and y, end x and y, the height of its
// top and its speed as 16-bit numbers, then width, height, feature and tool.
export const beadBytes = 16;
export const beadUnitsPerMillimetre = 200;
export const beadOffsetMillimetres = 20;
export const beadSizeUnitsPerMillimetre = 100;
export const beadSpeedUnits = 50; // for each mm/s

const arcChordToleranceMillimetres = 0.04;
const arcPiecesMaximum = 128;
const mergeToleranceMillimetres = 0.02;
// A larger file is drawn from longer pieces. The preview shows a millimetre as
// a few pixels, so the difference is under half of one.
const largeFileBytes = 8e6;
const mergeToleranceLargeMillimetres = 0.1;
const travelSpeedDefault = 120;
const accelerationDefault = 5000;
const cornerSpeedMillimetresPerSecond = 8;
const coverCellMillimetres = 1;
const coverCells = 320;
const coverLayers = 3;
const layersMaximum = 20000;
const toolsMaximum = 16;

class Growing {
  constructor(Type, width = 1) {
    this.width = width;
    this.values = new Type(4096 * width);
    this.length = 0;
  }
  room() {
    if ((this.length + 1) * this.width <= this.values.length) return this.length++ * this.width;
    const wider = new this.values.constructor(this.values.length * 2);
    wider.set(this.values);
    this.values = wider;
    return this.length++ * this.width;
  }
  push(value) {
    const at = this.room();
    this.values[at] = value;
  }
  done() {
    return this.values.slice(0, this.length * this.width);
  }
}

const code = (character) => character.charCodeAt(0);
const [newline, semicolon, space, minus, plus, point, zero, nine] = [10, 59, 32, 45, 43, 46, 48, 57];
const [G, M, T, S, X, Y, Z, E, F, I, J, R, P] = [..."GMTSXYZEFIJRP"].map(code);

// arcPoints cuts an arc into straight pieces, the end point last. The centre
// is given from the start, as G2 and G3 give it; the same start and end is a
// whole circle.
export function arcPoints(x0, y0, x1, y1, i, j, isClockwise) {
  const [centreX, centreY, radius] = [x0 + i, y0 + j, Math.hypot(i, j)];
  if (radius < 1e-6) return [x1, y1];
  const start = Math.atan2(y0 - centreY, x0 - centreX);
  let sweep = Math.atan2(y1 - centreY, x1 - centreX) - start;
  if (isClockwise && sweep > -1e-9) sweep -= 2 * Math.PI;
  if (!isClockwise && sweep < 1e-9) sweep += 2 * Math.PI;
  const step = 2 * Math.acos(Math.max(0, 1 - arcChordToleranceMillimetres / radius));
  const pieces = Math.min(arcPiecesMaximum, Math.max(1, Math.ceil(Math.abs(sweep) / Math.max(step, 0.05))));
  const points = [];
  for (let piece = 1; piece < pieces; piece++) {
    const angle = start + (sweep * piece) / pieces;
    points.push(centreX + radius * Math.cos(angle), centreY + radius * Math.sin(angle));
  }
  points.push(x1, y1);
  return points;
}

// secondsOf is how long a move takes: at its speed, plus what is lost where
// the path turns and the head has to slow down and speed up again.
export function secondsOf(length, speed, acceleration, turn) {
  if (length <= 0 || speed <= 0) return 0;
  const slow = Math.min(speed, cornerSpeedMillimetresPerSecond);
  const lost = turn * ((speed - slow) ** 2 / (speed * acceleration));
  const reachable = Math.sqrt(slow * slow + acceleration * length);
  return reachable < speed && turn > 0.5 ? (2 * length) / (slow + reachable) : length / speed + lost;
}

class Reader {
  constructor(mergeTolerance) {
    this.mergeTolerance = mergeTolerance;
    Object.assign(this, { x: 0, y: 0, z: 0, e: 0, isRelative: false, isExtrusionRelative: false });
    Object.assign(this, { speed: travelSpeedDefault, acceleration: accelerationDefault, tool: 0, feature: 0 });
    Object.assign(this, { width: 0.45, height: 0.2, layer: 0, hasCounter: false, seconds: 0, directionX: 0, directionY: 0 });
    this.points = new Growing(Float32Array, 3); // where each move ends
    this.times = new Growing(Float64Array); // when each move ends
    this.kinds = new Growing(Uint8Array); // 1 for a bead, 0 for a travel
    this.beadWords = new Growing(Uint16Array, beadBytes / 2);
    this.beadMoves = new Growing(Uint32Array);
    this.beadLayers = new Growing(Uint16Array);
    this.layerMoves = [0]; // the first move of each layer; layer 0 is what comes before the part
    this.layerHeights = [0];
    this.cover = new Uint16Array(coverCells * coverCells);
    this.anchors = []; // [move, seconds the slicer says remain]
    this.colours = [];
    this.totalSeconds = 0;
    this.lowest = [Infinity, Infinity];
    this.highest = [-Infinity, -Infinity, 0];
    this.featuresSeen = new Set();
    this.toolsSeen = new Set();
    this.lastBead = -1;
    this.speedMaximum = 0;
  }

  startLayer(number) {
    if (number <= this.layer || number > layersMaximum) return;
    while (this.layerMoves.length <= number) this.layerMoves.push(this.points.length);
    this.layerHeights[number] ??= this.z;
    this.layer = number;
    this.lastBead = -1;
  }

  move(x, y, z, isBead) {
    const [dx, dy, dz] = [x - this.x, y - this.y, z - this.z];
    const length = Math.hypot(dx, dy, dz);
    if (length < 1e-6) return;
    const flat = Math.hypot(dx, dy);
    const [directionX, directionY] = flat > 0 ? [dx / flat, dy / flat] : [0, 0];
    const turn = 1 - Math.max(0, directionX * this.directionX + directionY * this.directionY);
    this.seconds += secondsOf(length, this.speed, this.acceleration, turn);
    const isMerged = isBead && this.extend(x, y, z, directionX, directionY);
    if (!isMerged) {
      if (isBead) this.bead(x, y, z, directionX, directionY);
      else this.lastBead = -1;
      this.points.room();
      this.times.room();
      this.kinds.push(isBead ? 1 : 0);
    }
    const last = this.points.length - 1;
    this.points.values.set([x, y, z], last * 3);
    this.times.values[last] = this.seconds;
    if (isBead) this.see(x, y);
    [this.x, this.y, this.z, this.directionX, this.directionY] = [x, y, z, directionX, directionY];
  }

  // extend lengthens the last bead instead of adding one when the path goes
  // straight on, so a curve cut into hair-thin pieces costs no more to draw.
  extend(x, y, z, directionX, directionY) {
    if (this.lastBead < 0) return false;
    const last = this.last;
    if (last.speed !== this.speed || last.width !== this.width || last.feature !== this.feature || z !== last.z) return false;
    const [dx, dy] = [x - last.x, y - last.y];
    const length = Math.hypot(dx, dy);
    if (directionX * last.directionX + directionY * last.directionY < 0.94) return false;
    const off = Math.abs((this.x - last.x) * dy - (this.y - last.y) * dx) / (length || 1);
    if (off > this.mergeTolerance) return false;
    const words = this.beadWords.values;
    const at = this.lastBead * this.beadWords.width;
    words[at + 2] = (x + beadOffsetMillimetres) * beadUnitsPerMillimetre;
    words[at + 3] = (y + beadOffsetMillimetres) * beadUnitsPerMillimetre;
    return true;
  }

  bead(x, y, z, directionX, directionY) {
    const at = this.beadWords.room();
    const units = (value) => Math.max(0, Math.min(65535, (value + beadOffsetMillimetres) * beadUnitsPerMillimetre));
    const size = (value) => Math.max(1, Math.min(255, Math.round(value * beadSizeUnitsPerMillimetre)));
    const words = this.beadWords.values;
    words[at] = units(this.x);
    words[at + 1] = units(this.y);
    words[at + 2] = units(x);
    words[at + 3] = units(y);
    words[at + 4] = Math.max(0, z * beadUnitsPerMillimetre);
    words[at + 5] = Math.min(65535, this.speed * beadSpeedUnits);
    words[at + 6] = size(this.width) | (size(this.height) << 8);
    words[at + 7] = this.feature | (this.tool << 8);
    this.beadMoves.push(this.points.length);
    this.beadLayers.push(this.layer);
    this.lastBead = this.beadWords.length - 1;
    this.last = { x: this.x, y: this.y, z, speed: this.speed, width: this.width, feature: this.feature, directionX, directionY };
    this.featuresSeen.add(this.feature);
    this.toolsSeen.add(this.tool);
    if (this.layer > 0) this.speedMaximum = Math.max(this.speedMaximum, this.speed);
  }

  // see widens the part's bounds and marks the cell of the plate as covered
  // up to this layer. What comes before the first layer is not the part.
  see(x, y) {
    if (this.layer === 0) return;
    this.lowest = [Math.min(this.lowest[0], x, this.x), Math.min(this.lowest[1], y, this.y)];
    this.highest = [Math.max(this.highest[0], x, this.x), Math.max(this.highest[1], y, this.y), Math.max(this.highest[2], this.z)];
    const steps = Math.ceil(Math.hypot(x - this.x, y - this.y) / coverCellMillimetres);
    for (let step = 0; step <= steps; step++) {
      const part = steps === 0 ? 0 : step / steps;
      const cell = cellOf(this.x + (x - this.x) * part, this.y + (y - this.y) * part);
      if (this.cover[cell] < this.layer) this.cover[cell] = this.layer;
    }
  }

  // command takes one line: its letter and number, and its arguments by
  // letter code.
  command(letter, number, given) {
    if (letter === T) {
      if (number >= 0 && number < toolsMaximum) this.tool = number;
      return;
    }
    if (letter === M) {
      if (number === 82) this.isExtrusionRelative = false;
      else if (number === 83) this.isExtrusionRelative = true;
      else if (number === 204 && given[S] > 0) this.acceleration = given[S];
      else if (number === 73 && given[R] !== undefined) this.anchors.push([this.points.length, given[R] * 60]);
      return;
    }
    if (number <= 3) this.travel(number, given);
    else if (number === 90) this.isRelative = false;
    else if (number === 91) this.isRelative = true;
    else if (number === 92 && given[E] !== undefined) this.e = given[E];
    else if (number === 28) this.home();
  }

  // Homing leaves the head at a place the file does not say. The next move
  // starts from the plate's middle, where this printer probes.
  home() {
    [this.x, this.y, this.z] = [128, 128, 10];
    this.lastBead = -1;
  }

  travel(number, given) {
    const from = this.isRelative ? [this.x, this.y, this.z] : [0, 0, 0];
    const x = given[X] === undefined ? this.x : from[0] + given[X];
    const y = given[Y] === undefined ? this.y : from[1] + given[Y];
    const z = given[Z] === undefined ? this.z : from[2] + given[Z];
    if (given[F] > 0) this.speed = given[F] / 60;
    let isBead = false;
    if (given[E] !== undefined) {
      const fed = this.isExtrusionRelative ? given[E] : given[E] - this.e;
      if (!this.isExtrusionRelative) this.e = given[E];
      isBead = fed > 0 && (x !== this.x || y !== this.y || number >= 2);
    }
    if (number < 2) return this.move(x, y, z, isBead);
    const points = arcPoints(this.x, this.y, x, y, given[I] ?? 0, given[J] ?? 0, number === 2);
    const [startZ, pieces] = [this.z, points.length / 2];
    for (let piece = 0; piece < pieces; piece++) {
      this.move(points[piece * 2], points[piece * 2 + 1], startZ + ((z - startZ) * (piece + 1)) / pieces, isBead);
    }
  }

  comment(text) {
    if (text.startsWith("TYPE:")) this.setFeature(text.slice(5));
    else if (text.startsWith(" FEATURE:")) this.setFeature(text.slice(9));
    else if (text.startsWith("WIDTH:")) this.setSize("width", text.slice(6));
    else if (text.startsWith(" LINE_WIDTH:")) this.setSize("width", text.slice(12));
    else if (text.startsWith("HEIGHT:")) this.setSize("height", text.slice(7));
    else if (text.startsWith(" LAYER_HEIGHT:")) this.setSize("height", text.slice(14));
    else if (text.startsWith("LAYER_CHANGE") || text.startsWith(" CHANGE_LAYER")) {
      if (!this.hasCounter) this.startLayer(this.layer + 1);
    } else if (text.startsWith("Z:")) this.layerHeights[this.layer + (this.hasCounter ? 1 : 0)] = Number(text.slice(2)) || 0;
    else if (text.startsWith(" filament_colour =")) this.colours = text.slice(18).split(";").map((colour) => colour.trim());
    else if (text.startsWith(" filament_type = ")) this.material = text.slice(17).trim();
    else if (text.includes("total filament used [g] = ")) this.grams = Number(text.split("total filament used [g] = ")[1]);
    else if (text.startsWith(" estimated printing time (normal mode) =")) this.totalSeconds = durationOf(text.slice(40));
  }

  setFeature(words) {
    this.feature = Math.max(0, features.indexOf(featureOfWords[words.trim().toLowerCase()] ?? "other"));
  }

  setSize(name, words) {
    const size = Number(words);
    if (size > 0 && size < 2.5) this[name] = size;
  }

  // macro takes a line in Klipper's own words. The printer counts its layers
  // from CURRENT_LAYER, so once a file has it, it is the count.
  macro(line) {
    const layer = /^SET_PRINT_STATS_INFO .*CURRENT_LAYER=(\d+)/.exec(line);
    if (layer) {
      if (!this.hasCounter && Number(layer[1]) <= 1) this.recount();
      this.startLayer(Number(layer[1]));
      return;
    }
    const acceleration = /^SET_VELOCITY_LIMIT .*ACCEL=(\d+)/.exec(line);
    if (acceleration && Number(acceleration[1]) > 0) this.acceleration = Number(acceleration[1]);
  }

  // recount starts the layers again when the printer's own count begins.
  recount() {
    this.hasCounter = true;
    this.layer = 0;
    this.layerMoves = [0];
    const first = this.layerHeights[1] ?? 0;
    this.layerHeights = [0];
    this.firstHeight = first;
  }
}

function cellOf(x, y) {
  const column = Math.max(0, Math.min(coverCells - 1, Math.floor((x + beadOffsetMillimetres) / coverCellMillimetres)));
  const row = Math.max(0, Math.min(coverCells - 1, Math.floor((y + beadOffsetMillimetres) / coverCellMillimetres)));
  return row * coverCells + column;
}

export function durationOf(words) {
  const units = { d: 86400, h: 3600, m: 60, s: 1 };
  let seconds = 0;
  for (const [, count, unit] of words.matchAll(/(\d+)\s*([dhms])/g)) seconds += Number(count) * units[unit];
  return seconds;
}

// readLines walks the bytes once. Numbers are read by hand: a file has a
// million of them, and a string for each is most of the time.
function readLines(bytes, reader) {
  const decoder = new TextDecoder();
  const given = [];
  let at = 0;
  while (at < bytes.length) {
    const first = bytes[at];
    if (first === semicolon) {
      const end = lineEnd(bytes, at);
      const second = bytes[at + 1];
      // A file ends with thousands of settings: only the words comment() knows start like this.
      if (end - at < 400 || second === space) reader.comment(decoder.decode(bytes.subarray(at + 1, Math.min(end, at + 400))).trimEnd());
      at = end + 1;
    } else if (first === G || first === M || first === T) {
      const digit = bytes[at + 1];
      if (digit >= zero && digit <= nine) at = readCommand(bytes, at, given, reader);
      else at = lineEnd(bytes, at) + 1;
    } else if (first === S) {
      const end = lineEnd(bytes, at);
      reader.macro(decoder.decode(bytes.subarray(at, Math.min(end, at + 200))));
      at = end + 1;
    } else if (first === space || first === 9 || first === 13 || first === newline) at++;
    else at = lineEnd(bytes, at) + 1;
  }
}

function lineEnd(bytes, at) {
  const end = bytes.indexOf(newline, at);
  return end < 0 ? bytes.length : end;
}

function readCommand(bytes, start, given, reader) {
  let at = start;
  let [letter, number] = [0, 0];
  for (const known of [S, X, Y, Z, E, F, I, J, R, P]) given[known] = undefined;
  while (at < bytes.length) {
    const word = bytes[at];
    if (word === newline) break;
    if (word === semicolon) {
      at = lineEnd(bytes, at);
      break;
    }
    if (word < 65 || word > 90) {
      at++;
      continue;
    }
    at++;
    let [sign, value, scale, hasDigits] = [1, 0, 0, false];
    for (; at < bytes.length; at++) {
      const digit = bytes[at];
      if (digit >= zero && digit <= nine) {
        hasDigits = true;
        value = value * 10 + digit - zero;
        if (scale) scale *= 10;
      } else if (digit === point) scale = 1;
      else if (digit === minus) sign = -1;
      else if (digit !== plus) break;
    }
    const read = (sign * value) / (scale || 1);
    if (!letter) [letter, number] = [word, read];
    else if (hasDigits) given[word] = read;
  }
  reader.command(letter, number, given);
  return at + 1;
}

// stretch fits the times to the slicer's own estimate: at each mark it left
// in the file the time that remains is known, and the moves between two
// marks share the difference. The marks are whole minutes, so the one that says
// none remain comes while the last layers are still to be laid: it is left out.
export function stretch(times, anchors, totalSeconds) {
  const marks = [];
  for (const [move, remaining] of anchors) {
    if (move <= 0 || move >= times.length || remaining <= 0 || remaining >= totalSeconds) continue;
    const seconds = totalSeconds - remaining;
    const before = marks.at(-1);
    if (before && (move <= before.move || seconds <= before.seconds)) continue;
    marks.push({ move, seconds });
  }
  const fitted = new Float32Array(times.length);
  if (!totalSeconds || marks.length < 2) {
    fitted.set(times);
    return fitted;
  }
  let [move, seconds] = [0, 0];
  for (const mark of [...marks, { move: times.length, seconds: totalSeconds }]) {
    const start = move === 0 ? 0 : times[move - 1];
    const span = times[mark.move - 1] - start;
    const scale = span > 0 ? (mark.seconds - seconds) / span : 0;
    for (; move < mark.move; move++) fitted[move] = seconds + (times[move] - start) * scale;
    seconds = mark.seconds;
  }
  return fitted;
}

// split puts the beads into two runs that both keep the print's order: the
// shell, which can be seen when the part is finished, and the inside, which
// is hidden once more layers lie on it.
function split(reader) {
  const words = reader.beadWords.done();
  const each = reader.beadWords.width;
  const count = reader.beadWords.length;
  const isShell = new Uint8Array(count);
  let shellCount = 0;
  for (let bead = 0; bead < count; bead++) {
    const at = bead * each;
    const middle = cellOf(
      (words[at] + words[at + 2]) / 2 / beadUnitsPerMillimetre - beadOffsetMillimetres,
      (words[at + 1] + words[at + 3]) / 2 / beadUnitsPerMillimetre - beadOffsetMillimetres,
    );
    const isHidden = insideFeatures.has(words[at + 7] & 255) && reader.cover[middle] > reader.beadLayers.values[bead] + coverLayers;
    if (isHidden) continue;
    isShell[bead] = 1;
    shellCount++;
  }
  const layers = reader.layer + 2;
  const run = (wanted, length) => ({
    beads: new Uint16Array(length * each), moves: new Uint32Array(length), layerStarts: new Uint32Array(layers), length: 0, wanted,
  });
  const runs = [run(1, shellCount), run(0, count - shellCount)];
  for (const each_ of runs) fill(each_, words, each, isShell, reader);
  return runs.map(({ beads, moves, layerStarts }) => ({ beads, moves, layerStarts }));
}

function fill(run, words, each, isShell, reader) {
  let layer = 0;
  for (let bead = 0; bead < isShell.length; bead++) {
    if (isShell[bead] !== run.wanted) continue;
    while (layer < reader.beadLayers.values[bead]) run.layerStarts[++layer] = run.length;
    run.beads.set(words.subarray(bead * each, (bead + 1) * each), run.length * each);
    run.moves[run.length++] = reader.beadMoves.values[bead];
  }
  while (layer < run.layerStarts.length - 1) run.layerStarts[++layer] = run.length;
}

// readGcode turns a file into a toolpath, or null when it lays no filament.
export function readGcode(bytes) {
  const reader = new Reader(bytes.length > largeFileBytes ? mergeToleranceLargeMillimetres : mergeToleranceMillimetres);
  readLines(bytes, reader);
  if (reader.beadWords.length === 0 || reader.layer === 0) return null;
  const [shell, inside] = split(reader);
  if (reader.firstHeight) reader.layerHeights[1] = reader.firstHeight;
  const times = stretch(reader.times.done(), reader.anchors, reader.totalSeconds);
  return {
    layerCount: reader.layer,
    estimatedSeconds: reader.totalSeconds,
    material: reader.material,
    grams: reader.grams,
    layerMoves: Uint32Array.from([...reader.layerMoves, reader.points.length]),
    layerHeights: Float32Array.from({ length: reader.layer + 1 }, (_, layer) => reader.layerHeights[layer] ?? 0),
    points: reader.points.done(),
    times,
    kinds: reader.kinds.done(),
    shell,
    inside,
    beadCount: reader.beadWords.length,
    bounds: { lowest: [...reader.lowest, 0], highest: reader.highest },
    features: [...reader.featuresSeen].sort((a, b) => a - b).map((index) => features[index]),
    tools: [...reader.toolsSeen].sort((a, b) => a - b),
    colours: reader.colours,
    speedMaximum: reader.speedMaximum,
    totalSeconds: reader.totalSeconds || times.at(-1),
  };
}
