import { listedOperations, pathOf, requestOf, settingNames } from "./operations.js";
import { Model, pictureButton } from "./model.js";
import { PreviewControls } from "./preview-controls.js";
import { Preview } from "./preview.js";
import {
  appendRecord,
  describeEvent,
  describeFile,
  describeHistoryTask,
  describeJob,
  isJobEvent,
  problemDetail,
  titleOf,
  viewOfStatus,
} from "./view.js";

const eventsKeptMaximum = 200;
const eventsShownMaximum = 12;
const jobsShownMaximum = 8;
const noticesShownMaximum = 3;
const redrawIntervalMilliseconds = 1000;
const settingHoldMilliseconds = 6000;
const openAPIPath = "/openapi.json";

const model = new Model(document.querySelector("#model"));

const state = {
  listed: new Set(),
  status: null,
  statusReceivedAtMilliseconds: 0,
  isStreamOpen: true,
  records: [],
  printerName: "",
  view: viewOfStatus(null, 0, new Date()),
  preview: null,
};

const find = (selector, root = document) => root.querySelector(selector);
const findAll = (selector, root = document) => [...root.querySelectorAll(selector)];

function element(tag, className, text) {
  const made = document.createElement(tag);
  if (className) made.className = className;
  if (text !== undefined) made.textContent = text;
  return made;
}

function showNotice(text) {
  const notices = find("#notices");
  const notice = element("div", "notice");
  const dismiss = element("button", "button small", "Dismiss");
  dismiss.type = "button";
  dismiss.addEventListener("click", () => notice.remove());
  notice.append(element("p", "", text), dismiss);
  notices.append(notice);
  while (notices.children.length > noticesShownMaximum) notices.firstElementChild.remove();
}

async function call(identity, given) {
  const request = requestOf(identity, given);
  let response;
  try {
    response = await fetch(request.path, { method: request.method, headers: request.headers, body: request.body });
  } catch (failure) {
    throw new Error(`carbonctl is not answering: ${failure.message}`);
  }
  const bodyText = await response.text();
  if (!response.ok) throw new Error(problemDetail(response.status, bodyText));
  return bodyText === "" ? null : JSON.parse(bodyText);
}

// attempt makes one call for a control, which is disabled until the answer
// comes; a failure is shown to the person and answered with undefined.
async function attempt(control, identity, given) {
  if (control) control.disabled = true;
  try {
    const result = await call(identity, given);
    if (result?.outcome === "working") showNotice(`Working: ${result.evidence}`);
    if (result?.note) showNotice(result.note);
    if (result?.is_pending) showNotice("Stop accepted, not acted on yet");
    else if (result?.before && result?.phase) showNotice(`${result.before} → ${result.phase}`);
    return result ?? null;
  } catch (failure) {
    showNotice(failure.message);
    return undefined;
  } finally {
    if (control) control.disabled = false;
    renderStatus();
  }
}

function askToConfirm({ title, text, confirmLabel, isDestructive }) {
  const dialog = find("#confirmation");
  const confirmButton = find("#confirmation-confirm");
  find("#confirmation-title").textContent = title;
  find("#confirmation-text").textContent = text;
  confirmButton.textContent = confirmLabel;
  confirmButton.classList.toggle("danger", isDestructive);
  confirmButton.classList.toggle("primary", !isDestructive);
  dialog.returnValue = "cancel";
  return new Promise((resolve) => {
    dialog.addEventListener("close", () => resolve(dialog.returnValue === "confirm"), { once: true });
    dialog.showModal();
  });
}

function revealListed() {
  for (const gated of findAll("[data-needs]")) gated.hidden = !state.listed.has(gated.dataset.needs);
  for (const gated of findAll("[data-needs-any]")) {
    gated.hidden = !gated.dataset.needsAny.split(" ").some((identity) => state.listed.has(identity));
  }
}

// A control keeps what the person set until the printer has had time to
// report it; until then the status would put the old value back.
function holdValue(input) {
  input.dataset.heldUntilMilliseconds = String(performance.now() + settingHoldMilliseconds);
}

function setValueUnlessEditing(input, value) {
  const isHeld = performance.now() < Number(input.dataset.heldUntilMilliseconds ?? 0);
  if (document.activeElement !== input && !isHeld) input.value = String(value);
}

function renderTemperatures(view) {
  for (const [name, temperature] of Object.entries(view.temperatures)) {
    const tile = find(`[data-temperature="${name}"]`);
    find(".reading", tile).textContent = temperature.currentText;
    find(".target", tile).textContent = temperature.targetText;
    tile.dataset.heating = String(temperature.isHeating);
    const input = find("input", tile);
    if (input) setValueUnlessEditing(input, Math.round(temperature.targetCelsius));
  }
}

