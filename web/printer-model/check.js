const report = [];
function pose(x, y, z) {
  for (const n of ["head", "nozzle"]) D.objects.get(n).location = [x, y, 0];
  D.objects.get("gantry").location = [0, y, 0];
  for (const n of ["bed", "bed_carriage"]) D.objects.get(n).location = [0, 0, -z];
  C.view_layer.update();
}
for (const [x, y] of [
  [0, 0],
  [0, 256],
  [256, 0],
  [256, 256],
  [202, 264.5],
  [128, 128],
])
  for (const z of Array.from({ length: 17 }, (_, i) => i * 16)) {
    pose(x, y, z);
    const r = await ba.scene.overlaps({
      objects: ["head", "nozzle", "gantry", "bed", "bed_carriage"],
      against: [
        "panel_left",
        "panel_right",
        "panel_floor",
        "panel_back",
        "frame",
        "lid",
        "door",
        "camera",
        "aux_fan",
        "screws",
        "rails",
        "feeder",
        "spool_hubs",
        "spool_1",
        "spool_2",
        "spool_3",
        "spool_4",
      ],
      exact: true,
    });
    const b = await ba.scene.overlaps({
      objects: ["head", "gantry"],
      against: ["bed", "bed_carriage"],
      exact: true,
    });
    const g = await ba.scene.overlaps({ objects: ["head"], against: ["gantry"], exact: true });
    report.push({ x, y, z, intersections: [...r.pairs, ...b.pairs, ...g.pairs] });
  }
pose(0, 0, 0);
return report;
