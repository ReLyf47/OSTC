"use strict";
const $ = id => document.getElementById(id);
const token = location.hash.slice(1) || sessionStorage.getItem("key");
if (token) sessionStorage.setItem("key", token);
history.replaceState(null, "", "/");

let sources = [], move = false, currentTab = "list", state, timer, requestID = 0;
let samples = [], prior, question, lastWritten = -1, rowTime = 0, taskNumber = 0;
let starting = false, windows = false, review, recorded = false;
const recent = [], tasks = [];
const bar = $("totalBar");
const compact = () => document.body.classList.contains("compact");
const active = () => Boolean(state && !state.done);
const text = (el, value) => { $(el).textContent = value; };
const name = path => path.split(windows ? "\\" : "/").pop() || path;
// The filesystem paths in the transfer options always stay intact. Only the
// labels are abbreviated. Refit when numbers or the selected view change width.
const ruler = document.createElement("canvas").getContext("2d");
const pathLabels = new Map();
function renderPath(el) {
  const label = pathLabels.get(el);
  const width = el.clientWidth;
  if (!label || !width || width === label.width) return;
  label.width = width;
  const style = getComputedStyle(el);
  ruler.font = [style.fontWeight, style.fontSize, style.fontFamily].join(" ");
  const measure = value => ruler.measureText(value).width;
  const space = width - measure(label.prefix) - 4;
  el.textContent = label.prefix + fitPath(label.path, space, measure);
}
const fitLabels = new ResizeObserver(entries => {
  for (const entry of entries) renderPath(entry.target);
});
function showPath(id, path, prefix = "") {
  const el = $(id), previous = pathLabels.get(el);
  if (previous?.path === path && previous.prefix === prefix) return;
  if (!previous) fitLabels.observe(el);
  pathLabels.set(el, {path, prefix});
  el.title = path;
  el.setAttribute("aria-label", path);
  renderPath(el);
}
function clean(value) { return value.replace(/^"(.*)"$/, "$1"); }
function bytes(n) {
  const units = ["B","KiB","MiB","GiB","TiB"];
  const i = Math.min(4, Math.floor(Math.log2(Math.max(1,n)) / 10));
  return (n / 1024 ** i).toFixed(i ? 1 : 0) + " " + units[i];
}
function duration(n) {
  if (n < 1) return n.toFixed(2) + " s";
  return [Math.floor(n/3600), Math.floor(n/60)%60, Math.floor(n)%60]
    .map(v => String(v).padStart(2,"0")).join(":");
}
async function api(action, params = {}) {
  const result = await fetch("/api", {
    method: "POST", headers: {"Content-Type":"application/json",Authorization:"Bearer "+token},
    body: JSON.stringify({action,...params}), keepalive:action==="closed"
  });
  if (!result.ok) throw Error((await result.text()).trim());
  return result.json();
}
function error(e) {
  $("error").hidden = !e;
  text("error", e ? (e.message || e) : "");
}
function click(id, action) {
  $(id).onclick = async () => {
    error();
    try { await action(); } catch (e) { error(e); }
  };
}
function tab(id) {
  currentTab = id;
  document.querySelectorAll("[data-tab]").forEach(btn => {
    const selected = btn.dataset.tab === id;
    $(btn.dataset.tab).hidden = !selected;
    btn.setAttribute("aria-pressed", String(selected));
  });
  if (id === "list" && state) loadRows(true).catch(error);
}
document.querySelectorAll("[data-tab]").forEach(btn => btn.onclick = () => tab(btn.dataset.tab));
function resize(small, changeWindow = true) {
  document.body.classList.toggle("compact", small);
  const details = $("toggle");
  const caption = small ? "Details" : "Compact";
  details.textContent = caption;
  details.setAttribute("aria-expanded", String(!small));
  if (changeWindow && window.chrome?.webview) {
    window.chrome.webview.postMessage(small ? "compact" : "details");
  } else if (changeWindow && windows && matchMedia("(display-mode: standalone)").matches) {
    window.resizeTo(small ? 740 : 990, small ? 315 : 710);
  }
  if (state) { graph(); if (!small && currentTab === "list") loadRows(true).catch(error); }
}
click("toggle", () => resize(!compact()));
$("plot").ondblclick = () => resize(!compact());
window.onresize = () => { if (state) graph(); };
click("settings", () => tab("options"));