function renderMachine(view) {
  const light = find("#light");
  light.textContent = view.isLightOn ? "On" : "Off";
  light.setAttribute("aria-pressed", String(view.isLightOn));
  setValueUnlessEditing(find("#speed"), view.speedPercent);
  for (const range of findAll("[data-fan]")) {
    setValueUnlessEditing(range, view.fansPercent[range.dataset.fan]);
    range.parentElement.querySelector("output").textContent = `${range.value}%`;
  }
  for (const button of findAll("#move button")) button.disabled = !view.canMove;
  find("#move-note").hidden = view.canMove || find("#move").hidden;
}

function renderStatus() {
  const secondsSinceReceived = state.status ? (performance.now() - state.statusReceivedAtMilliseconds) / 1000 : 0;
  const view = viewOfStatus(state.status, secondsSinceReceived, new Date(), state.isStreamOpen);
  state.view = view;
  document.title = titleOf(view, state.printerName);

  const connection = find("#connection");
  connection.textContent = view.connection.text;
  connection.dataset.state = view.connection.state;

  find("#now").dataset.tone = view.tone;
  find("#phase").textContent = view.phaseTitle;
  find("#job-caption").textContent = view.job?.caption ?? "";
  find("#job-name").textContent = view.startingFilename ? view.startingFilename : view.job?.name ?? (view.isUnderway ? "Waiting for the printer to name the job" : "No job");
  const note = find("#phase-note");
  note.textContent = view.note;
  note.hidden = view.note === "";

  const showProgress = view.showProgress;
  const progressPercent = showProgress ? view.job.progressPercent : 0;
  find("#progress").setAttribute("aria-valuenow", String(Math.round(progressPercent)));
  find("#progress-fill").style.transform = `scaleX(${progressPercent / 100})`;
  find("#fact-progress").textContent = showProgress ? view.job.progressText : "—";
  find("#fact-layer").textContent = view.job?.layerText ?? "—";
  find("#fact-elapsed").textContent = view.elapsedText;
  find("#fact-remaining").textContent = view.remainingText;
  find("#fact-finish").textContent = view.finishText;

  for (const button of findAll("[data-action]")) {
    button.hidden = !view.actions.includes(button.dataset.action) || !state.listed.has(button.dataset.action);
  }
  for (const button of findAll("[data-start]")) button.disabled = !view.canStart;
  state.preview?.update(state.status, view.isCurrent);
  renderTemperatures(view);
  renderMachine(view);
}

function renderRows(listSelector, emptySelector, rows) {
  for (const picture of findAll(`${listSelector} .picture`)) picture.disconnect();
  find(listSelector).replaceChildren(...rows);
  if (emptySelector) find(emptySelector).hidden = rows.length > 0;
}

function row(name, detail, tone) {
  const item = element("li", "row");
  if (tone) item.dataset.tone = tone;
  const text = element("div", "row-text");
  text.append(element("p", "row-name", name), element("p", "row-detail quiet", detail));
  item.append(text);
  return item;
}

function renderEvents() {
  const lines = state.records.map(describeEvent).filter(Boolean).slice(-eventsShownMaximum).reverse();
  renderRows(
    "#events",
    "#events-empty",
    lines.map((line) => {
      const item = element("li", "row event");
      item.dataset.tone = line.tone;
      item.append(element("time", "quiet", line.timeText), element("p", "row-name", line.text));
      return item;
    }),
  );
}

async function loadEvents() {
  const answer = await attempt(null, "list_events", { limit: eventsKeptMaximum });
  for (const record of answer?.records ?? []) state.records = appendRecord(state.records, record, eventsKeptMaximum);
  state.records.sort((first, second) => first.sequence - second.sequence);
  for (const record of state.records) state.preview.layerChanged(record.event);
  renderEvents();
}

function replayButton(job, name) {
  const button = element("button", "button small", "Replay");
  button.type = "button";
  button.setAttribute("aria-label", `Replay ${name}`);
  button.addEventListener("click", () => {
    state.preview.startReplay(job);
    find("#now").scrollIntoView({ block: "nearest", behavior: matchMedia("(prefers-reduced-motion: reduce)").matches ? "auto" : "smooth" });
  });
  return button;
}

