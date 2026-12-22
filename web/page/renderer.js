// Draws the printer, the part and the head with WebGL 2. Shell: it draws the
// frame it is given and decides nothing about the print.
//
// What stands still (the printer, the finished layers) is drawn once into a
// picture with its depth, and copied under what moves in each frame. What is
// still to print is a second picture, and what is drawn see-through (the head,
// where it would hide the part) a third. The last step lays them together and
// draws the outlines, from jumps in depth and in the way surfaces face.

import { paletteSize } from "./colours.js";
import { beadBytes, beadOffsetMillimetres, beadSizeUnitsPerMillimetre, beadSpeedUnits, beadUnitsPerMillimetre } from "./gcode.js";

const samplesAcrossMaximum = 2; // each pixel is drawn as a square of this many
const pixelRatioMaximum = 2.5; // a denser screen shows no more of it
const pixelsMaximum = 6e6; // of one picture, whatever the screen
const beadsWithEndsMaximum = 250000; // above it beads are drawn without their end faces

const surfaceOutput = `
layout(location = 0) out vec4 colour;
layout(location = 1) out vec4 shape;
uniform vec2 range;
vec2 fold(vec3 n) {
  n /= abs(n.x) + abs(n.y) + abs(n.z);
  vec2 p = n.z >= 0.0 ? n.xy : (1.0 - abs(n.yx)) * vec2(n.x >= 0.0 ? 1.0 : -1.0, n.y >= 0.0 ? 1.0 : -1.0);
  return p * 0.5 + 0.5;
}
void write(vec3 rgb, vec3 facing, float along) {
  float d = clamp((along - range.x) / (range.y - range.x), 0.0, 0.9999) * 255.0;
  colour = vec4(rgb, 1.0);
  shape = vec4(fold(facing), floor(d) / 255.0, fract(d));
}
// A light over the viewer's left shoulder, a weak one from the right, and
// the open top.
vec3 lit(vec3 rgb, vec3 n) {
  float key = max(0.0, dot(n, normalize(vec3(-0.45, -0.7, 0.75))));
  float fill = max(0.0, dot(n, normalize(vec3(0.8, -0.25, 0.3))));
  return rgb * (0.42 + 0.46 * key + 0.16 * fill + 0.12 * n.z);
}`;

const meshVertex = `#version 300 es
layout(location = 0) in vec3 position;
layout(location = 1) in vec3 normal;
uniform mat4 matrix;
uniform vec3 place;
out vec3 facing;
out float along;
void main() {
  gl_Position = matrix * vec4(position + place, 1.0);
  facing = normal;
  along = gl_Position.w;
}`;

const meshFragment = `#version 300 es
precision highp float;
in vec3 facing;
in float along;
uniform vec3 tint;
${surfaceOutput}
void main() {
  vec3 n = normalize(facing);
  write(lit(tint, n), n, along);
}`;