function operation(moving) {
  move = moving;
  text("start", move ? "Move here" : "Copy here");
  text("hint", move ? "Verified moves remove each source after copying. Local moves use rename." :
    "Each item keeps its name in the target folder.");
}
function updateTarget() {
  const path = clean($("destination").value);
  showPath("to", path || "Choose a folder…");
}
$("destination").oninput = updateTarget;
function label() {
  return sources.length > 1 ? sources.length.toLocaleString()+" items" : sources[0] ? name(sources[0]) : "New transfer";
}
function row(path, size, status, index) {
  const tr = document.createElement("tr");
  const a = tr.insertCell(), b = tr.insertCell(), c = tr.insertCell();
  a.textContent = name(path);
  const sub = document.createElement("small");
  sub.textContent = path;
  a.title = path; a.append(sub);
  b.textContent = size == null ? "—" : bytes(size);
  c.textContent = status[0].toUpperCase()+status.slice(1);
  c.className = status;
  if (index != null) {
    const remove = document.createElement("button");
    remove.textContent = "×"; remove.className = "plain";
    remove.setAttribute("aria-label","Remove "+path);
    remove.onclick = () => { sources.splice(index,1); add([]); };
    c.append(remove);
  }
  return tr;
}
function add(paths) {
  sources = [...new Set([...sources,...paths])];
  $("items").replaceChildren(...sources.slice(0,1000).map((p,i) => row(p,null,"ready",i)));
  $("empty").hidden = sources.length > 0;
  showPath("from",sources.length === 1 ? sources[0] : sources.length ? label() : "No items selected");
  $("from").title = sources.slice(0,12).join("\n");
  text("count",sources.length.toLocaleString()+" selected"+(sources.length>1000 ? " · showing first 1,000":""));
  text("currentTask",label());
  $("currentTask").title = label();
  text("modeText","Ready");
}
function addInput() {
  const path = clean($("source").value);
  if (path) { add([path]); $("source").value = ""; }
}
click("add",addInput);
click("clear",() => { sources=[]; add([]); });
$("source").onkeydown = e => { if (e.key === "Enter") addInput(); };
$("source").onpaste = e => {
  const paths = e.clipboardData.getData("text").split(/\r?\n/).map(clean).filter(Boolean);
  if (paths.length>1) { e.preventDefault(); add(paths); }
};
async function pick(type) {
  const paths = await api(type);
  if (!state && paths.length) { add(paths); tab("list"); }
}
click("files", () => pick("files"));
click("folders", () => pick("directory"));
function target(moving) {
  operation(moving); addInput();
  if (!sources.length) { tab("list"); $("source").focus(); throw Error("Add a file or folder first."); }
  tab("dest");
  $("destination").focus();
}
click("copy",() => target(false));
click("move",() => target(true));
click("to",() => tab("dest"));
click("browse",async () => {
  const paths = await api("directory");
  if (paths.length && !state) { $("destination").value = paths[0]; updateTarget(); }
});

function prefs(data) {
  $("led").classList.toggle("on",data.enabled);
  $("handle").checked = data.startupEnabled || data.enabled;
  text("listenerStatus", data.enabled ?
    (data.startupEnabled ? "Active now and set to start at sign-in." : "Active now. Click Apply to keep it enabled after sign-in.") :
    (data.startupEnabled ? "Set to start at sign-in. Click Apply to start now." : "Currently off."));
  $("always").checked = data.skipChooser;
  $("always").disabled = !$("handle").checked;
}
$("handle").onchange = () => { $("always").disabled = !$("handle").checked; };
click("explorer",async () => { prefs(await api("init")); $("preferences").showModal(); });
click("close", () => $("preferences").close());
click("apply",async () => {
  $("preferences").close();
  const enabled = await api("explorer",{on:$("handle").checked});
  $("led").classList.toggle("on",enabled);
  await api("chooser",{on:enabled && $("always").checked});
});

