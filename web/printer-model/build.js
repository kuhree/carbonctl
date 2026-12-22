import { parts, colors } from "./geometry.js";
import "./enclosure.js";
import "./mechanism.js";
import "./feeder.js";
for (const name of ["Cube", "Light", "Camera"])
  if (D.objects.get(name)) D.objects.remove(D.objects.get(name), { do_unlink: true });
const palette = Object.entries(colors).map(([name, hex]) => {
  const material = D.materials.get(name) ?? D.materials.new(name);
  material.diffuse_color = [
    ...hex.match(/../g).map((v) => (parseInt(v, 16) / 255) ** 2.2),
    name === "glass" ? 0.28 : 1,
  ];
  const inputs = material.node_tree.nodes.get("Principled BSDF").inputs;
  inputs.get("Base Color").default_value = material.diffuse_color.toArray();
  inputs.get("Alpha").default_value = name === "glass" ? 0.28 : 1;
  inputs.get("Roughness").default_value = 0.8;
  material.metallic = 0;
  material.roughness = 1;
  return material;
});
for (const [name, { points, faces, materials, smooth }] of Object.entries(parts)) {
  const mesh = D.meshes.new(name);
  mesh.from_pydata(points, [], faces);
  for (const mat of palette) mesh.materials.append(mat);
  mesh.polygons.foreach_set("material_index", new Int32Array(materials));
  mesh.polygons.foreach_set("use_smooth", smooth);
  mesh.update();
  const object = D.objects.get(name);
  if (object) {
    const old = object.data;
    object.data = mesh;
    D.meshes.remove(old);
    mesh.name = name;
  } else C.scene.collection.objects.link(D.objects.new(name, mesh));
}
const scene = C.scene;
scene.world.color = [0.86, 0.88, 0.93];
scene.view_settings.view_transform = "Standard";
scene.display.shading.color_type = "MATERIAL";
scene.display.shading.background_type = "WORLD";
scene.display.shading.show_cavity = true;
scene.display.shading.cavity_type = "BOTH";
scene.display.shading.show_object_outline = false;
scene.display.shading.show_specular_highlight = false;
scene.render.engine = "BLENDER_WORKBENCH";
scene.render.film_transparent = false;
C.view_layer.update();
bpy.ops.export_scene.gltf({
  filepath: "printer.glb",
  export_yup: false,
  export_texcoords: false,
  export_animations: false,
  export_normals: true,
  export_tangents: false,
  export_cameras: false,
  export_lights: false,
});