// A bead's profile is a wall with sloping shoulders: seen from the side its
// layers show as lines, seen from above its lines do.
const beadVertex = `#version 300 es
layout(location = 0) in vec4 ends;
layout(location = 1) in vec2 topAndSpeed;
layout(location = 2) in vec4 sizes;
uniform mat4 matrix;
uniform vec3 place;
uniform int lastBead;
uniform float lastPart;
uniform int paint;
uniform float speedMaximum;
uniform vec3 palette[${paletteSize}];
uniform vec3 ramp[5];
out vec3 facing;
flat out vec3 broad;
out vec3 tint;
out float along;
const vec2 profile[5] = vec2[5](vec2(-0.5, 0.0), vec2(-0.5, 0.55), vec2(0.0, 1.0), vec2(0.5, 0.55), vec2(0.5, 0.0));
const vec2 facings[5] = vec2[5](vec2(-1.0, 0.0), vec2(-0.93, 0.37), vec2(0.0, 1.0), vec2(0.93, 0.37), vec2(1.0, 0.0));
vec3 rampAt(float part) {
  float at = clamp(part, 0.0, 1.0) * 4.0;
  int low = int(min(at, 3.0));
  return mix(ramp[low], ramp[low + 1], at - float(low));
}
void main() {
  vec2 from = ends.xy / ${beadUnitsPerMillimetre}.0 - ${beadOffsetMillimetres}.0;
  vec2 to = ends.zw / ${beadUnitsPerMillimetre}.0 - ${beadOffsetMillimetres}.0;
  if (gl_InstanceID == lastBead) to = mix(from, to, lastPart);
  float width = sizes.x / ${beadSizeUnitsPerMillimetre}.0;
  float height = sizes.y / ${beadSizeUnitsPerMillimetre}.0;
  vec2 path = to - from;
  float size = length(path);
  vec2 direction = size > 0.0001 ? path / size : vec2(1.0, 0.0);
  vec2 side = vec2(direction.y, -direction.x);
  int corner = gl_VertexID % 5;
  bool isEnd = gl_VertexID >= 5;
  vec2 shape2 = profile[corner];
  vec2 flat2 = (isEnd ? to + direction * width * 0.35 : from - direction * width * 0.35) + side * shape2.x * width;
  float top = topAndSpeed.x / ${beadUnitsPerMillimetre}.0;
  gl_Position = matrix * vec4(vec3(flat2, top - height + shape2.y * height) + place, 1.0);
  along = gl_Position.w;
  facing = vec3(side * facings[corner].x, facings[corner].y);
  int feature = int(sizes.z);
  bool isWall = feature >= 1 && feature <= 3 || feature == 10;
  broad = isWall ? vec3(side, 0.0) : vec3(0.0, 0.0, 1.0);
  if (paint == 0) tint = palette[int(sizes.w) % ${paletteSize}];
  else if (paint == 1) tint = palette[feature % ${paletteSize}];
  else tint = rampAt(topAndSpeed.y / ${beadSpeedUnits}.0 / speedMaximum);
}`;

const beadFragment = `#version 300 es
precision highp float;
in vec3 facing;
flat in vec3 broad;
in vec3 tint;
in float along;
uniform vec3 toEye;
${surfaceOutput}
void main() {
  vec3 n = normalize(facing);
  vec3 wide = dot(broad, toEye) < 0.0 ? -broad : broad;
  write(lit(tint, n), wide, along);
}`;

const screenVertex = `#version 300 es
out vec2 middle;
void main() {
  middle = vec2(gl_VertexID == 1 ? 2.0 : 0.0, gl_VertexID == 2 ? 2.0 : 0.0);
  gl_Position = vec4(middle * 2.0 - 1.0, 0.0, 1.0);
}`;