function conflict(q) {
  if (q?.ID === question?.ID) return;
  question = q;
  if (!q) { $("collision").close(); return; }
  if (innerHeight<365) resize(false);
  for (const [key, side] of [["left","Source"],["right","Destination"]]) {
    text(key+"Path",q[side]);
    text(key+"Info",bytes(q[side+"Size"])+" · "+new Date(q[side+"Time"]).toLocaleString());
  }
  $("all").checked = false;
  $("collision").showModal();
}
for (const choice of ["skip","replace","keep","cancelJob"]) {
  click(choice,async () => {
    const id = question.ID;
    const decision = {Action: choice === "cancelJob" ? "cancel" : choice, All:$("all").checked};
    await control("resolve",{id,decision});
  });
}
$("collision").oncancel = e => { e.preventDefault(); $("cancelJob").click(); };

function graph() {
  const canvas=$("graph"), g=canvas.getContext("2d");
  const w=canvas.clientWidth, h=canvas.clientHeight, scale=devicePixelRatio || 1;
  canvas.width=w*scale; canvas.height=h*scale; g.scale(scale,scale);
  const theme = getComputedStyle(document.documentElement);
  const accent = theme.getPropertyValue("--accent").trim();
  g.lineWidth=1; g.strokeStyle=theme.getPropertyValue("--line").trim();
  for (let i=1;i<8;i++) {
    g.beginPath();g.moveTo(w*i/8,0);g.lineTo(w*i/8,h);g.stroke();
  }
  if (samples.length) {
    const peak=Math.max(1,...samples);
    const points=samples.length===1 ? [samples[0],samples[0]] : samples;
    g.beginPath();
    points.forEach((n,i) => g.lineTo(w*i/(points.length-1),h-2-n/peak*h*.34));
    g.strokeStyle=accent;g.lineWidth=1.6;g.stroke();
    g.lineTo(w,h);g.lineTo(0,h);g.closePath();
    const fill=g.createLinearGradient(0,h*.6,0,h);
    fill.addColorStop(0,accent+"42");fill.addColorStop(1,accent+"0b");
    g.fillStyle=fill;g.fill();
  }
  const r=$("ring").getContext("2d");
  const fraction=state.done ? (state.cancelled || state.failed ? 0 : 1) : state.currentBytes / Math.max(1,state.currentSize);
  r.clearRect(0,0,48,48);r.lineWidth=6;
  for (const [part,color] of [[1,theme.getPropertyValue("--line").trim()],[fraction,accent]]) {
    r.beginPath();r.arc(24,24,18,-Math.PI/2,Math.PI*(2*part-.5));r.strokeStyle=color;r.stroke();
  }
  $("ring").title = state.current ? state.current+" · "+bytes(state.currentBytes)+" of "+bytes(state.currentSize) : "Current file";
}

