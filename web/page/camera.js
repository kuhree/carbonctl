// The preview's camera: a perspective view that turns about a point. Pure.
// Lengths are millimetres and matrices are column by column, as WebGL has
// them. Z is up, as the printer has it.

const fieldOfView = (28 * Math.PI) / 180;
export const pitchMinimum = 0.02;
export const pitchMaximum = 1.55;

export function multiply(a, b) {
  const product = new Float32Array(16);
  for (let column = 0; column < 4; column++) {
    for (let row = 0; row < 4; row++) {
      let sum = 0;
      for (let k = 0; k < 4; k++) sum += a[k * 4 + row] * b[column * 4 + k];
      product[column * 4 + row] = sum;
    }
  }
  return product;
}

// cameraOf turns an orbit into what the shaders need. Yaw 0 looks from the
// front; a positive yaw walks to the right.
export function cameraOf({ yaw, pitch, distance, target, zoom = 1 }, aspect) {
  const [cosYaw, sinYaw, cosPitch, sinPitch] = [Math.cos(yaw), Math.sin(yaw), Math.cos(pitch), Math.sin(pitch)];
  const back = [sinYaw * cosPitch, -cosYaw * cosPitch, sinPitch];
  const right = [cosYaw, sinYaw, 0];
  const up = [-sinYaw * sinPitch, cosYaw * sinPitch, cosPitch];
  const eye = target.map((value, axis) => value + back[axis] * distance);
  const dot = (axis) => axis[0] * eye[0] + axis[1] * eye[1] + axis[2] * eye[2];
  const view = new Float32Array([
    right[0], up[0], back[0], 0,
    right[1], up[1], back[1], 0,
    right[2], up[2], back[2], 0,
    -dot(right), -dot(up), -dot(back), 1,
  ]);
  const near = Math.max(4, distance - 300);
  const far = distance + 1400;
  const scale = zoom / Math.tan(fieldOfView / 2);
  const projection = new Float32Array([
    scale / aspect, 0, 0, 0,
    0, scale, 0, 0,
    0, 0, (far + near) / (near - far), -1,
    0, 0, (2 * far * near) / (near - far), 0,
  ]);
  return { matrix: multiply(projection, view), eye, back, near, far, scale };
}

export function cornersOf({ lowest, highest }) {
  return Array.from({ length: 8 }, (_, corner) => lowest.map((value, axis) => (corner & (1 << axis) ? highest[axis] : value)));
}

const framingRounds = 6;

// framing places the camera so that every point is in view from an angle and
// the picture is filled: near points spread wider than far ones, so it
// closes in a few rounds.
export function framing(points, angle, aspect, margin = 1.05) {
  const { yaw, pitch } = angle;
  const { back } = cameraOf({ yaw, pitch, distance: 1, target: [0, 0, 0] }, aspect);
  const right = [Math.cos(yaw), Math.sin(yaw), 0];
  const up = [-Math.sin(yaw) * Math.sin(pitch), Math.cos(yaw) * Math.sin(pitch), Math.cos(pitch)];
  const along = (point, axis) => point[0] * axis[0] + point[1] * axis[1] + point[2] * axis[2];
  const placed = points.map((point) => [along(point, right), along(point, up), along(point, back)]);
  const tangent = Math.tan(fieldOfView / 2);
  const depth = Math.max(...placed.map(([, , toward]) => toward));
  let [middleX, middleY, distance] = [0, 0, 1000];
  for (let round = 0; round < framingRounds; round++) {
    const seen = placed.map(([x, y, toward]) => {
      const away = distance + depth - toward;
      return [(x - middleX) / away, (y - middleY) / away];
    });
    const span = (axis) => [Math.min(...seen.map((at) => at[axis])), Math.max(...seen.map((at) => at[axis]))];
    const [[left, rightmost], [low, high]] = [span(0), span(1)];
    middleX += ((left + rightmost) / 2) * distance;
    middleY += ((low + high) / 2) * distance;
    distance *= (Math.max((rightmost - left) / aspect, high - low) / 2 / tangent) * margin;
  }
  const target = [0, 1, 2].map((axis) => right[axis] * middleX + up[axis] * middleY + back[axis] * depth);
  return { yaw, pitch, distance, target };
}

// blend goes part of the way from one orbit to another, by the shorter turn.
export function blend(from, to, part) {
  const between = (a, b) => a + (b - a) * part;
  let turn = (to.yaw - from.yaw) % (2 * Math.PI);
  if (turn > Math.PI) turn -= 2 * Math.PI;
  if (turn < -Math.PI) turn += 2 * Math.PI;
  return {
    yaw: from.yaw + turn * part,
    pitch: between(from.pitch, to.pitch),
    distance: between(from.distance, to.distance),
    target: from.target.map((value, axis) => between(value, to.target[axis])),
  };
}
