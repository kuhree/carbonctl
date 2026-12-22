const json = "application/json";
const bytes = "application/octet-stream";

// Every call the page makes, by the operation's identity in /openapi.json.
// `body` turns the page's own arguments into the request body; `path` may be
// a function of them. An operation the server does not list is not offered.
function fileQuery({ filename, at, file }) {
  if (!file) return new URLSearchParams({ path: filename, at });
  return new URLSearchParams({ path: file.path, created_at: file.created_at, size_bytes: file.size_bytes });
}

export const operations = {
  get_thumbnail: { method: "GET", path: (given) => `/files/thumbnail?${fileQuery(given)}` },
  get_printer: { method: "GET", path: "/printer" },
  list_events: { method: "GET", path: (given) => `/events?newest=true&limit=${given.limit}` },
  list_jobs: { method: "GET", path: "/jobs" },
  stream_events: { method: "GET", path: "/events/stream" },
  pause: { method: "POST", path: "/print/pause" },
  resume: { method: "POST", path: "/print/resume" },
  stop: { method: "POST", path: "/print/stop" },
  start: {
    method: "POST",
    path: "/print/start",
    mediaType: json,
    body: (given) => ({
      filename: given.file.name,
      is_bed_leveling_on: given.isBedLevelingOn,
      is_time_lapse_on: given.isTimeLapseOn,
    }),
  },
  list_files: { method: "GET", path: "/files" },
  get_gcode: {
    method: "GET",
    path: (given) => `/files/gcode?${fileQuery(given)}`,
  },
  upload_file: {
    method: "PUT",
    path: (given) => `/files/${encodeURIComponent(given.file.name)}`,
    mediaType: bytes,
    body: (given) => given.file,
  },
  delete_files: { method: "POST", path: "/files/delete", mediaType: json, body: (given) => ({ paths: [given.file.path] }) },
  get_materials: { method: "GET", path: "/materials" },
  get_history: { method: "GET", path: "/history" },
  get_snapshot: { method: "GET", path: "/camera/snapshot" },
  stream_camera: { method: "GET", path: "/camera/stream" },
  set_machine_settings: { method: "POST", path: "/machine/settings", mediaType: json, body: (given) => given.settings },
  move_axis: {
    method: "POST",
    path: "/machine/move",
    mediaType: json,
    body: (given) => ({ axis: given.axis, distance_millimetres: given.distanceMillimetres }),
  },
  home_axes: { method: "POST", path: "/machine/home", mediaType: json, body: (given) => ({ axes: given.axes }) },
};

// The names set_machine_settings takes, in one place.
export const settingNames = {
  nozzleTarget: "nozzle_target_celsius",
  bedTarget: "bed_target_celsius",
  modelFan: "model_fan_percent",
  auxiliaryFan: "auxiliary_fan_percent",
  chamberFan: "chamber_fan_percent",
  light: "is_light_on",
  speed: "speed_percent",
};

export function pathOf(identity, given = {}) {
  const path = operations[identity].path;
  return typeof path === "function" ? path(given) : path;
}

export function requestOf(identity, given = {}) {
  const operation = operations[identity];
  const request = { method: operation.method, path: pathOf(identity, given), headers: {}, body: undefined };
  if (operation.body) {
    const body = operation.body(given);
    request.headers["Content-Type"] = operation.mediaType;
    request.body = operation.mediaType === json ? JSON.stringify(body) : body;
  }
  return request;
}

export function listedOperations(openAPI) {
  const listed = new Set();
  for (const methods of Object.values(openAPI?.paths ?? {})) {
    for (const described of Object.values(methods ?? {})) {
      if (described && typeof described.operationId === "string") listed.add(described.operationId);
    }
  }
  return listed;
}
