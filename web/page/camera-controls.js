// Both pictures keep their canvas and camera while expanded. The same
// modal works over the page and over the file's own dialog.
const radiansPerPixel = 0.008;
const radiansPerKey = 0.12;
const zoomStep = 1.25;
const minimumZoom = 0.5;
const maximumZoom = 8;
const wheelPixelsPerStep = 120;
const pixelsPerLine = 16;

export function zoomBy(zoom, factor) {
  return Math.min(maximumZoom, Math.max(minimumZoom, zoom * factor));
}

export function bindCamera(view) {
  const { canvas } = view;
  const panel = canvas.closest(".preview, .planned-part");
  const bar = panel.querySelector(".camera-controls");
  bar.append(document.querySelector("#camera-buttons").content.cloneNode(true));
  const dialog = document.querySelector("#expanded");
  const expand = bar.querySelector("[data-expand]");
  expand.addEventListener("click", () => {
    if (dialog.open) return dialog.close();
    const place = document.createElement("div");
    place.style.height = panel.offsetHeight + "px";
    panel.replaceWith(place);
    dialog.append(panel);
    expand.textContent = "Back ↙";
    expand.title = "Back (Escape)";
    expand.setAttribute("aria-keyshortcuts", "Escape");
    dialog.showModal();
    expand.focus();
    dialog.addEventListener("close", () => {
      place.replaceWith(panel);
      expand.textContent = "Expand ↗";
      expand.removeAttribute("title");
      expand.removeAttribute("aria-keyshortcuts");
      expand.focus({ preventScroll: true });
    }, { once: true });
  });
  view.zoom = 1;
  const zoom = (factor) => {
    view.zoom = zoomBy(view.zoom, factor);
    view.request();
  };
  const reset = () => {
    view.zoom = 1;
    view.resetView();
  };
  bar.querySelector("[data-in]").addEventListener("click", () => zoom(zoomStep));
  bar.querySelector("[data-out]").addEventListener("click", () => zoom(1 / zoomStep));
  bar.querySelector("[data-reset]").addEventListener("click", reset);
  canvas.addEventListener("wheel", (event) => {
    // Plain wheel scrolls the page. Trackpad pinch arrives as Ctrl+wheel.
    if (!dialog.contains(canvas) && !event.ctrlKey) return;
    event.preventDefault();
    const unit = [1, pixelsPerLine, canvas.clientHeight][event.deltaMode] ?? 1;
    zoom(event.ctrlKey ? Math.exp(-event.deltaY * unit / 100) : zoomStep ** (-event.deltaY * unit / wheelPixelsPerStep));
  }, { passive: false });
  bindPointers(view, zoom);
  canvas.addEventListener("keydown", (event) => {
    const turns = { ArrowLeft: [-1, 0], ArrowRight: [1, 0], ArrowUp: [0, 1], ArrowDown: [0, -1] };
    const turn = turns[event.key];
    if (event.ctrlKey || event.metaKey || event.altKey) return;
    if (turn) view.turn(turn[0] * radiansPerKey, turn[1] * radiansPerKey);
    else if (event.key === "+" || event.key === "=") zoom(zoomStep);
    else if (event.key === "-") zoom(1 / zoomStep);
    else if (event.key === "0") reset();
    else return;
    event.preventDefault();
  });
}

function bindPointers(view, zoom) {
  const { canvas } = view;
  const pointers = new Map();
  const span = () => {
    const [a, b] = pointers.values();
    return Math.hypot(a.clientX - b.clientX, a.clientY - b.clientY);
  };
  canvas.addEventListener("pointerdown", (event) => {
    if (pointers.size === 2 || event.button !== 0) return;
    pointers.set(event.pointerId, event);
    canvas.setPointerCapture(event.pointerId);
    view.isDragging = true;
  });
  canvas.addEventListener("pointermove", (event) => {
    const last = pointers.get(event.pointerId);
    if (!last) return;
    const before = pointers.size === 2 ? span() : null;
    pointers.set(event.pointerId, event);
    if (before === null) view.turn((last.clientX - event.clientX) * radiansPerPixel, (event.clientY - last.clientY) * radiansPerPixel);
    else if (before && span()) zoom(span() / before);
  });
  canvas.addEventListener("lostpointercapture", (event) => {
    pointers.delete(event.pointerId);
    view.isDragging = pointers.size > 0;
  });
}
