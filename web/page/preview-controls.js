// The controls under the preview. Shell: it passes what is pressed to the
// preview and writes what the preview shows.
import { featureName, legendOf } from "./colours.js";

function made(tag, className, text) {
  const element = document.createElement(tag);
  if (className) element.className = className;
  if (text !== undefined) element.textContent = text;
  return element;
}

function setText(element, text) {
  if (element.textContent !== text) element.textContent = text;
}

function syncFill(range) {
  const min = Number(range.min) || 0;
  const max = Number(range.max) || 1;
  const value = Number(range.value) || 0;
  const percent = max > min ? Math.min(100, Math.max(0, ((value - min) / (max - min)) * 100)) : 0;
  range.style.setProperty("--fill", `${percent}%`);
}

export class PreviewControls {
  constructor(figure, preview) {
    this.figure = figure;
    this.preview = preview;
    this.layer = figure.querySelector("#preview-layer");
    this.layerText = figure.querySelector("#preview-layer-text");
    this.now = figure.querySelector("#preview-now");
    this.readout = figure.querySelector("#preview-readout");
    this.legend = figure.querySelector("#preview-legend");
    this.play = figure.querySelector("#preview-play");
    this.speed = figure.querySelector("#preview-speed");
    this.play.addEventListener("click", () => preview.togglePlaying());
    figure.querySelector("#preview-close").addEventListener("click", () => preview.holdLayer(null));
    this.speed.addEventListener("change", () => preview.setReplaySpeed(Number(this.speed.value)));
    this.bindChoice("view", (view) => preview.setView(view));
    this.bindChoice("paint", (paint) => preview.setPaint(paint));
    this.layer.addEventListener("input", () => {
      syncFill(this.layer);
      preview.holdLayer(Number(this.layer.value));
    });
    this.now.addEventListener("click", () => preview.holdLayer(null));
  }

  bindChoice(name, choose) {
    const buttons = [...this.figure.querySelectorAll(`[data-${name}]`)];
    for (const button of buttons) {
      button.addEventListener("click", () => {
        choose(button.dataset[name]);
        for (const other of buttons) other.setAttribute("aria-pressed", String(other === button));
      });
    }
  }

  // show takes { toolpath, paint, layer, isHeld, bead, replay }. bead is the
  // line being laid now, or null; replay is { name, isPlaying }, or null.
  show(shown) {
    const { toolpath, paint, layer, isHeld, bead, replay } = shown;
    this.figure.dataset.replay = String(replay !== null);
    this.figure.dataset.part = String(toolpath !== null);
    if (toolpath !== this.toolpath || paint !== this.paint) this.drawLegend(toolpath, paint);
    const line = bead ? `${featureName(bead.feature)} · ${Math.round(bead.speed)} mm/s` : "";
    setText(this.readout, [replay && `Replay of ${replay.name}`, line].filter(Boolean).join(" · "));
    setText(this.play, replay?.isPlaying ? "Pause replay" : "Play replay");
    for (const entry of this.legend.children) entry.toggleAttribute("data-now", paint === "feature" && entry.dataset.key === bead?.feature);
    if (!toolpath) return;
    this.layer.max = String(toolpath.layerCount);
    if (Number(this.layer.value) !== layer) this.layer.value = String(layer);
    syncFill(this.layer);
    const text = `Layer ${layer} / ${toolpath.layerCount}`;
    setText(this.layerText, text);
    this.layer.setAttribute("aria-valuetext", `Layer ${layer} of ${toolpath.layerCount}`);
    this.now.disabled = !isHeld;
    this.now.hidden = !isHeld;
  }

  drawLegend(toolpath, paint) {
    [this.toolpath, this.paint] = [toolpath, paint];
    const { entries, ramp } = legendOf(paint, toolpath);
    const items = entries.map(({ key, name, colour }) => {
      const item = made("li", "", name);
      item.dataset.key = key;
      item.style.setProperty("--swatch", colour);
      return item;
    });
    if (ramp) {
      const item = made("li", "ramp");
      const bar = made("span", "ramp-bar");
      bar.style.background = `linear-gradient(to right, ${ramp.colours.join(", ")})`;
      item.append(made("span", "", ramp.lowest), bar, made("span", "", ramp.highest));
      items.push(item);
    }
    this.legend.replaceChildren(...items);
    this.legend.hidden = items.length === 0;
  }
}
