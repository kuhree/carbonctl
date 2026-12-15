// Orthographic view of a square plate and a schematic stack. The two
// front faces meet at x = 0. Each pixel maps back to plate coordinates.
const vertex = `
attribute vec2 position;
varying vec2 point;
void main() {
  point = position * vec2(1.666667, 1.0) + vec2(0.0, 0.09);
  gl_Position = vec4(position, 0.0, 1.0);
}`;

const fragment = `
precision mediump float;
varying vec2 point;
uniform float height;
uniform float progress;

vec2 surface(float z) {
  float x = point.x / 1.44;
  float y = (point.y - z) / 0.71;
  return vec2(x + y, y - x);
}

float edge(vec2 uv) {
  return max(abs(uv.x), abs(uv.y));
}

vec3 plate(vec2 uv) {
  float rim = edge(uv);
  vec3 steel = vec3(0.17, 0.215, 0.24) + 0.11 * uv.y;
  vec2 grid = abs(fract(uv * 8.0 + 0.5) - 0.5);
  float line = 1.0 - smoothstep(0.015, 0.065, min(grid.x, grid.y));
  steel += line * 0.13;
  if (rim > 0.945) steel = vec3(0.25, 0.3, 0.32);
  if (rim > 0.98 || abs(rim - 0.945) < 0.005) steel += 0.32;
  if (height > 0.0) {
    float shadow = edge(uv + vec2(0.035, 0.1 * height));
    steel *= 0.42 + 0.58 * smoothstep(0.41, 0.57, shadow);
  }
  return steel;
}

void main() {
  float x = abs(point.x) / 1.44;
  float front = point.y - 0.71 * (x - 1.0);
  vec3 color = vec3(0.0);
  float alpha = 1.0;
  if (edge(surface(0.0)) <= 1.0) {
    color = plate(surface(0.0));
  } else if (x <= 1.0 && front < 0.0 && front > -0.105) {
    color = vec3(0.105, 0.14, 0.16);
    if (point.x < 0.0) color += 0.09;
    if (front < -0.075) color *= 0.55;
    if (abs(front + 0.04) < 0.012 && x < 0.92 && x > 0.08 && point.x < 0.0) {
      color = (0.92 - x) < progress * 0.84 ? vec3(0.32, 1.0, 0.8) : vec3(0.08);
    }
  } else {
    alpha = 0.0;
  }

  const float radius = 0.44;
  float z = 0.025 + height * 0.65;
  float side = point.y - 0.71 * (x - radius);
  if (height > 0.0 && x <= radius && side >= 0.0) {
    if (side < z) {
      alpha = 1.0;
      color = point.x < 0.0 ? vec3(0.04, 0.57, 0.47) : vec3(0.025, 0.37, 0.34);
      color *= 0.72 + 0.33 * side / z + 0.06 * cos(side * 300.0);
      if (side > z - 0.024) color = vec3(0.55, 1.0, 0.82);
    } else if (edge(surface(z)) <= radius) {
      alpha = 1.0;
      vec2 top = surface(z);
      color = vec3(0.28, 0.78, 0.63) + 0.13 * top.y + 0.04 * cos(top.x * 160.0);
      if (edge(top) > radius - 0.018) color += 0.14;
    }
  }
  gl_FragColor = vec4(color, alpha);
}`;

function renderer(gl) {
  const program = gl.createProgram();
  for (const [type, source] of [[gl.VERTEX_SHADER, vertex], [gl.FRAGMENT_SHADER, fragment]]) {
    const shader = gl.createShader(type);
    gl.shaderSource(shader, source);
    gl.compileShader(shader);
    gl.attachShader(program, shader);
    gl.deleteShader(shader);
  }
  gl.linkProgram(program);
  if (!gl.getProgramParameter(program, gl.LINK_STATUS)) {
    gl.deleteProgram(program);
    return null;
  }
  gl.useProgram(program);
  const position = gl.getAttribLocation(program, "position");
  gl.bindBuffer(gl.ARRAY_BUFFER, gl.createBuffer());
  gl.bufferData(gl.ARRAY_BUFFER, new Float32Array([-1, -1, 3, -1, -1, 3]), gl.STATIC_DRAW);
  gl.enableVertexAttribArray(position);
  gl.vertexAttribPointer(position, 2, gl.FLOAT, false, 0, 0);
  const height = gl.getUniformLocation(program, "height");
  const progress = gl.getUniformLocation(program, "progress");
  return (scene) => {
    gl.uniform1f(height, scene.height);
    gl.uniform1f(progress, scene.progress);
    gl.clear(gl.COLOR_BUFFER_BIT);
    gl.drawArrays(gl.TRIANGLES, 0, 3);
  };
}

// No animation loop or interpolation, including under reduced motion.
// Keep the page's text and progress bar usable without a graphics context.
export function bedView(canvas) {
  const gl = canvas.getContext("webgl", { depth: false, antialias: false });
  if (!gl) return () => {};
  let draw = renderer(gl);
  let last;
  canvas.addEventListener("webglcontextlost", (event) => {
    event.preventDefault();
    canvas.hidden = true;
    draw = null;
  });
  canvas.addEventListener("webglcontextrestored", () => {
    draw = renderer(gl);
    if (last && draw) {
      draw(last);
      canvas.hidden = false;
    }
  });
  return (scene) => {
    if (scene.height === last?.height && scene.progress === last?.progress) return;
    last = scene;
    if (!draw) return;
    draw(scene);
    canvas.hidden = false;
  };
}
