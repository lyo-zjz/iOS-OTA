"use strict";
const get = id => document.getElementById(id);
const screenView = get("screen");
const draw = screenView.getContext("2d", { alpha: false });
const controls = document.querySelectorAll("aside button");
const input = get("value");
let audio = false, frame = 0, count = 0, id = 0, reading = null, pending = null, start = null, stopped = false;
let seenAt = 0, lastRate = 0;
let key = location.hash.slice(1);
history.replaceState(null, "", "/");
const socket = new WebSocket("ws://" + location.host + "/stream");
socket.binaryType = "arraybuffer";
socket.onopen = () => { socket.send(key); key = ""; };

function status(text, active) {
  get("status").textContent = text;
  document.body.toggleAttribute("data-live", active);
  controls.forEach(button => button.disabled = !active || !!pending || !!start || (!!reading && button.dataset.inspect === "read"));
}
function clearInspector() {
  get("items").replaceChildren();
  get("info").textContent = "Read text or inspect accessible controls.";
}
function stop() {
  if (stopped) return;
  stopped = true;
  socket.close();
  key = input.value = "";
  if (pending) pending.original = "";
  clearInspector();
  screenView.width = screenView.width;
  get("receipt").textContent = pending ? "Result unknown" : "";
  get("fps").textContent = "";
  get("stop").disabled = input.disabled = true;
  get("notice").hidden = false;
  get("notice").textContent = "Session ended";
  status("Stopped", false);
}
get("stop").onclick = stop;
window.addEventListener("pagehide", stop);
socket.onclose = socket.onerror = stop;
status("Connecting", false);

function active() {
  return !stopped && frame && performance.now() - seenAt < 1800;
}
setInterval(() => {
  if (!stopped && frame && !active()) {
    status("Waiting", false);
    get("fps").textContent = "";
  }
}, 300);

async function paint(bytes) {
  const bitmap = await createImageBitmap(new Blob([new Uint8Array(bytes, 8)], {type:"image/jpeg"}));
  if (stopped) { bitmap.close(); return; }
  requestAnimationFrame(() => {
    if (!stopped) {
      if (screenView.width !== bitmap.width || screenView.height !== bitmap.height || !frame) {
        screenView.width = bitmap.width;
        screenView.height = bitmap.height;
        get("size").textContent = bitmap.width + " × " + bitmap.height + (audio ? " · Mac audio" : " · Portrait");
        get("notice").hidden = true;
      }
      draw.drawImage(bitmap, 0, 0);
      frame = Number(new DataView(bytes).getBigUint64(0));
      seenAt = performance.now();
      if (!lastRate) lastRate = seenAt;
      count++;
      if (seenAt - lastRate >= 1000) {
        get("fps").textContent = Math.round(count * 1000 / (seenAt - lastRate)) + " fps";
        count = 0;
        lastRate = seenAt;
      }
      status("Live", true);
      socket.send("painted");
    }
    bitmap.close();
  });
}

function inspect(data, elapsed) {
  const list = get("items");
  list.replaceChildren();
  for (const item of data.items) {
    const li = document.createElement("li");
    const label = item.secure ? "Secure field" : item.text || item.identifier || item.role;
    li.textContent = label;
    const detail = document.createElement("small");
    detail.textContent = data.source === "vision" ? Math.round(100 * item.confidence) + "%" :
      [item.role, item.identifier, item.disabled ? "Disabled" : "", item.focused ? "Focused" : ""].filter(s => s && s !== label).join(" · ");
    if (detail.textContent) li.append(detail);
    list.append(li);
  }
  list.scrollTop = 0;
  get("info").textContent = data.items.length + (data.source === "vision" ? " text regions" : " controls") + " · " + elapsed;
}

socket.onmessage = event => {
  if (stopped) return;
  if (typeof event.data !== "string") { paint(event.data).catch(stop); return; }
  const msg = JSON.parse(event.data);
  if (msg.ready) { audio = msg.audio; get("composer").hidden = !msg.clipboard; return; }
  if (msg.confirmed) {
    if (frame === msg.confirmed) {
      seenAt = performance.now();
      status("Live", true);
    }
    return;
  }
  const isReading = msg.id === reading?.id;
  const request = isReading ? reading : pending;
  if (!request || msg.id !== request.id) { stop(); return; }
  if (isReading) {
    reading = null;
    if (msg.id !== id) {
      status(active() ? "Live" : "Waiting", active());
      return;
    }
  } else {
    pending = null;
  }
  const elapsed = Math.round(performance.now() - request.time) + " ms";
  const error = msg.error?.message || msg.result?.reason;
  const receipt = get("receipt");
  if (request.method.startsWith("touch.")) {
    if (error) start = null;
    else if (request.method !== "touch.up") {
      pump();
      return;
    } else {
      start = null;
    }
  }
  receipt.toggleAttribute("data-error", !!error || msg.result?.clipboard_restored === false);
  if (error) {
    receipt.textContent = (msg.error?.outcome === "not_sent" ? "Not sent" : "Result unknown") + " · " + error.replaceAll("_", " ");
  } else if (msg.result?.items) {
    inspect(msg.result, elapsed);
    receipt.textContent = "";
  } else {
    if (request.method === "type" && input.value === request.original) input.value = "";
    receipt.textContent = msg.result?.clipboard_restored === false ? "Sent · Clipboard changed" : "Sent · " + elapsed;
  }
  status(active() ? "Live" : "Waiting", active());
};

function act(method, params = {}) {
  const stroke = method.startsWith("touch.");
  if (pending || (!stroke && (start || !active())) || (reading && method === "read")) return;
  const request = {method, id:++id, time:performance.now(), original:params.value};
  if (method === "read") reading = request;
  else pending = request;
  if (!stroke || method === "touch.down") clearInspector();
  get("receipt").textContent = stroke ? "Touching…" : (method === "tree" || method === "read") ? "Reading…" : "Sending…";
  status("Live", true);
  socket.send(JSON.stringify({id,frame,method,params}));
}
document.querySelectorAll("[data-button]").forEach(b => b.onclick = () => act("button",{name:b.dataset.button}));
document.querySelectorAll("[data-inspect]").forEach(b => b.onclick = () => act(b.dataset.inspect));
get("composer").onsubmit = e => {
  e.preventDefault();
  if (input.value) act("type", {value:input.value});
};

function point(e) {
  const r = screenView.getBoundingClientRect();
  const p = [(e.clientX - r.left) / r.width, (e.clientY - r.top) / r.height];
  return p.every(v => v >= 0 && v <= 1) ? p : null;
}
// Retain the latest position while a report is in flight. Never drop lift.
function pump() {
  if (!start || pending || stopped) return;
  if (start.released) act("touch.up", {point:start.last});
  else if (start.moved) {
    start.moved = false;
    act("touch.move", {point:start.last});
  }
}
screenView.onpointerdown = e => {
  const p = point(e);
  if (!e.isPrimary || e.button !== 0 || !active() || pending || start || !p) return;
  screenView.setPointerCapture(e.pointerId);
  start = {id:e.pointerId, last:p};
  act("touch.down", {point:p});
};
screenView.onpointermove = e => {
  if (!start || start.id !== e.pointerId || start.released) return;
  const p = point(e);
  if (p) {
    start.last = p;
    start.moved = true;
    pump();
  }
};
function lift(e) {
  if (!start || start.released || (e && e.pointerId !== start.id)) return;
  start.last = (e && point(e)) || start.last;
  start.released = true;
  pump();
}
screenView.onpointercancel = screenView.onpointerup = screenView.onlostpointercapture = lift;
window.addEventListener("blur", () => lift());
