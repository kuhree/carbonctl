import { select, box, front, slab, rect, tube, washer, pipe, line } from "./geometry.js";
select("feeder", [3.5, 16.2, 21]);
box("graphite", 336, 137, 174.5, 60, 168, 95, 10, 3);
slab("rubber", "side", 366.7, 1, rect(137, 185, 156, 56, 7, 2));
slab("skin", "side", 366.7, 1, rect(137, 148, 150, 14, 3));
box("rubber", 316, 137, 125.55, 9, 167, 2.6, 3);
for (let i = 0; i < 4; i++) {
  const y = 137 + (i - 1.5) * 34;
  tube("ice", "side", y, 163, 368, 1.8, 1.7, 8);
  tube("steel", "z", 354, y, 120, 13, 4);
  line(
    "steel",
    "side",
    354,
    1.6,
    y,
    114,
    [55, 65, 209, 219][i],
    i === 0 || i === 3 ? 52 : -198,
    1.6,
  );
  const path = Array.from({ length: 11 }, (_, j) => [
    354 - ((110 + i * 7) * j) / 10,
    y + ((320 + i * 4 - y) * j) / 10,
    222 + 128 * Math.sin((j * Math.PI) / 10) - (97 * j) / 10,
  ]);
  pipe("steel", path, 2.2);
}
for (const [i, y, z] of [
  [1, -30, -6.75],
  [2, -30, -227.75],
  [3, 304, -227.75],
  [4, 304, -6.75],
]) {
  select("feeder", [3.5, 16.2, 21]);
  box("graphite", 332, y, z, 9, 76, 33, 4);
  tube("rubber", "side", y, z, 372, 70, 24, 16);
  tube("graphite", "side", y, z, 412, 9, 28, 10);
  select("spool_hubs", [3.5, 16.2, 21]);
  washer("kraft", "side", y, z, 369.8, 56, 51, 27, 16);
  for (const x of [339.5, 400.1]) washer("kraft", "side", y, z, x, 4.2, 99, 27, 28);
  for (let j = 0; j < 3; j++) {
    let a = (j * Math.PI * 2) / 3 + i * 0.6;
    line(
      "graphite",
      "side",
      402.7,
      0.8,
      y + 52 * Math.cos(a),
      z + 52 * Math.sin(a),
      y + 89 * Math.cos(a),
      z + 89 * Math.sin(a),
      10,
    );
  }
  select("spool_" + i, [3.5, 16.2, 21]);
  washer("filament", "side", y, z, 369.8, 55.8, 95, 52, 28);
}
