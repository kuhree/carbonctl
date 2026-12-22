import { select, box, front, slab, ring, loft, rect, line, tube } from "./geometry.js";
const body = rect(128, 137, 398, 404, 20, 1),
  opening = rect(128, 137, 372, 388, 12, 1);
select("frame", [3.5, 16.2, 21]);
loft(
  "cast",
  "z",
  [
    [76, body],
    [118, body],
    [124, rect(128, 137, 386, 392, 17)],
    [124, rect(128, 137, 378, 391, 14)],
    [118, opening],
    [76, opening],
  ],
  false,
  false,
  true,
);
for (const x of [128 - 178, 128 + 178]) box("graphite", x, 137, 120, 15, 309, 3.9);
ring("skin", "z", -326, 56, body, rect(128, 137, 382, 383, 9));
for (const x of [-1, 1]) {
  for (const y of [-1, 1]) {
    const a = 128 + 179 * x,
      b = 137 + 182 * y;
    tube("rubber", "z", a - x * 5, b - y * 5, -360.1, 11.8, 15.7);
    let points = [
      [20, -20],
      [20, 0],
      [0, 20],
      [-19, 20],
      [-19, 14],
      [-3, 14],
      [15, -4],
      [15, -20],
    ].map(([u, v]) => [a + x * u, b + y * v]);
    if (x * y < 0) points.reverse();
    slab("cast", "z", -111, 373.8, points);
  }
  box("cast", 128 + 168 * x, -55, -111, 14, 5, 373.8);
}
front("cast", 128, -65.15, -317, 320, 0.25, 73.8);
front("cast", 128, -56, -288, 320, 17.8, 19.8);
front("ice", 5, -65.6, 96, 61, 0.5, 10, 1);
for (let i = 0; i < 4; i++)
  line("graphite", "front", 65.65, 0.5, 39 + i * 4, 101, 45 + i * 4, 91, 2.6);
front("rubber", 128, -65.7, -332, 18, 1, 10, 1);
front("steel", 128, -66.4, -332, 13, 1, 4);
for (const [a, b, u, v] of [
  [20, -333, 100, -333],
  [100, -333, 108, -325],
  [108, -325, 148, -325],
  [148, -325, 156, -333],
  [156, -333, 174, -333],
])
  line("steel", "front", 65.5, 0.4, a, b, u, v, 1);
const screen = (c, z, t, w, h, r, x = 233, bias = 0) => {
  const s = Math.sin(0.56),
    k = Math.cos(0.56);
  slab(
    c,
    "side",
    x,
    w,
    rect(-92, -328 + bias, t, h, r).map(([a, b]) => [
      -92 + (a + 92 - z) * k + (b + 328) * s,
      -328 - (a + 92 - z) * s + (b + 328) * k,
    ]),
  );
};
screen("graphite", 0, 13, 125, 77, 3);
screen("rubber", 7, 0.9, 118, 72, 0);
screen("skin", 7.7, 0.4, 95, 53, 0);
for (const x of [202, 222, 242, 262]) {
  screen("steel", 8.15, 0.36, 10, 6, 0, x, 10);
  screen("graphite", 8.15, 0.36, 15, 9, 0, x, -8);
}
box("graphite", 233, -78, -337, 78, 24, 31);
for (const z of [-267, 64]) front("graphite", -20, -73, z, 23, 6, 15, 3);
for (const [name, x] of [
  ["panel_left", -69],
  ["panel_right", 325],
]) {
  select(name, [3.5, 16.2, 21]);
  box("skin", x, 137, -111, 3, 323.8, 373.8);
  line("steel", "side", x + Math.sign(x) * 1.7, 0.3, -10, 45, 284, 45, 1);
}
select("panel_floor", [3.5, 16.2, 21]);
box("graphite", 128, 137, -315, 381, 382, 5, 12);
select("panel_back", [3.5, 16.2, 21]);
box("skin", 128, 337, -111, 317.8, 3, 373.8);
for (const [x, r] of [
  [65, 38],
  [167, 29],
]) {
  for (let i = -4; i <= 4; i++) {
    let h = (i * r) / 5,
      w = Math.sqrt(r * r - h * h);
    line(
      "rubber",
      "front",
      -339,
      0.8,
      x - w * 0.87 - h * 0.5,
      30 + h * 0.87 - w * 0.5,
      x + w * 0.87 - h * 0.5,
      30 + h * 0.87 + w * 0.5,
      4,
    );
  }
}
front("rubber", 217, 339, -128, 41, 0.8, 68);
front("rubber", -8, 340.2, -333, 59, 2, 26, 7);
select("door", [3.5, 16.2, 21]);
front("glass", 128, -67, -102, 326, 3, 355, 3);
ring("rubber", "front", 69, 0.65, rect(128, -102, 326, 355, 3), rect(128, -102, 297, 326, 5));
front("graphite", 271, -78, -102, 18, 18, 71, 6, 2);
for (let i = 0; i < 14; i++)
  line("steel", "front", 69, 0.5, 247, -249 + i * 7, 258, -238 + i * 7, 1.8);
for (const [a, b, u, v] of [
  [264, 55, 264, -46],
  [264, -46, 246, -64],
  [246, -64, 246, -139],
  [246, -139, 264, -157],
  [264, -157, 264, -254],
  [264, -254, 211, -254],
])
  line("steel", "front", 69, 0.5, a, b, u, v, 0.85);
select("lid", [3.5, 16.2, 21]);
box("glass", 128, 137, 123.75, 354, 360, 3, 16);
box("cast", 128, -18, 134, 70, 20, 17, 4);
select("rails");
front("graphite", 213, 348.5, -70, 51, 5.5, 137, 4);
box("graphite", 213, 319, -73, 48, 53, 116, 7);
box("rubber", 213, 319, -14, 40, 45, 1.8, 4);
front("skin", 213, 291, -20, 40, 2, 12, 2);
