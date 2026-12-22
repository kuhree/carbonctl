// Reads the printer's model: a GLB whose nodes carry a name, a place and
// triangles with normals and one flat colour each. Pure. It knows only what
// that file holds, and says so when the file holds something else.

const magic = 0x46546c67; // "glTF"
const jsonChunk = 0x4e4f534a;
const binaryChunk = 0x004e4942;
const componentTypes = { 5121: Uint8Array, 5123: Uint16Array, 5125: Uint32Array, 5126: Float32Array };
const widths = { SCALAR: 1, VEC2: 2, VEC3: 3, VEC4: 4 };

// A GLB's colours are linear light; the preview works in the screen's own.
const onScreen = (light) => (light <= 0.0031308 ? light * 12.92 : 1.055 * light ** (1 / 2.4) - 0.055);

export function readModel(buffer) {
  const view = new DataView(buffer);
  if (view.getUint32(0, true) !== magic) throw new Error("glb: the file is not a GLB");
  let [described, binaryAt] = [null, -1];
  for (let at = 12; at + 8 <= buffer.byteLength; ) {
    const [length, kind] = [view.getUint32(at, true), view.getUint32(at + 4, true)];
    if (kind === jsonChunk) described = JSON.parse(new TextDecoder().decode(new Uint8Array(buffer, at + 8, length)));
    if (kind === binaryChunk) binaryAt = at + 8;
    at += 8 + length;
  }
  if (!described || binaryAt < 0) throw new Error("glb: the file has no scene or no geometry");
  if (described.extensionsRequired?.length) throw new Error(`glb: the file needs ${described.extensionsRequired}`);
  const read = (index) => {
    const accessor = described.accessors[index];
    const slice = described.bufferViews[accessor.bufferView];
    if (slice.byteStride) throw new Error("glb: interleaved geometry is not read");
    const start = binaryAt + (slice.byteOffset ?? 0) + (accessor.byteOffset ?? 0);
    const Type = componentTypes[accessor.componentType];
    const length = accessor.count * widths[accessor.type];
    return new Type(buffer.slice(start, start + length * Type.BYTES_PER_ELEMENT));
  };
  const parts = {};
  for (const node of described.nodes) {
    if (node.mesh === undefined) continue;
    parts[node.name] = {
      place: node.translation ?? [0, 0, 0],
      surfaces: described.meshes[node.mesh].primitives.map((primitive) => ({
        positions: read(primitive.attributes.POSITION),
        normals: read(primitive.attributes.NORMAL),
        indices: read(primitive.indices),
        colour: (described.materials?.[primitive.material]?.pbrMetallicRoughness?.baseColorFactor ?? [0.5, 0.5, 0.5]).slice(0, 3).map(onScreen),
      })),
    };
  }
  return parts;
}
