export const staleAfterSeconds = 15;
export const heatingMarginCelsius = 2;

const phases = {
  unknown: { title: "Unknown", tone: "neutral" },
  idle: { title: "Idle", tone: "neutral" },
  busy: { title: "Busy", tone: "active" },
  preparing: { title: "Preparing", tone: "active" },
  printing: { title: "Printing", tone: "active" },
  feeding: { title: "Changing filament", tone: "active" },
  pausing: { title: "Pausing", tone: "held" },
  paused: { title: "Paused", tone: "held" },
  resuming: { title: "Resuming", tone: "active" },
  stopping: { title: "Stopping", tone: "held" },
  stopped: { title: "Stopped", tone: "neutral" },
  complete: { title: "Complete", tone: "good" },
  failed: { title: "Failed", tone: "bad" },
};

const actionsOfPhase = {
  unknown: ["pause", "stop"],
  idle: [],
  busy: ["stop"],
  preparing: ["pause", "stop"],
  feeding: ["pause", "stop"],
  pausing: ["stop"],
  resuming: ["pause", "stop"],
  printing: ["pause", "stop"],
  paused: ["resume", "stop"],
  stopping: [],
  stopped: [],
  complete: [],
  failed: [],
};

const phasesThatCanStart = ["idle", "complete", "stopped", "failed"];
const phasesWithJobUnderway = ["preparing", "printing", "feeding", "pausing", "paused", "resuming", "stopping"];

const outcomes = {
  "": { title: "Underway", tone: "active" },
  complete: { title: "Complete", tone: "good" },
  stopped: { title: "Stopped", tone: "neutral" },
  failed: { title: "Failed", tone: "bad" },
  lost: { title: "Lost track", tone: "held" },
};

const trayStateLabels = {
  "in-use": { label: "In use", tone: "active" },
  loaded: { label: "Loaded", tone: "neutral" },
  "not-loaded": { label: "Empty", tone: "muted" },
  unknown: { label: "Unknown", tone: "held" },
};

export function phaseTitle(phase) {
  return (phases[phase] ?? { title: String(phase ?? "Unknown") }).title;
}

export function isWaitingForEarlierHome(status) {
  return Boolean(status?.home_note && /^Finishing\b/i.test(status.home_note));
}

export function allowedActions(phase, isCurrent, status = null) {
  if (!isCurrent) return actionsOfPhase.unknown;
  const actions = actionsOfPhase[phase] ?? actionsOfPhase.unknown;
  if (isWaitingForEarlierHome(status) && !actions.includes("stop")) return [...actions, "stop"];
  return actions;
}

export function canStartPrint(phase, isCurrent) {
  return isCurrent && phasesThatCanStart.includes(phase);
}

export function isJobUnderway(phase) {
  return phasesWithJobUnderway.includes(phase);
}

export function formatDuration(seconds) {
  const whole = Math.max(0, Math.round(Number(seconds) || 0));
  if (whole < 60) return `${whole} s`;
  const minutes = Math.floor(whole / 60);
  if (minutes < 60) return `${minutes} min`;
  return `${Math.floor(minutes / 60)} h ${String(minutes % 60).padStart(2, "0")} min`;
}

export function formatTemperature(celsius) {
  return `${Math.round(Number(celsius) || 0)}°`;
}

export function formatBytes(sizeBytes) {
  const size = Number(sizeBytes) || 0;
  if (size < 1000) return `${size} B`;
  if (size < 1e6) return `${(size / 1e3).toFixed(0)} kB`;
  if (size < 1e9) return `${(size / 1e6).toFixed(1)} MB`;
  return `${(size / 1e9).toFixed(1)} GB`;
}

export function formatClock(time) {
  const date = new Date(time);
  if (Number.isNaN(date.getTime())) return "";
  return date.toLocaleTimeString([], { hour: "numeric", minute: "2-digit" });
}

export function formatDay(time) {
  const date = new Date(time);
  if (Number.isNaN(date.getTime())) return "";
  return `${date.toLocaleDateString([], { month: "short", day: "numeric" })}, ${formatClock(date)}`;
}

function capitalizeSentence(text) {
  if (!text) return "";
  return text[0].toUpperCase() + text.slice(1);
}

