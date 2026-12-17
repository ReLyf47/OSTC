"use strict";
const $ = id => document.getElementById(id);
const token = location.hash.slice(1) || sessionStorage.getItem("key");
if (token) sessionStorage.setItem("key", token);
history.replaceState(null, "", "/");
let sources = [], move = false, samples = [], running = false, paused = false;
let enabled = false, poll, redraw = 0;

async function api(action, params = {}) {
  const response = await fetch("/api", {
    method: "POST",
    headers: {"Content-Type": "application/json", Authorization: "Bearer " + token},
    body: JSON.stringify({action, ...params})
  });
  if (!response.ok) throw new Error(await response.text());
  return response.json();
}
function error(e) {
  $("error").hidden = !e;
  $("error").textContent = e ? (e.message || e) : "";
}
function click(id, action) {
  $(id).onclick = async () => {
    error();
    try { await action(); } catch (e) { error(e); }
  };
}
function operation(moving) {
  move = moving;
  $("move").setAttribute("aria-pressed", String(moving));
  $("copy").setAttribute("aria-pressed", String(!moving));
  $("start").firstElementChild.textContent = moving ? "Start move" : "Start copy";
  $("hint").textContent = moving
    ? "Same-volume moves use rename. Other moves verify each copy before deleting its source."
    : $("verify").checked ? "Read back each copy and compare it byte for byte."
    : "Each item keeps its name inside the destination folder.";
}
click("copy", () => operation(false));
click("move", () => operation(true));
$("verify").onchange = () => operation(move);
function add(paths) {
  sources = [...new Set([...sources, ...paths])];
  $("sources").replaceChildren();
  $("count").textContent = sources.length ? sources.length.toLocaleString() : "";
  for (const [i, path] of sources.entries()) {
    const li = document.createElement("li");
    const name = document.createElement("bdi");
    name.textContent = path;
    const remove = document.createElement("button");
    remove.textContent = "×";
    remove.className = "icon";
    remove.setAttribute("aria-label", "Remove " + path);
    remove.onclick = () => { sources.splice(i, 1); add([]); };
    li.append(name, remove);
    $("sources").append(li);
  }
}
function clean(value) { return value.trim().replace(/^"(.*)"$/, "$1"); }
function addInput() {
  const path = clean($("source").value);
  if (path) { add([path]); $("source").value = ""; }
}
click("add", addInput);
$("source").onkeydown = e => { if (e.key === "Enter") addInput(); };
$("source").onpaste = e => {
  const paths = e.clipboardData.getData("text").split(/\r?\n/).map(clean).filter(Boolean);
  if (paths.length > 1) { e.preventDefault(); add(paths); }
};
click("pickFiles", async () => add(await api("files")));
click("pickFolder", async () => add(await api("directory")));
click("pickDestination", async () => {
  const paths = await api("directory");
  if (paths.length) $("destination").value = paths[0];
});

function showSetting(on) {
  enabled = on;
  $("enabled").textContent = on ? "On" : "Off";
  $("enabled").classList.toggle("active", on);
  $("switch").textContent = on ? "Turn off" : "Turn on";
}
click("explorer", async () => {
  showSetting((await api("init")).enabled);
  $("settings").showModal();
});
click("close", () => $("settings").close());
click("switch", async () => {
  $("settings").close();
  showSetting(await api("explorer", {on: !enabled}));
});
click("start", async () => {
  addInput();
  if (!sources.length) { $("source").focus(); throw Error("Add a source file or folder."); }
  if (!clean($("destination").value)) {
    $("destination").focus(); throw Error("Choose a destination folder.");
  }
  if ($("conflict").value === "replace") return $("warning").showModal();
  await start();
});
click("back", () => $("warning").close());
click("confirm", async () => { $("warning").close(); await start(); });
async function start() {
  const options = {sources, destination: clean($("destination").value), move,
    verify: $("verify").checked, conflict: $("conflict").value, workers: Number($("workers").value)};
  $("start").disabled = true;
  try {
    samples = [];
    const result = await api("start", {options});
    redraw++;
    paint(result);
    schedule();
  } finally { $("start").disabled = false; }
}