const composeFragment = `#version 300 es
precision highp float;
in vec2 middle;
vec2 at;
uniform sampler2D solidColour, solidShape, ghostColour, ghostShape, veilColour, veilShape;
uniform vec2 range;
uniform vec2 step1;
uniform vec3 ink;
uniform vec3 ghostInk;
uniform float lineStrength;
out vec4 result;
vec3 unfold(vec2 packed) {
  vec2 p = packed * 2.0 - 1.0;
  vec3 n = vec3(p, 1.0 - abs(p.x) - abs(p.y));
  if (n.z < 0.0) n.xy = (1.0 - abs(n.yx)) * vec2(n.x >= 0.0 ? 1.0 : -1.0, n.y >= 0.0 ? 1.0 : -1.0);
  return normalize(n);
}
float depthOf(sampler2D shape, vec2 where) {
  vec4 s = texture(shape, where);
  return s.z == 0.0 && s.w == 0.0 ? range.y : mix(range.x, range.y, s.z + s.w / 255.0);
}
float edge(sampler2D shape) {
  float centre = depthOf(shape, at);
  vec2 x = vec2(step1.x, 0.0), y = vec2(0.0, step1.y);
  float left = depthOf(shape, at - x), right = depthOf(shape, at + x);
  float down = depthOf(shape, at - y), up = depthOf(shape, at + y);
  float jump = max(abs(left + right - 2.0 * centre), abs(down + up - 2.0 * centre)) / centre;
  float line = smoothstep(0.004, 0.012, jump);
  if (centre < range.y) {
    vec3 n = unfold(texture(shape, at).xy);
    float turned = 0.0;
    if (right < range.y) turned = max(turned, 1.0 - dot(n, unfold(texture(shape, at + x).xy)));
    if (up < range.y) turned = max(turned, 1.0 - dot(n, unfold(texture(shape, at + y).xy)));
    line = max(line, 0.6 * smoothstep(0.12, 0.4, turned));
  }
  return line;
}
// cover is how much of a see-through picture is laid over this point: a thin
// tint and its outlines, where nothing solid stands before it.
float cover(sampler2D colour, sampler2D shape, bool isEmpty, float tint, float outline) {
  if (!isEmpty && depthOf(shape, at) >= depthOf(solidShape, at)) return 0.0;
  return max(texture(colour, at).a * tint, edge(shape) * outline);
}
// A line inside a surface is a darker shade of it, or a lighter one where the
// surface is dark; a line against nothing is ink.
vec4 laidAt() {
  vec4 solid = texture(solidColour, at);
  bool isEmpty = solid.a < 0.01;
  float line = edge(solidShape);
  float light = dot(solid.rgb, vec3(0.3, 0.6, 0.1)) / max(solid.a, 0.01);
  vec3 shade = mix(solid.rgb + 0.16, solid.rgb * 0.5, smoothstep(0.2, 0.32, light));
  vec4 laid = isEmpty ? vec4(ink * line * lineStrength, line * lineStrength) : vec4(mix(solid.rgb, shade, line), solid.a);
  float ghost = cover(ghostColour, ghostShape, isEmpty, 0.1, 0.65);
  float veil = cover(veilColour, veilShape, isEmpty, 0.16, 0.8);
  laid = vec4(laid.rgb * (1.0 - ghost) + ghostInk * ghost, laid.a + ghost * (1.0 - laid.a));
  return vec4(laid.rgb * (1.0 - veil) + ink * veil, laid.a + veil * (1.0 - laid.a));
}
void main() {
  result = vec4(0.0);
  for (int corner = 0; corner < 4; corner++) {
    at = middle + (vec2(corner & 1, corner >> 1) - 0.5) * step1 * 0.5;
    result += laidAt() * 0.25;
  }
}`;

function programOf(gl, vertex, fragment) {
  const program = gl.createProgram();
  for (const [type, source] of [[gl.VERTEX_SHADER, vertex], [gl.FRAGMENT_SHADER, fragment]]) {
    const shader = gl.createShader(type);
    gl.shaderSource(shader, source);
    gl.compileShader(shader);
    if (!gl.getShaderParameter(shader, gl.COMPILE_STATUS) && !gl.isContextLost()) {
      throw new Error(`renderer: ${gl.getShaderInfoLog(shader)}`);
    }
    gl.attachShader(program, shader);
    gl.deleteShader(shader);
  }
  gl.linkProgram(program);
  const uniforms = {};
  const count = gl.getProgramParameter(program, gl.ACTIVE_UNIFORMS) ?? 0;
  for (let index = 0; index < count; index++) {
    const name = gl.getActiveUniform(program, index).name.replace("[0]", "");
    uniforms[name] = gl.getUniformLocation(program, name);
  }
  return { program, uniforms };
}