function connectionOf(status, ageSeconds, isStreamOpen) {
  if (!isStreamOpen) return { state: "lost", text: "carbonctl is not answering" };
  if (!status) return { state: "waiting", text: "Waiting for the printer" };
  if (!status.is_connected) return { state: "lost", text: "Printer not connected" };
  if (ageSeconds > staleAfterSeconds) return { state: "stale", text: `No word for ${formatDuration(ageSeconds)}` };
  return { state: "live", text: "Live" };
}

function temperatureOf(label, reading, hasHeater) {
  const current = Number(reading?.current_celsius) || 0;
  const target = Number(reading?.target_celsius) || 0;
  let targetText = "";
  if (target > 0) targetText = `Target ${formatTemperature(target)}`;
  else if (hasHeater) targetText = "Off";
  return {
    label,
    currentText: formatTemperature(current),
    targetText,
    targetCelsius: target,
    isHeating: target > 0 && current < target - heatingMarginCelsius,
    isHot: current >= 50,
  };
}

function notesOf(status, phase, connection, isCurrent) {
  if (!status) return [];
  const notes = [];
  if (!isCurrent) {
    notes.push({
      tone: connection.state === "lost" ? "bad" : "held",
      text: `${connection.text}. Showing the last status carbonctl had.`,
    });
  }
  if (status.restart_reason) {
    notes.push({ tone: "bad", text: capitalizeSentence(status.restart_reason) });
  }
  if (status.preparation_stalled) {
    notes.push({
      tone: "bad",
      text: "Preparation stalled with no heater or movement progress; the printer may need a restart.",
    });
  }
  if (status.home_note) {
    notes.push({ tone: "held", text: status.home_note });
  }
  if (status.stop_note) {
    notes.push({ tone: "held", text: status.stop_note });
  }
  if (status.held_note) {
    notes.push({ tone: "held", text: status.held_note });
  }
  if (isCurrent && phase === "failed" && status.error_number) {
    notes.push({ tone: "bad", text: `The printer reported error ${status.error_number}.` });
  }
  if (isCurrent && phase === "unknown") {
    notes.push({
      tone: "held",
      text: `Machine states ${JSON.stringify(status.machine_states ?? [])}, print status ${status.print_status}.`,
    });
  }
  return notes;
}

// viewOfStatus turns one status of the API into everything the page shows of
// it. secondsSinceReceived is how long the page has held the status; now is
// the time, for the hour the print ends.
export function viewOfStatus(status, secondsSinceReceived, now, isStreamOpen = true) {
  const ageSeconds = (Number(status?.age_seconds) || 0) + secondsSinceReceived;
  const connection = connectionOf(status, ageSeconds, isStreamOpen);
  const isCurrent = connection.state === "live";
  const phase = status?.phase ?? "unknown";
  const described = phases[phase] ?? { title: String(phase), tone: "neutral" };
  const isUnderway = isJobUnderway(phase);
  const isFinishingHome = isCurrent && isWaitingForEarlierHome(status);
  const job = isUnderway && status?.job?.outcome ? null : status?.job ?? null;
  const remainingSeconds = Number(status?.remaining_seconds) || 0;
  const hasEstimate = isUnderway && remainingSeconds > 0;
  const progressPercent = Math.min(100, Math.max(0, Number(job?.progress_percent) || 0));
  const notes = notesOf(status, phase, connection, isCurrent);
  return {
    connection,
    isCurrent,
    isFinishingHome,
    phase,
    phaseTitle: !status ? "Waiting" : isFinishingHome && !isUnderway ? "Finishing home" : described.title,
    tone: !isCurrent ? "muted" : isFinishingHome && !isUnderway ? "held" : described.tone,
    notes,
    note: notes.map((entry) => entry.text).join(" "),
    startingFilename: (isUnderway && !job?.filename) || isFinishingHome ? status.starting_filename || null : null,
    job: job && {
      name: job.filename || "Unnamed job",
      caption: isUnderway ? "" : `Last job · ${(outcomes[job.outcome ?? ""] ?? outcomes.lost).title.toLowerCase()}`,
      layerText: job.total_layers > 0 ? `${job.current_layer} / ${job.total_layers}` : "—",
      progressPercent,
      progressText: `${Math.round(progressPercent)}%`,
    },
    showProgress: Boolean(job) && showsBuild(phase),
    isUnderway,
    elapsedText: isUnderway ? formatDuration(status.elapsed_seconds) : "—",
    remainingText: hasEstimate ? formatDuration(remainingSeconds) : "—",
    finishText: hasEstimate ? formatClock(new Date(now.getTime() + remainingSeconds * 1000)) : "—",
    temperatures: {
      nozzle: temperatureOf("Nozzle", status?.temperatures?.nozzle, true),
      bed: temperatureOf("Bed", status?.temperatures?.bed, true),
      chamber: temperatureOf("Chamber", status?.temperatures?.chamber, false),
    },
    actions: allowedActions(phase, isCurrent, status),
    canStart: !isFinishingHome && canStartPrint(phase, isCurrent),
    canMove: isCurrent && !isUnderway && !isFinishingHome,
    isLightOn: Boolean(status?.is_light_on),
    speedPercent: Number(status?.speed_percent) || 0,
    fansPercent: {
      model: Number(status?.fans_percent?.model) || 0,
      auxiliary: Number(status?.fans_percent?.auxiliary) || 0,
      chamber: Number(status?.fans_percent?.chamber) || 0,
    },
  };
}

