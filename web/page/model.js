import { pitchMaximum, pitchMinimum } from "./camera.js";
import { bindCamera } from "./camera-controls.js";
import { views } from "./scene.js";

const readTimeoutMilliseconds = 16 * 60 * 1000;

export class Model {
  constructor(dialog) {
    this.dialog = dialog;
    this.canvas = dialog.querySelector("canvas");
    this.image = dialog.querySelector("img");
    this.note = dialog.querySelector("p");
    this.facts = dialog.querySelector("dl");
    dialog.addEventListener("close", () => this.clear());
    bindCamera(this);
    new ResizeObserver(() => this.request()).observe(this.canvas.parentElement);
  }

  clear() {
    this.worker?.terminate();
    this.worker = null;
    this.drawing = false;
    this.angle = null;
    this.zoom = 1;
    this.canvas.width = 0;
    this.canvas.hidden = this.image.hidden = true;
    this.image.removeAttribute("src");
    this.facts.replaceChildren();
  }

  open(name, path, picture) {
    this.clear();
    this.dialog.querySelector("h2").textContent = name;
    const download = this.dialog.querySelector("a");
    download.href = path;
    download.download = name;
    download.hidden = false;
    this.note.textContent = "Reading G-code…";
    this.dialog.showModal();
    picture.then((image) => {
      if (!this.dialog.open || this.picture !== picture || !image) return;
      this.image.src = image.src;
      this.image.hidden = !this.canvas.hidden;
    });
    this.picture = picture;
    const worker = new Worker("/page/gcode-worker.js", { type: "module" });
    this.worker = worker;
    worker.onmessage = ({ data }) => {
      if (this.worker !== worker) return;
      if (data.frame) {
        this.draw(data.frame);
        return;
      }
      if (data.facts) this.show(data.facts);
      else if (data.problem === "graphics") this.fallback();
      else {
        download.hidden = data.problem === "unavailable";
        this.note.textContent = data.statusCode === 409 ? "Preview unavailable until idle." : "No 3D preview available.";
      }
    };
    worker.onerror = () => { this.note.textContent = "No 3D preview available."; };
    worker.postMessage({ path: new URL(path, location.href).href, model: true });
  }

  fallback() {
    this.canvas.hidden = true;
    this.image.hidden = !this.image.hasAttribute("src");
    this.note.textContent = "3D needs WebGL 2.";
  }

  show(facts) {
    for (const [label, value] of facts) {
      const group = document.createElement("div");
      for (const [tag, text] of [["dt", label], ["dd", value]]) {
        const item = document.createElement(tag);
        item.textContent = text;
        group.append(item);
      }
      this.facts.append(group);
    }
    this.resetView();
  }

  resetView() {
    this.angle = { ...views.part };
    this.request();
  }

  draw(frame) {
    this.canvas.width = frame.width;
    this.canvas.height = frame.height;
    this.canvas.getContext("2d").drawImage(frame, 0, 0);
    frame.close();
    this.image.hidden = true;
    this.canvas.hidden = false;
    this.note.textContent = "Planned path · Drag or use arrow keys to turn.";
    this.drawing = false;
    if (this.changed) this.request();
  }

  turn(yaw, pitch) {
    this.angle.yaw += yaw;
    this.angle.pitch = Math.max(pitchMinimum, Math.min(pitchMaximum, this.angle.pitch + pitch));
    this.request();
  }

  request() {
    if (!this.worker || !this.angle) return;
    this.changed = true;
    if (this.drawing) return;
    const { width, height } = this.canvas.parentElement.getBoundingClientRect();
    if (!width || !height) return;
    this.drawing = true;
    this.changed = false;
    this.worker.postMessage({ angle: this.angle, zoom: this.zoom, width, height, ratio: devicePixelRatio });
  }
}

// Only visible rows enter the queue. Opening a picture need not wait for
// offscreen rows. A failed image never enters the document.
const pending = new Map();
let loading = false;
const observer = new IntersectionObserver((entries) => {
  for (const { target, isIntersecting } of entries) {
    if (!target.isConnected) observer.unobserve(target);
    if (isIntersecting && target.isConnected) pending.set(target, target.loadPicture);
    else pending.delete(target);
  }
  loadNext();
});

async function loadNext() {
  if (loading) return;
  loading = true;
  for (const [button, load] of pending) {
    pending.delete(button);
    if (button.isConnected) await load();
  }
  loading = false;
}

export function pictureButton(name, path, open) {
  const button = document.createElement("button");
  button.type = "button";
  button.className = "picture";
  button.setAttribute("aria-label", `Preview ${name}`);
  button.setAttribute("aria-haspopup", "dialog");
  button.textContent = "Preview";
  let reading;
  button.loadPicture = () => reading ??= load();
  async function load() {
    observer.unobserve(button);
    button.textContent = "Loading…";
    try {
      const response = await fetch(path, { signal: AbortSignal.timeout(readTimeoutMilliseconds) });
      if (!response.ok) {
        button.textContent = response.status === 409 ? "Wait for idle" : "No preview";
        button.setAttribute("aria-label", `${name}: ${button.textContent}. Check 3D preview`);
        return null;
      }
      const blob = await response.blob();
      const image = new Image();
      image.alt = "";
      image.src = await new Promise((resolve, reject) => {
        const reader = new FileReader();
        reader.onload = () => resolve(reader.result);
        reader.onerror = reject;
        reader.readAsDataURL(blob);
      });
      await image.decode();
      button.replaceChildren(image);
      return image;
    } catch {
      button.textContent = "No preview";
      return null;
    }
  }
  button.addEventListener("click", () => open(button.loadPicture()));
  button.disconnect = () => {
    pending.delete(button);
    observer.unobserve(button);
  };
  observer.observe(button);
  return button;
}