async function loadRows(force) {
  const job = state, index = taskNumber;
  if (!job || compact() || currentTab!=="list") return;
  if (!force && (lastWritten === job.written || (!job.done && Date.now()-rowTime<800))) return;
  rowTime=Date.now();
  const rows=await api("rows");
  if (!state || index!==taskNumber || job.written<lastWritten) return;
  lastWritten=job.written;
  $("items").replaceChildren(...rows.map(e => {
    const tr=row(e.Source,e.Size,e.Result);
    tr.title=e.Source+" → "+e.Destination;
    return tr;
  }));
  text("count",job.written.toLocaleString()+" processed"+(job.written>rows.length?" · latest "+rows.length.toLocaleString()+" shown":""));
}
function status(s) {
  if (s.done) return s.cancelled ? "Stopped" : s.failed ? "Finished with errors" : s.skipped ? "Finished with skips" : move ? "Move complete" : "Copy complete";
  return s.prompt ? "Waiting for a decision" : s.paused ? "Paused" : s.scanning ? "Scanning" : move ? "Moving" : "Copying";
}
function toggleControls() {
  $("live").hidden=!state;
  $("editor").hidden=$("addLine").hidden=Boolean(state);
  for (const id of ["workers","verify","conflict","destination","browse","start"]) $(id).disabled=Boolean(state);
  $("new").disabled=active();
  $("pause").hidden=$("stop").hidden=!active();
  $("again").hidden=$("reset").hidden=active();
}
const {keepOpen, closeAfterSuccess} = makeCountdown($("stay"), $("eta"));
document.addEventListener("pointerdown",keepOpen,true);
document.addEventListener("keydown",keepOpen,true);
click("stay",keepOpen);
window.addEventListener("pagehide",e=>{
  if (!e.persisted && state?.done) api("closed").catch(()=>{});
});
function paint(s) {
  state=s;
  toggleControls();
  $("empty").hidden=true;
  const title=status(s), elapsed=duration(s.elapsed);
  text("status",title); text("modeText",title);
  text("pause",s.paused?"Resume":"Pause");
  const delta=s.elapsed-(prior?.elapsed||0);
  if (!s.paused && delta>0) {
    samples.push(Math.max(0,s.bytes-(prior?.bytes||0))/delta);
    if (samples.length>160) samples.shift();
  }
  prior=s;
  const mean=s.bytes/Math.max(.000001,s.elapsed);
  const speed=s.done ? mean : s.paused ? 0 : (samples.at(-1)||0);
  text("rate",bytes(speed)+"/s"+(s.done?" avg":""));
  text("eta",s.done ? elapsed : !s.scanning && !s.paused && !s.prompt && mean && s.total>s.processed ?
    duration((s.total-s.processed)/mean)+" left" : "");
  const percent=s.done && !s.cancelled && !s.failed ? 1 :
    Math.min(1,s.total ? s.processed/s.total : (s.files+s.skipped+s.renamed)/Math.max(1,s.found));
  if (s.scanning) { bar.removeAttribute("value"); text("percent",""); }
  else { bar.value=percent; text("percent",Math.floor(100*percent)+"%"); }
  document.title=(s.scanning?"":$("percent").textContent+" ")+title+" · OSTC";
  text("volume",s.done ? bytes(s.bytes)+" copied" : bytes(s.processed)+" / "+bytes(s.total));
  text("counts",(s.files+s.renamed).toLocaleString()+" done · "+s.skipped+" skipped · "+s.failed+" errors");
  text("verified",$("verify").checked?"Verify on":move?"Verify across volumes":"");
  showPath("active",s.current || (sources.length===1?sources[0]:label()));
  showPath("target",$("destination").value,"→ ");
  const stats={"Operation":move?"Move":"Copy","Elapsed":elapsed,"Average speed":bytes(mean)+"/s","Workers":s.workers,
    "Copied files":s.files,"Renamed items":s.renamed,"Skipped":s.skipped,"Errors":s.failed,"Copied data":bytes(s.bytes)};
  const list=document.querySelector("dl");list.replaceChildren();
  for (const [key,value] of Object.entries(stats)) {
    const dt=document.createElement("dt"), dd=document.createElement("dd");
    dt.textContent=key;dd.textContent=value;list.append(dt,dd);
  }
  const log=[move?"Move":"Copy",label(),"→",$("destination").value].join(" ");
  document.querySelector("pre").textContent=[log,title+" · "+elapsed,$("counts").textContent,...(s.errors||[])].join("\n");
  conflict(s.prompt);
  if (s.done && !recorded) {
    recorded=true; remember(title,log,elapsed);
    if (s.failed) {resize(false);tab("log");}
    else closeAfterSuccess(s);
  }
  graph();loadRows(false).catch(error);
}
function remember(title,log,elapsed) {
  const dest=$("destination").value;
  tasks.unshift({name:label(),title,dest,summary:log+"\n"+title+" · "+elapsed+"\n"+$("counts").textContent});
  if (tasks.length>12) tasks.pop();
  $("past").hidden=false;
  $("history").replaceChildren(...tasks.map(job=>{
    const b=document.createElement("button"), t=document.createElement("small");
    b.textContent=job.name; b.title=job.summary; t.textContent=job.title; b.append(t);
    b.onclick=()=>{ review=job; text("summary",job.summary); $("reuse").disabled=active(); $("review").showModal(); };
    return b;
  }));
  if (!recent.includes(dest)) recent.unshift(dest);
  $("recentFolders").replaceChildren(...recent.slice(0,5).map(path=>{
    const b=document.createElement("button");b.textContent=path;b.className="plain";b.title=path;
    b.onclick=()=>{if(!state){$("destination").value=path;updateTarget();}};
    return b;
  }));
}
click("dismiss",()=>$("review").close());
click("reuse",async()=>{$("review").close();await reset(true);$("destination").value=review.dest;updateTarget();});
click("currentTask",()=>tab("list"));