function bytes(n) {
  const units = ["B", "KiB", "MiB", "GiB", "TiB"];
  const i = Math.min(4, Math.floor(Math.log2(Math.max(1, n)) / 10));
  return (n / (1024 ** i)).toFixed(i ? 1 : 0) + " " + units[i];
}
function duration(n) {
  if (n < 1) return n.toFixed(3) + " s";
  const whole = Math.floor(n);
  return [Math.floor(whole / 3600), Math.floor(whole / 60) % 60, whole % 60]
    .map(k => String(k).padStart(2,"0")).join(":");
}
function graph() {
  const canvas = $("graph");
  const scale = devicePixelRatio || 1, w = canvas.clientWidth, h = canvas.clientHeight;
  canvas.width = w * scale; canvas.height = h * scale;
  const g = canvas.getContext("2d");
  g.scale(scale, scale);
  g.strokeStyle = "#343a40"; g.lineWidth = 1;
  for (let i = 0; i <= 4; i++) {
    const y = 1 + (h - 2) * i / 4;
    g.beginPath(); g.moveTo(0, y); g.lineTo(w, y); g.stroke();
  }
  if (!samples.length) return;
  const peak = Math.max(1, ...samples);
  const points = samples.length === 1 ? [samples[0],samples[0]] : samples;
  g.beginPath();
  points.forEach((n, i) => g.lineTo(w * i / (points.length - 1), h - 2 - n / peak * (h - 10)));
  g.strokeStyle = "#60e5c0"; g.lineWidth = 2; g.stroke();
  const fill = g.createLinearGradient(0,0,0,h);
  fill.addColorStop(0, "#60e5c045"); fill.addColorStop(1, "#60e5c004");
  g.lineTo(w,h); g.lineTo(0,h); g.closePath(); g.fillStyle = fill; g.fill();
}
let previous;
function paint(s) {
  $("live").hidden = false;
  $("editor").hidden = true;
  running = !s.done;
  paused = s.paused;
  const doneText = s.cancelled ? "Cancelled" : s.failed ? "Finished with errors" :
    s.skipped ? "Finished with skips" : move ? "Move complete" : "Copy complete";
  $("status").textContent = s.done ? doneText : paused ? "Paused" :
    s.scanning ? "Scanning & transferring" : move ? "Moving files" : "Copying files";
  const bar = document.querySelector("progress");
  const activeBytes = Math.max(0, s.bytes - (previous?.bytes || 0));
  const delta = s.elapsed - (previous?.elapsed || 0);
  const mean = s.bytes / Math.max(.000001, s.elapsed);
  if (!s.paused && delta > 0) {
    samples.push(activeBytes / delta);
    if (samples.length > 100) samples.shift();
  }
  previous = s;
  const speed = s.done ? mean : paused ? 0 : (samples.at(-1) || 0);
  $("rate").textContent = bytes(speed) + "/s" + (s.done ? " avg" : "");
  $("elapsed").textContent = duration(s.elapsed);
  graph();
  let ratio = s.total ? s.processed / s.total : (s.files + s.skipped) / Math.max(1,s.found);
  if (s.done && !s.cancelled && !s.failed) ratio = 1;
  if (s.scanning) { bar.removeAttribute("value"); $("percent").textContent = ""; }
  else {
    bar.value = ratio;
    $("percent").textContent = Math.floor(100 * ratio) + "%";
  }
  $("volume").textContent = bytes(s.bytes) + (s.done ? " copied" : " of " + bytes(s.total));
  $("eta").textContent = !s.done && !paused && !s.scanning && mean && s.total > s.processed ?
    "About " + duration((s.total - s.processed) / mean) + " left" : "";
  $("path").textContent = s.done ? $("destination").value : s.current;
  $("path").title = $("path").textContent;
  $("counts").textContent = s.files.toLocaleString() + " copied · " + s.renamed.toLocaleString() + " renamed";
  $("skips").textContent = s.skipped.toLocaleString() + " skipped · " + s.failed.toLocaleString() + " errors";
  $("issues").hidden = !s.errors;
  $("issues").textContent = (s.errors || []).join("\n");
  $("pause").textContent = paused ? "Resume" : "Pause";
  $("cancel").hidden = $("pause").hidden = s.done;
  $("again").hidden = $("reset").hidden = !s.done;
}
function schedule() {
  clearTimeout(poll);
  poll = setTimeout(refresh, running ? 250 : 12000);
}
async function refresh() {
  const id = redraw;
  try {
    const status = await api("status");
    if (status && id === redraw && (running || $("live").hidden)) paint(status);
    schedule();
  } catch (e) { error("Lost connection to NotTeraCopy. Reopen the application."); }
}
async function control(action) { redraw++; paint(await api(action)); schedule(); }
click("pause", () => control(paused ? "resume" : "pause"));
click("cancel", () => control("cancel"));
async function reset(clear) {
  redraw++;
  await api("reset");
  $("live").hidden = true;
  $("editor").hidden = false;
  previous = null;
  if (clear) {
    sources = []; add([]);
    $("destination").value = "";
    $("conflict").value = "skip";
    operation(false);
  }
  schedule();
}
click("again", () => reset(false));
click("reset", () => reset(true));
window.onresize = () => { if (!$("live").hidden) graph(); };
async function init() {
  const data = await api("init");
  $("version").textContent = data.version === "dev" ? "dev" : "v" + data.version;
  $("explorer").hidden = !data.windows;
  showSetting(data.enabled);
  const o = data.options.sources ? data.options : data;
  add(o.sources || []);
  $("destination").value = o.destination;
  $("workers").value = o.workers || 0;
  $("conflict").value = o.conflict || (o.destination && !o.move ? "keep" : "skip");
  $("verify").checked = Boolean(o.verify);
  operation(o.move);
  await refresh();
}
init().catch(error);