// pictureOf is an off-screen picture: colour, shape and depth.
function pictureOf(gl, width, height) {
  const frame = gl.createFramebuffer();
  gl.bindFramebuffer(gl.FRAMEBUFFER, frame);
  const textures = [gl.COLOR_ATTACHMENT0, gl.COLOR_ATTACHMENT1].map((attachment) => {
    const texture = gl.createTexture();
    gl.bindTexture(gl.TEXTURE_2D, texture);
    gl.texStorage2D(gl.TEXTURE_2D, 1, gl.RGBA8, width, height);
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, gl.NEAREST);
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MAG_FILTER, gl.NEAREST);
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_S, gl.CLAMP_TO_EDGE);
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_T, gl.CLAMP_TO_EDGE);
    gl.framebufferTexture2D(gl.FRAMEBUFFER, attachment, gl.TEXTURE_2D, texture, 0);
    return texture;
  });
  const depth = gl.createRenderbuffer();
  gl.bindRenderbuffer(gl.RENDERBUFFER, depth);
  gl.renderbufferStorage(gl.RENDERBUFFER, gl.DEPTH_COMPONENT24, width, height);
  gl.framebufferRenderbuffer(gl.FRAMEBUFFER, gl.DEPTH_ATTACHMENT, gl.RENDERBUFFER, depth);
  gl.drawBuffers([gl.COLOR_ATTACHMENT0, gl.COLOR_ATTACHMENT1]);
  return { frame, textures, depth };
}

// The corners of a bead: two rings of five, joined by four faces, and the
// two ends after them so they can be left out.
const beadCorners = new Uint8Array([
  0, 5, 1, 1, 5, 6, 1, 6, 2, 2, 6, 7, 2, 7, 3, 3, 7, 8, 3, 8, 4, 4, 8, 9,
  0, 1, 2, 0, 2, 3, 0, 3, 4, 5, 7, 6, 5, 8, 7, 5, 9, 8,
]);
const beadCornersWithoutEnds = 24;

export class Renderer {
  constructor(canvas) {
    const gl = canvas.getContext("webgl2", { antialias: false, depth: false, premultipliedAlpha: true, powerPreference: "low-power" });
    if (!gl) throw new Error("renderer: this browser has no WebGL 2");
    this.gl = gl;
    this.canvas = canvas;
    this.mesh = programOf(gl, meshVertex, meshFragment);
    this.beads = programOf(gl, beadVertex, beadFragment);
    this.compose = programOf(gl, screenVertex, composeFragment);
    this.corners = gl.createBuffer();
    this.empty = gl.createVertexArray();
    this.parts = {};
    this.runs = null;
    this.pictures = null;
    this.samplesAcross = samplesAcrossMaximum;
    gl.enable(gl.DEPTH_TEST);
  }

  setModel(parts) {
    const gl = this.gl;
    for (const [name, part] of Object.entries(parts)) {
      this.parts[name] = {
        place: part.place,
        surfaces: part.surfaces.map(({ positions, normals, indices, colour }) => {
          const array = gl.createVertexArray();
          gl.bindVertexArray(array);
          for (const [location, values] of [positions, normals].entries()) {
            gl.bindBuffer(gl.ARRAY_BUFFER, gl.createBuffer());
            gl.bufferData(gl.ARRAY_BUFFER, values, gl.STATIC_DRAW);
            gl.enableVertexAttribArray(location);
            gl.vertexAttribPointer(location, 3, gl.FLOAT, false, 0, 0);
          }
          gl.bindBuffer(gl.ELEMENT_ARRAY_BUFFER, gl.createBuffer());
          gl.bufferData(gl.ELEMENT_ARRAY_BUFFER, Uint32Array.from(indices), gl.STATIC_DRAW);
          return { array, count: indices.length, colour };
        }),
      };
    }
    gl.bindVertexArray(null);
  }

  // setToolpath puts the beads on the graphics card, or clears them for null.
  setToolpath(toolpath) {
    const gl = this.gl;
    for (const run of Object.values(this.runs ?? {})) {
      gl.deleteBuffer(run.buffer);
      gl.deleteVertexArray(run.array);
    }
    this.runs = null;
    if (!toolpath) return;
    this.hasEnds = toolpath.beadCount <= beadsWithEndsMaximum;
    this.runs = {};
    for (const name of ["shell", "inside"]) {
      const array = gl.createVertexArray();
      gl.bindVertexArray(array);
      const buffer = gl.createBuffer();
      gl.bindBuffer(gl.ARRAY_BUFFER, buffer);
      gl.bufferData(gl.ARRAY_BUFFER, toolpath[name].beads, gl.STATIC_DRAW);
      for (const location of [0, 1, 2]) {
        gl.enableVertexAttribArray(location);
        gl.vertexAttribDivisor(location, 1);
      }
      gl.bindBuffer(gl.ELEMENT_ARRAY_BUFFER, this.corners);
      gl.bufferData(gl.ELEMENT_ARRAY_BUFFER, beadCorners, gl.STATIC_DRAW);
      this.runs[name] = { array, buffer };
    }
    gl.bindVertexArray(null);
  }