export function titleOf(view, printerName) {
  const name = printerName || "Printer";
  if (view.isUnderway && view.job) return `${view.phaseTitle} ${view.job.progressText} · ${name}`;
  return `${view.phaseTitle} · ${name}`;
}

// describeEvent is one stored record as a line of the list, or null for a
// record the list leaves out: a layer is shown by the status, not the list.
export function describeEvent(record) {
  const event = record?.event ?? {};
  const line = { sequence: record?.sequence, timeText: formatClock(event.at), tone: "neutral", text: "" };
  const jobName = event.job?.filename || "a job";
  switch (event.kind) {
    case "layer-changed":
      return null;
    case "connected":
      line.text = "Connected to the printer";
      break;
    case "disconnected":
      line.text = "Disconnected from the printer";
      line.tone = "held";
      break;
    case "phase-changed":
      line.text = event.from ? `${phaseTitle(event.to)}, after ${phaseTitle(event.from).toLowerCase()}` : phaseTitle(event.to);
      line.tone = (phases[event.to] ?? phases.unknown).tone;
      break;
    case "unexpected-transition":
      line.text = `Unexpected change from ${phaseTitle(event.from).toLowerCase()} to ${phaseTitle(event.to).toLowerCase()}`;
      line.tone = "held";
      break;
    case "job-started":
      line.text = `Started ${jobName}`;
      line.tone = "active";
      break;
    case "job-ended": {
      const outcome = outcomes[event.job?.outcome ?? ""] ?? outcomes.lost;
      line.text = `${jobName} ended: ${outcome.title.toLowerCase()}`;
      line.tone = outcome.tone;
      break;
    }
    default:
      line.text = String(event.kind ?? "Unknown event");
  }
  return line;
}

export function isJobEvent(record) {
  return record?.event?.kind === "job-started" || record?.event?.kind === "job-ended";
}

export function describeJob(job) {
  const outcome = outcomes[job?.outcome ?? ""] ?? outcomes.lost;
  const started = new Date(job?.started_at);
  const ended = new Date(job?.ended_at);
  const hasDuration = !Number.isNaN(started.getTime()) && !Number.isNaN(ended.getTime()) && ended > started;
  const details = [formatDay(job?.started_at)];
  if (hasDuration) details.push(formatDuration((ended - started) / 1000));
  if (hasDuration && job?.total_layers > 0) details.push(`layer ${job.current_layer} / ${job.total_layers}`);
  return {
    name: job?.filename || "Unnamed job",
    outcomeText: outcome.title,
    tone: outcome.tone,
    detail: details.filter(Boolean).join(" · "),
  };
}

export function modelFacts({ bounds, estimatedSeconds, material, grams, layerCount }) {
  const size = bounds.highest.map((value, axis) => value - bounds.lowest[axis]);
  const facts = [];
  if (size.every((span) => Number.isFinite(span) && span >= 0)) {
    facts.push(["Path span (mm)", size.map((span) => span.toFixed(1)).join(" × ")]);
  }
  if (estimatedSeconds > 0) facts.push(["Est. time", formatDuration(estimatedSeconds)]);
  const filament = [material, grams > 0 && Number.isFinite(grams) && `${grams} g`].filter(Boolean);
  if (filament.length) facts.push(["Filament", filament.join(" · ")]);
  facts.push(["Layers", layerCount]);
  return facts;
}