function schedule() {
  clearTimeout(timer);
  timer=setTimeout(refresh,active()?250:15000);
}
async function refresh() {
  const id=requestID;
  try {
    const job=await api("status");
    if (id===requestID && job && (!state || active())) paint(job);
    schedule();
  } catch(e) { error("OSTC disconnected. "+e.message); }
}
async function control(action,params={}) {
  requestID++;
  const result=await api(action,params);
  requestID++;
  if (result) paint(result);
  schedule();
}
click("pause",()=>control(state.paused?"resume":"pause"));
click("stop",()=>control("cancel"));
async function start() {
  if (starting || state) return;
  if (!sources.length) {tab("list");throw Error("Add at least one source.");}
  const destination=clean($("destination").value);
  if (!destination) {tab("dest");$("destination").focus();throw Error("Select a target directory.");}
  const options={sources,destination,move,workers:Number($("workers").value),conflict:$("conflict").value,verify:$("verify").checked};
  starting=true;
  requestID++;
  try {
    const job=await api("start",{options});
    recorded=false;prior=null;samples=[];lastWritten=-1;taskNumber++;
    $("items").replaceChildren();
    tab("list");
    resize(true);
    paint(job);
    schedule();
  } finally { starting=false; }
}
click("start",async()=>{
  if ($("conflict").value==="replace") return $("warning").showModal();
  await start();
});
click("back",()=>$("warning").close());
click("confirm",async()=>{$("warning").close();await start();});
async function reset(clear) {
  if (active()) return;
  keepOpen();
  requestID++;
  await api("reset");
  taskNumber++;
  state=null;toggleControls();resize(false);
  document.title="OSTC";
  if (clear) { sources=[]; $("destination").value="";$("source").value="";operation(false); }
  $("conflict").value="ask";
  updateTarget();add([]);tab("list");schedule();
}
click("reset",()=>reset(true));
click("new",()=>reset(true));
click("again",()=>reset(false));

async function init() {
  const data=await api("init");
  windows=data.windows;
  text("version",data.version==="dev"?"dev":"v"+data.version);
  $("explorer").hidden=!windows;
  prefs(data);
  const o=data.options.sources ? data.options : data;
  add(o.sources||[]);
  $("destination").value=o.destination;
  $("workers").value=o.workers||0;
  $("conflict").value=o.conflict||"ask";
  $("verify").checked=Boolean(o.verify);
  operation(o.move);updateTarget();
  const existing=await api("status");
  if(existing) {resize(true);paint(existing);}
  else if(o.destination && sources.length) {await start();}
  else resize(false);
  schedule();
}
init().catch(e=>{resize(false);error(e);schedule();});