  // resize fits the pictures to the canvas on the screen. It answers whether
  // they are new, and so empty.
  resize(cssWidth, cssHeight, screenRatio) {
    const gl = this.gl;
    const pixelRatio = Math.min(pixelRatioMaximum, screenRatio);
    const [width, height] = [Math.round(cssWidth * pixelRatio), Math.round(cssHeight * pixelRatio)];
    const across = Math.min(this.samplesAcross, Math.sqrt(pixelsMaximum / (width * height)));
    const size = [Math.round(width * across), Math.round(height * across)];
    if (this.pictures && this.canvas.width === width && this.canvas.height === height) return false;
    [this.canvas.width, this.canvas.height] = [width, height];
    for (const picture of Object.values(this.pictures ?? {})) {
      gl.deleteFramebuffer(picture.frame);
      gl.deleteRenderbuffer(picture.depth);
      for (const texture of picture.textures) gl.deleteTexture(texture);
    }
    this.size = size;
    this.pictures = { still: pictureOf(gl, ...size), moving: pictureOf(gl, ...size), ghost: pictureOf(gl, ...size), veil: pictureOf(gl, ...size) };
    return true;
  }

  // simplify gives up the smoother edges, for a device that cannot keep up.
  simplify() {
    if (this.samplesAcross === 1) return;
    this.samplesAcross = 1;
    this.canvas.width = 0;
  }

  into(name) {
    const gl = this.gl;
    gl.bindFramebuffer(gl.FRAMEBUFFER, this.pictures[name].frame);
    gl.viewport(0, 0, ...this.size);
  }

  clear() {
    const gl = this.gl;
    gl.clearBufferfv(gl.COLOR, 0, [0, 0, 0, 0]);
    gl.clearBufferfv(gl.COLOR, 1, [0, 0, 0, 0]);
    gl.clearBufferfv(gl.DEPTH, 0, [1]);
  }

  drawParts(camera, items) {
    const gl = this.gl;
    const { program, uniforms } = this.mesh;
    gl.useProgram(program);
    gl.uniformMatrix4fv(uniforms.matrix, false, camera.matrix);
    gl.uniform2f(uniforms.range, camera.near, camera.far);
    for (const { name, offset = [0, 0, 0], colour } of items) {
      const part = this.parts[name];
      if (!part) continue;
      gl.uniform3fv(uniforms.place, part.place.map((value, axis) => value + offset[axis]));
      for (const surface of part.surfaces) {
        gl.uniform3fv(uniforms.tint, colour ?? surface.colour);
        gl.bindVertexArray(surface.array);
        gl.drawElements(gl.TRIANGLES, surface.count, gl.UNSIGNED_INT, 0);
      }
    }
  }

  // drawBeads draws stretches of a run: { run, from, to, lastPart }. With
  // lastPart, the last bead reaches only that far.
  drawBeads(camera, place, look, stretches) {
    if (!this.runs) return;
    const gl = this.gl;
    const { program, uniforms } = this.beads;
    gl.useProgram(program);
    gl.uniformMatrix4fv(uniforms.matrix, false, camera.matrix);
    gl.uniform2f(uniforms.range, camera.near, camera.far);
    gl.uniform3fv(uniforms.place, place);
    gl.uniform3fv(uniforms.toEye, camera.back);
    gl.uniform1i(uniforms.paint, look.paint);
    gl.uniform1f(uniforms.speedMaximum, look.speedMaximum);
    gl.uniform3fv(uniforms.palette, look.palette);
    gl.uniform3fv(uniforms.ramp, look.ramp);
    for (const { run, from, to, lastPart } of stretches) {
      if (to <= from) continue;
      gl.bindVertexArray(this.runs[run].array);
      gl.bindBuffer(gl.ARRAY_BUFFER, this.runs[run].buffer);
      const start = from * beadBytes;
      gl.vertexAttribPointer(0, 4, gl.UNSIGNED_SHORT, false, beadBytes, start);
      gl.vertexAttribPointer(1, 2, gl.UNSIGNED_SHORT, false, beadBytes, start + 8);
      gl.vertexAttribPointer(2, 4, gl.UNSIGNED_BYTE, false, beadBytes, start + 12);
      gl.uniform1i(uniforms.lastBead, lastPart === undefined ? -1 : to - from - 1);
      gl.uniform1f(uniforms.lastPart, lastPart ?? 1);
      gl.drawElementsInstanced(gl.TRIANGLES, this.hasEnds ? beadCorners.length : beadCornersWithoutEnds, gl.UNSIGNED_BYTE, 0, to - from);
    }
  }