async function loadJobs() {
  const answer = await attempt(null, "list_jobs");
  const jobs = (answer?.jobs ?? []).slice(-jobsShownMaximum).reverse();
  renderRows(
    "#jobs",
    "#jobs-empty",
    jobs.map((job) => {
      const described = describeJob(job);
      const item = row(described.name, described.detail, described.tone);
      if (job.outcome && job.filename) addPicture(item, described.name, { filename: job.filename, at: job.started_at });
      item.append(element("span", "outcome", described.outcomeText));
      if (job.outcome && job.filename && state.listed.has("get_gcode")) item.append(replayButton(job, described.name));
      return item;
    }),
  );
}

async function loadHistory() {
  if (!state.listed.has("get_history")) return;
  const answer = await attempt(null, "get_history");
  const tasks = Array.isArray(answer?.tasks) ? answer.tasks : [];
  renderRows(
    "#history",
    null,
    tasks.slice(0, jobsShownMaximum).map((task) => {
      const described = describeHistoryTask(task);
      return row(described.name, described.detail);
    }),
  );
}

async function loadMaterials() {
  if (state.listed.has("get_materials")) state.preview.setSpools(await attempt(null, "get_materials"));
}

async function loadPrinter() {
  const printer = await attempt(null, "get_printer");
  if (!printer) return;
  state.printerName = printer.name || printer.machine_name || "";
  find("#printer-name").textContent = state.printerName || "Printer";
  const details = [];
  if (printer.machine_name && printer.machine_name !== printer.name) details.push(printer.machine_name);
  if (printer.firmware_version) details.push(`firmware ${printer.firmware_version}`);
  find("#printer-detail").textContent = details.join(" · ");
  renderStatus();
}

function addPicture(item, name, given) {
  if (!state.listed.has("get_thumbnail") || !state.listed.has("get_gcode")) return;
  const picture = pictureButton(name, pathOf("get_thumbnail", given), (image) => model.open(name, pathOf("get_gcode", given), image));
  item.prepend(picture);
}

function fileRow(file) {
  const described = describeFile(file);
  const item = row(described.name, described.detail);
  if (!file.is_folder && /\.gcode$/i.test(file.name)) addPicture(item, described.name, { file });
  const buttons = element("div", "row-buttons");
  if (state.listed.has("start")) {
    const start = element("button", "button small primary", "Start");
    start.type = "button";
    start.dataset.start = "";
    start.disabled = !state.view.canStart;
    start.addEventListener("click", () => startPrint(start, file, described.name));
    buttons.append(start);
  }
  if (state.listed.has("delete_files")) {
    const remove = element("button", "button small", "Delete");
    remove.type = "button";
    remove.addEventListener("click", () => deleteFile(remove, file, described.name));
    buttons.append(remove);
  }
  item.append(buttons);
  return item;
}

async function loadFiles(control = null) {
  if (!state.listed.has("list_files")) return;
  const answer = await attempt(control, "list_files");
  if (answer === undefined) return;
  const files = Array.isArray(answer?.files) ? answer.files : [];
  renderRows("#files", "#files-empty", files.map(fileRow));
}

async function startPrint(control, file, name) {
  const isConfirmed = await askToConfirm({
    title: `Start ${name}?`,
    text: "The printer heats up and begins this job.",
    confirmLabel: "Start",
    isDestructive: false,
  });
  if (!isConfirmed) return;
  await attempt(control, "start", {
    file,
    isBedLevelingOn: find("#is-bed-leveling-on").checked,
    isTimeLapseOn: find("#is-time-lapse-on").checked,
  });
}

async function deleteFile(control, file, name) {
  const isConfirmed = await askToConfirm({
    title: `Delete ${name}?`,
    text: "The file is removed from the printer.",
    confirmLabel: "Delete",
    isDestructive: true,
  });
  if (!isConfirmed) return;
  if ((await attempt(control, "delete_files", { file })) !== undefined) await loadFiles();
}

async function act(button) {
  if (button.dataset.action === "stop") {
    const isConfirmed = await askToConfirm({
      title: "Stop the print?",
      text: "The job ends and cannot be resumed. To hold it instead, pause.",
      confirmLabel: "Stop the print",
      isDestructive: true,
    });
    if (!isConfirmed) return;
  }
  await attempt(button, button.dataset.action);
}

function sendSetting(control, key, value) {
  return attempt(control, "set_machine_settings", { settings: { [settingNames[key]]: value } });
}

