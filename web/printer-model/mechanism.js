import {
  select,
  box,
  front,
  ring,
  rect,
  circle,
  slab,
  line,
  tube,
  washer,
  loft,
} from "./geometry.js";
select("rails");
for (const x of [-51, 313.5]) {
  for (const z of [49, 77]) box("bronze", x + Math.sign(x) * 9.5, 151, z, 1.6, 309, 6);
  box("graphite", x, 312, 49, 18, 18, 83, 4);
  tube("steel", "z", x, 312, 92, 3, 9);
  box("graphite", x, -21, 61, 18, 12, 61, 3);
  loft(
    "steel",
    "front",
    [
      [-304, circle(x, 63.25, 4)],
      [15, circle(x, 63.25, 4)],
    ],
    true,
    true,
  );
}
select("gantry");
for (const z of [38.25, 88.25]) tube("steel", "side", 26.15, z, 131.25, 340, 4, 16);
for (const z of [49, 77]) box("bronze", 131.25, 32, z, 341, 1.8, 6);
for (const x of [-51, 313.5]) {
  ring(
    "cast",
    "front",
    -26.15,
    23,
    rect(x + Math.sign(125 - x) * 4, 63.25, 23, 62, 4, 2),
    circle(x, 63.25, 4.4, 12),
    false,
  );
  tube("steel", "z", x + Math.sign(125 - x) * 4, 26.15, 95, 1.4, 7);
}
select("head");
const profile = [
  [24, 106],
  [-17, 106],
  [-27, 99],
  [-27, 11],
  [-21, 4],
  [-9, 4],
  [-7, 14],
  [13, 14],
  [15, 4],
  [28, 4],
  [34, 11],
  [34, 99],
];
slab("cast", "front", 10, 38, profile);
const face = rect(3.5, 61, 60.8, 89.8, 9, 7),
  inset = rect(3.5, 60, 43, 84, 10, 7);
loft(
  "cast",
  "front",
  [
    [29.1, face],
    [37.35, inset],
    [37.35, circle(3.5, 48.6, 16, 32)],
    [29.1, circle(3.5, 48.6, 16, 32)],
  ],
  false,
  false,
  true,
);
tube("rubber", "front", 3.5, 48.6, 29.45, 0.55, 15.9, 32);
tube("graphite", "front", 3.5, 48.6, 31.3, 3, 10, 24);
for (let i = 0; i < 26; i++) {
  let a = (i * Math.PI) / 13;
  line(
    "skin",
    "front",
    31.3,
    3,
    3.5 + 10.1 * Math.cos(a),
    48.6 + 10.1 * Math.sin(a),
    3.5 + 15.8 * Math.cos(a + 0.19),
    48.6 + 15.8 * Math.sin(a + 0.19),
    1.2,
  );
}
for (const x of [-1.38, 8.38]) washer("ice", "front", x, 79, 37.8, 0.65, 4.85, 2.43, 14);
front("skin", 3.5, 15, 58, 57, 11.8, 93, 4);
front("graphite", 3.5, 39, 61, 51, 11, 83, 3);
box("graphite", 3.5, 24, 101, 49, 26, 10, 4);
box("rubber", 3.5, 23, 107, 25, 18, 1.8, 3);
tube("steel", "z", 0, 0, 109, 5.7, 9);
tube("ice", "z", 0, 0, 119, 14, 3);
for (const x of [-27.4, 34.4])
  for (let i = 0; i < 7; i++) slab("rubber", "side", x, 0.6, rect(-5, 27 + i * 3, 20, 1.65));
tube("rubber", "z", 0, 0, 9, 9, 6.5, 8);
select("nozzle");
loft("bronze", "z", [
  [0, circle(0, 0, 0.2, 12)],
  [3, circle(0, 0, 3, 12)],
  [4.45, circle(0, 0, 3, 12)],
]);
select("bed");
box("graphite", 128, 128, -11, 264, 265.5, 17, 5);
box("skin", 128, 128, -1.6, 261, 262, 1.7, 5);
slab("graphite", "z", -0.325, 0.65, [
  [258, 259],
  [151, 259],
  [145, 263.5],
  [111, 263.5],
  [105, 259],
  [-2, 259],
  [-2, -12.65],
  [188, -12.65],
  [198, -3],
  [258, -3],
]);
front("steel", 23, -5.25, -10, 12, 0.8, 12, 5, 2);
select("bed_carriage");
ring("skin", "z", -23, 6, rect(128, 128, 259, 259, 6, 3), rect(128, 128, 162, 143, 20, 3));
for (const [x, y] of [
  [-45.5, 4.1],
  [-27.5, -13.8],
  [308.5, 4.1],
  [290.5, -13.8],
  [128, 310.2],
  [153, 310.2],
]) {
  washer("cast", "z", x, y, -23, 11.5, 9, 4.5, 12);
  select("screws");
  tube("steel", "z", x, y, -145, 284, 4);
  tube("graphite", "z", x, y, -288.5, 5.8, 9);
  tube("graphite", "z", x, y, -4.95, 3.7, 9);
  select("bed_carriage");
}
for (const [x, s] of [
  [-45.5, 1],
  [308.5, -1],
]) {
  box("skin", x + 24 * s, 16, -24, 54, 9, 7, 2);
  line("cast", "z", -23, 8, x + 5 * s, -2, x + 13 * s, -8, 11);
}
box("cast", 140, 280, -24, 39, 46, 7, 4);
select("aux_fan");
front("skin", 131, 326, 49, 234, 18, 97, 4);
tube("graphite", "front", 181, 50, -316, 1.6, 36, 28);
for (let i = -7; i <= 7; i++) {
  const a = i * 4.5,
    b = Math.sqrt(1225 - a * a);
  line(
    "skin",
    "front",
    -314.7,
    0.9,
    181 + 0.707 * (a - b),
    50 + 0.707 * (a + b),
    181 + 0.707 * (a + b),
    50 + 0.707 * (a - b),
    2.3,
  );
}
front("graphite", 131, 328, -1, 206, 13, 2);
select("camera");
front("graphite", -43, -27, 10, 18, 13, 30, 3);
tube("steel", "front", -43, 14, 18, 2, 7);
tube("rubber", "front", -43, 14, 16, 1.9, 5);
tube("ice", "front", -43, 1, 18, 2, 4);
select("screws");
for (const [x, y, w, d] of [
  [-57, 4, 12, 12],
  [321, 4, 10, 12],
  [140.5, 317.5, 43, 6],
])
  box("skin", x, y, -9.5, w, d, 5, 2);