export function describeFile(file) {
  const details = [];
  if (file?.size_bytes > 0) details.push(formatBytes(file.size_bytes));
  if (file?.total_layers > 0) details.push(`${file.total_layers} layers`);
  const created = formatDay(file?.created_at);
  if (created) details.push(created);
  return { name: file?.name || file?.path || "Unnamed file", detail: details.join(" · ") };
}

export function sortAndFilterFiles(files, query) {
  const sorted = [...files]
    .filter((file) => !file?.is_folder)
    .sort((left, right) => {
      const leftTime = Date.parse(left?.created_at ?? "") || 0;
      const rightTime = Date.parse(right?.created_at ?? "") || 0;
      if (rightTime !== leftTime) return rightTime - leftTime;
      return String(left?.name ?? "").localeCompare(String(right?.name ?? ""));
    });
  const needle = String(query ?? "").trim().toLowerCase();
  if (!needle) return sorted;
  return sorted.filter((file) => String(file?.name ?? file?.path ?? "").toLowerCase().includes(needle));
}

export function visibleFiles(files, query, { isDesktop = true, showAll = false, mobileLimit = 8 } = {}) {
  const matched = sortAndFilterFiles(files, query);
  const isFiltered = String(query ?? "").trim() !== "";
  if (isDesktop || showAll || isFiltered || matched.length <= mobileLimit) {
    return { shown: matched, total: matched.length, hiddenCount: 0 };
  }
  return { shown: matched.slice(0, mobileLimit), total: matched.length, hiddenCount: matched.length - mobileLimit };
}

// describeMaterials summarizes feeder trays while respecting state over stale names.
export function describeMaterials(materials) {
  const trays = [];
  for (const feeder of materials?.feeders ?? []) {
    for (const tray of feeder.trays ?? []) {
      const stateInfo = trayStateLabels[tray.state] ?? trayStateLabels.unknown;
      const isPresent = tray.state === "in-use" || tray.state === "loaded";
      const label = isPresent
        ? [tray.filament_name || tray.filament_type || "Filament"].filter((part) => part && !/^[—?\s-]+$/.test(part)).join(" ") || "Filament"
        : "Empty";
      const color = isPresent && /^#[0-9a-f]{6}$/i.test(tray.color ?? "") ? tray.color : null;
      trays.push({
        id: Number(tray.tray_id) + 1,
        label,
        stateText: stateInfo.label,
        tone: tray.is_active ? "active" : stateInfo.tone,
        color,
        isPresent,
      });
    }
  }
  return trays;
}

// describeHistoryTask reads one task of the printer's own history.
export function describeHistoryTask(task) {
  const outcome = outcomes[task?.outcome ?? ""] ?? { title: "Ended", tone: "neutral" };
  const began = new Date(task?.began_at);
  const ended = new Date(task?.ended_at);
  const details = [outcome.title, formatDay(task?.began_at)];
  if (ended > began) details.push(formatDuration((ended - began) / 1000));
  if (task?.total_layers > 0) details.push(`layer ${task.printed_layers} / ${task.total_layers}`);
  if (task?.error_reason) details.push(`error ${task.error_reason}`);
  return { name: task?.filename || "Unnamed task", tone: outcome.tone, detail: details.filter(Boolean).join(" · ") };
}

// problemDetail is the reason a failed call gives: the detail of its problem
// document, or what there is.
export function problemDetail(statusCode, bodyText) {
  let problem = null;
  try {
    problem = JSON.parse(bodyText);
  } catch {
    problem = null;
  }
  let reason;
  if (problem === null || typeof problem !== "object" || (!problem.detail && !problem.title)) {
    reason = String(bodyText ?? "").trim() || `The server answered ${statusCode}.`;
  } else {
    reason = problem.detail || problem.title;
    for (const issue of Array.isArray(problem.errors) ? problem.errors : []) {
      reason += `; ${issue.location}: ${issue.message}`;
    }
  }
  return capitalizeSentence(reason.replace(/^(?:session|service|printer|api):\s+/i, ""));
}

export function appendRecord(records, record, maximum) {
  if (records.some((kept) => kept.sequence === record.sequence)) return records;
  return [...records, record].slice(-maximum);
}

function showsBuild(phase) {
  return isJobUnderway(phase) || ["complete", "failed", "stopped"].includes(phase);
}