function startCamera() {
  const image = find("#camera-image");
  const problem = find("#camera-problem");
  const refresh = find("#camera-refresh");
  const isStreamed = state.listed.has("stream_camera");
  if (!isStreamed && !state.listed.has("get_snapshot")) return;
  const show = () => {
    image.src = isStreamed ? pathOf("stream_camera") : `${pathOf("get_snapshot")}?at=${Date.now()}`;
  };
  image.addEventListener("load", () => {
    problem.hidden = true;
    image.hidden = false;
  });
  image.addEventListener("error", () => {
    problem.hidden = false;
    image.hidden = true;
  });
  refresh.hidden = isStreamed;
  refresh.addEventListener("click", show);
  document.addEventListener("visibilitychange", () => {
    if (!isStreamed) return;
    if (document.hidden) image.removeAttribute("src");
    else show();
  });
  show();
}

function followStream() {
  const stream = new EventSource(pathOf("stream_events"));
  stream.addEventListener("open", () => {
    state.isStreamOpen = true;
    renderStatus();
  });
  stream.addEventListener("error", () => {
    state.isStreamOpen = false;
    renderStatus();
  });
  stream.addEventListener("status", (message) => {
    state.status = JSON.parse(message.data);
    state.statusReceivedAtMilliseconds = performance.now();
    state.isStreamOpen = true;
    renderStatus();
  });
  stream.addEventListener("record", (message) => {
    const record = JSON.parse(message.data);
    state.records = appendRecord(state.records, record, eventsKeptMaximum);
    state.preview.layerChanged(record.event);
    renderEvents();
    if (isJobEvent(record)) {
      loadJobs();
      loadMaterials();
    }
    if (record.event?.kind === "connected") loadPrinter();
  });
}

function startPreview() {
  const gcodePathOf = (job) => (state.listed.has("get_gcode") ? pathOf("get_gcode", { filename: job.filename, at: job.started_at }) : null);
  state.preview = new Preview({ canvas: find("#preview"), note: find("#preview-note") }, gcodePathOf);
  const controls = new PreviewControls(find(".preview"), state.preview);
  state.preview.onShown = (shown) => controls.show(shown);
  state.preview.onReplayFailed = (job) => showNotice(`The G-code of ${job.filename} was not kept and could not be read from the printer.`);
}

function bindControls() {
  for (const button of findAll("[data-action]")) button.addEventListener("click", () => act(button));
  for (const form of findAll("form[data-setting]")) {
    form.addEventListener("submit", async (submitted) => {
      submitted.preventDefault();
      const input = find("input", form);
      if (input.value === "") return;
      input.blur();
      holdValue(input);
      await sendSetting(find("button", form), form.dataset.setting, Number(input.value));
    });
  }
  for (const range of findAll("input[data-fan]")) {
    const output = range.parentElement.querySelector("output");
    range.addEventListener("input", () => {
      output.textContent = `${range.value}%`;
    });
    range.addEventListener("change", () => {
      range.blur();
      holdValue(range);
      sendSetting(null, range.dataset.setting, Number(range.value));
    });
  }
  const light = find("#light");
  light.addEventListener("click", () => sendSetting(light, "light", !state.view.isLightOn));
  for (const button of findAll("[data-axis]")) {
    button.addEventListener("click", () =>
      attempt(button, "move_axis", {
        axis: button.dataset.axis,
        distanceMillimetres: Number(button.dataset.direction) * Number(find("#move-distance").value),
      }),
    );
  }
  const home = find("#home");
  home.addEventListener("click", () => attempt(home, "home_axes", { axes: "XYZ" }));
  const filesRefresh = find("#files-refresh");
  filesRefresh.addEventListener("click", () => loadFiles(filesRefresh));
  find("#upload").addEventListener("submit", async (submitted) => {
    submitted.preventDefault();
    const chosen = find("#upload-file").files[0];
    if (!chosen) return;
    const button = find("#upload button");
    button.textContent = "Uploading";
    const answer = await attempt(button, "upload_file", { file: chosen });
    button.textContent = "Upload";
    if (answer === undefined) return;
    submitted.target.reset();
    await loadFiles();
  });
}

async function begin() {
  bindControls();
  renderStatus();
  try {
    const response = await fetch(openAPIPath);
    state.listed = listedOperations(await response.json());
  } catch (failure) {
    showNotice(`The page could not read ${openAPIPath}: ${failure.message}`);
  }
  revealListed();
  startPreview();
  if (state.listed.has("stream_events")) followStream();
  renderStatus();
  startCamera();
  await Promise.all([loadPrinter(), loadEvents(), loadJobs(), loadFiles(), loadHistory(), loadMaterials()]);
  setInterval(renderStatus, redrawIntervalMilliseconds);
}

begin();