  // draw makes one frame. `still` and `ghost` are drawn again only when
  // their pictures are out of date.
  draw(frame) {
    const gl = this.gl;
    const { camera, look } = frame;
    for (const name of ["still", "ghost"]) {
      if (!frame[name].isStale) continue;
      this.into(name);
      this.clear();
      this.drawParts(camera, frame[name].parts);
      this.drawBeads(camera, frame.bedPlace, look, frame[name].beads);
    }
    const [width, height] = this.size;
    gl.bindFramebuffer(gl.READ_FRAMEBUFFER, this.pictures.still.frame);
    gl.bindFramebuffer(gl.DRAW_FRAMEBUFFER, this.pictures.moving.frame);
    for (const [index, attachment] of [gl.COLOR_ATTACHMENT0, gl.COLOR_ATTACHMENT1].entries()) {
      gl.readBuffer(attachment);
      gl.drawBuffers(index === 0 ? [attachment, gl.NONE] : [gl.NONE, attachment]);
      gl.blitFramebuffer(0, 0, width, height, 0, 0, width, height, gl.COLOR_BUFFER_BIT, gl.NEAREST);
    }
    gl.blitFramebuffer(0, 0, width, height, 0, 0, width, height, gl.DEPTH_BUFFER_BIT, gl.NEAREST);
    gl.drawBuffers([gl.COLOR_ATTACHMENT0, gl.COLOR_ATTACHMENT1]);
    this.into("moving");
    this.drawBeads(camera, frame.bedPlace, look, frame.moving.beads);
    this.drawParts(camera, frame.moving.parts);
    this.into("veil");
    this.clear();
    this.drawParts(camera, frame.veil.parts);
    this.lay(camera, frame);
  }

  lay(camera, frame) {
    const gl = this.gl;
    const { program, uniforms } = this.compose;
    gl.bindFramebuffer(gl.FRAMEBUFFER, null);
    gl.viewport(0, 0, this.canvas.width, this.canvas.height);
    gl.disable(gl.DEPTH_TEST);
    gl.useProgram(program);
    const { moving, ghost, veil } = this.pictures;
    const textures = [moving, ghost, veil].flatMap((picture) => picture.textures);
    for (const [unit, name] of ["solidColour", "solidShape", "ghostColour", "ghostShape", "veilColour", "veilShape"].entries()) {
      gl.activeTexture(gl.TEXTURE0 + unit);
      gl.bindTexture(gl.TEXTURE_2D, textures[unit]);
      gl.uniform1i(uniforms[name], unit);
    }
    gl.uniform2f(uniforms.range, camera.near, camera.far);
    gl.uniform2f(uniforms.step1, 1 / this.canvas.width, 1 / this.canvas.height);
    gl.uniform3fv(uniforms.ink, frame.ink);
    gl.uniform3fv(uniforms.ghostInk, frame.ghostInk);
    gl.uniform1f(uniforms.lineStrength, frame.lineStrength);
    gl.bindVertexArray(this.empty);
    gl.drawArrays(gl.TRIANGLES, 0, 3);
    gl.enable(gl.DEPTH_TEST);
  }
}
