export const colors = {
  cast: "717276",
  skin: "55565a",
  graphite: "363940",
  rubber: "202125",
  steel: "a7adb4",
  bronze: "b67a43",
  glass: "344250",
  ice: "d6efff",
  kraft: "d7b686",
  filament: "3282b8",
};
export const parts = {};
let part, offset;
export function select(name, shift = [0, 0, 0]) {
  offset = shift;
  part = parts[name] ??= { points: [], faces: [], materials: [], smooth: [] };
}
const axes = {
  z: (a, b, c) => [a, b, c],
  front: (a, b, c) => [a, -c, b],
  side: (a, b, c) => [c, a, b],
};
export function circle(x, y, r, n = 16) {
  return Array.from({ length: n }, (_, i) => [
    x + r * Math.cos((i * 2 * Math.PI) / n),
    y + r * Math.sin((i * 2 * Math.PI) / n),
  ]);
}
export function rect(x, y, w, h, r = 0, n = 1) {
  return [
    [1, 1],
    [-1, 1],
    [-1, -1],
    [1, -1],
  ].flatMap(([a, b], i) =>
    Array.from({ length: r ? n + 1 : 1 }, (_, j) => {
      const angle = ((i + j / n) * Math.PI) / 2;
      return [x + a * (w / 2 - r) + r * Math.cos(angle), y + b * (h / 2 - r) + r * Math.sin(angle)];
    }),
  );
}
export function loft(color, axis, layers, caps = true, round = false, closed = false) {
  const start = part.points.length,
    count = layers[0][1].length;
  const index = (i, j) => start + (i % layers.length) * count + (j % count);
  function face(points, soft = false) {
    part.faces.push(points);
    part.materials.push(Object.keys(colors).indexOf(color));
    part.smooth.push(soft);
  }
  for (const [depth, shape] of layers)
    for (const [a, b] of shape)
      part.points.push(axes[axis](a, b, depth).map((v, i) => v + offset[i]));
  for (let i = 0; i < layers.length - (closed ? 0 : 1); i++)
    for (let j = 0; j < count; j++)
      face(
        [index(i, j), index(i, j + 1), index(i + 1, j + 1), index(i + 1, j)],
        round && layers[i][0] !== layers[(i + 1) % layers.length][0],
      );
  if (caps) {
    face(layers[0][1].map((_, j) => index(0, j)).reverse());
    face(layers[0][1].map((_, j) => index(layers.length - 1, j)));
  }
}
export function slab(c, axis, d, t, shape) {
  loft(c, axis, [
    [d - t / 2, shape],
    [d + t / 2, shape],
  ]);
}
export function box(c, x, y, z, w, d, h, r = 0, n = 1) {
  slab(c, "z", z, h, rect(x, y, w, d, r, n));
}
export function front(c, x, y, z, w, d, h, r = 0, n = 1) {
  slab(c, "front", -y, d, rect(x, z, w, h, r, n));
}
export function tube(c, axis, a, b, d, t, r, n = 12) {
  loft(
    c,
    axis,
    [
      [d - t / 2, circle(a, b, r, n)],
      [d + t / 2, circle(a, b, r, n)],
    ],
    true,
    true,
  );
}
export function ring(c, axis, d, t, out, inside, soft = false) {
  const l = d - t / 2,
    h = d + t / 2;
  loft(
    c,
    axis,
    [
      [l, out],
      [h, out],
      [h, inside],
      [l, inside],
    ],
    false,
    soft,
    true,
  );
}
export function washer(c, axis, a, b, d, t, r, hole, n = 24) {
  ring(c, axis, d, t, circle(a, b, r, n), circle(a, b, hole, n), true);
}
export function line(c, axis, d, t, a, b, x, y, width) {
  const s = width / 2 / Math.hypot(y - b, x - a),
    u = (b - y) * s,
    v = (x - a) * s;
  slab(c, axis, d, t, [
    [a - u, b - v],
    [x - u, y - v],
    [x + u, y + v],
    [a + u, b + v],
  ]);
}
export function pipe(c, points, r, n = 6) {
  const first = part.points.length;
  points.forEach(([x, y, z], i) => {
    const prev = points[Math.max(0, i - 1)],
      next = points[Math.min(i + 1, points.length - 1)],
      theta = Math.atan2(next[2] - prev[2], next[0] - prev[0]);
    for (const [a, b] of circle(0, 0, r, n))
      part.points.push(
        [x - b * Math.sin(theta), y + a, z + b * Math.cos(theta)].map((v, i) => v + offset[i]),
      );
    if (!i) return;
    for (let j = 0; j < n; j++) {
      const k = first + (i - 1) * n,
        l = k + j,
        m = k + ((j + 1) % n);
      part.faces.push([l, m, m + n, l + n]);
      part.materials.push(Object.keys(colors).indexOf(c));
      part.smooth.push(true);
    }
  });
}
