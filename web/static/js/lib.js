// Shared helpers for every screen. Plain JavaScript, no build step.
//
// Asset codes, issuers and Umbra's reasons come from on-chain data anyone can write, so
// text is only ever set with textContent (through h()), never innerHTML.

export const state = { config: null, gen: 0, cleanup: null };

// ---------- DOM ----------

export function h(tag, attrs, ...children) {
  const el = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs || {})) {
    if (v === null || v === undefined || v === false) continue;
    if (k === "class") el.className = v;
    else if (k.startsWith("on")) el.addEventListener(k.slice(2), v);
    else el.setAttribute(k, v === true ? "" : v);
  }
  append(el, children);
  return el;
}

function append(el, children) {
  for (const c of children.flat(Infinity)) {
    if (c === null || c === undefined || c === false) continue;
    el.append(c instanceof Node ? c : document.createTextNode(String(c)));
  }
}

// mount replaces a container's children, skipping null and false (replaceChildren would
// print "null").
export function mount(el, ...children) {
  el.replaceChildren();
  append(el, children);
  return el;
}

const SVG = "http://www.w3.org/2000/svg";
// Lucide (ISC, web/CREDITS.md), inlined as path data.
const glyphs = {
  deposits: ["M12 17V3", "m6 11 6 6 6-6", "M19 21H5"],
  intents: ["M6 22a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h8a2.4 2.4 0 0 1 1.704.706l3.588 3.588A2.4 2.4 0 0 1 20 8v12a2 2 0 0 1-2 2z", "M14 2v5a1 1 0 0 0 1 1h5", "M10 9H8", "M16 13H8", "M16 17H8"],
  webhooks: ["M18 16.98h-5.99c-1.1 0-1.95.94-2.48 1.9A4 4 0 0 1 2 17c.01-.7.2-1.4.57-2", "m6 17 3.13-5.78c.53-.97.1-2.18-.5-3.1a4 4 0 1 1 6.89-4.06", "m12 6 3.13 5.73C15.66 12.7 16.9 13 18 13a4 4 0 0 1 0 8"],
  developers: ["m18 16 4-4-4-4", "m6 8-4 4 4 4", "m14.5 4-5 16"],
  reconcile: ["M3 12a9 9 0 0 1 9-9 9.75 9.75 0 0 1 6.74 2.74L21 8", "M21 3v5h-5", "M21 12a9 9 0 0 1-9 9 9.75 9.75 0 0 1-6.74-2.74L3 16", "M8 16H3v5"],
  topup: ["M19 7V4a1 1 0 0 0-1-1H5a2 2 0 0 0 0 4h15a1 1 0 0 1 1 1v4h-3a2 2 0 0 0 0 4h3a1 1 0 0 0 1-1v-2a1 1 0 0 0-1-1", "M3 5v14a2 2 0 0 0 2 2h15a1 1 0 0 0 1-1v-4"],
  panel: ["M3 5a2 2 0 0 1 2-2h14a2 2 0 0 1 2 2v14a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z", "M8 9h8", "M8 12h8", "M8 15h8"],
  copy: ["M10 8h10a2 2 0 0 1 2 2v10a2 2 0 0 1-2 2H10a2 2 0 0 1-2-2V10a2 2 0 0 1 2-2z", "M4 16c-1.1 0-2-.9-2-2V4c0-1.1.9-2 2-2h10c1.1 0 2 .9 2 2"],
  check: ["M20 6 9 17l-5-5"],
  external: ["M15 3h6v6", "M10 14 21 3", "M18 13v6a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V8a2 2 0 0 1 2-2h6"],
  close: ["M18 6 6 18", "m6 6 12 12"],
  back: ["m15 18-6-6 6-6"],
  treasury: ["M10 18v-7", "M11.12 2.198a2 2 0 0 1 1.76.006l7.866 3.847c.476.233.31.949-.22.949H3.474c-.53 0-.695-.716-.22-.949z", "M14 18v-7", "M18 18v-7", "M3 22h18", "M6 18v-7"],
  intelligence: ["M22 12h-2.48a2 2 0 0 0-1.93 1.46l-2.35 8.36a.25.25 0 0 1-.48 0L9.24 2.18a.25.25 0 0 0-.48 0l-2.35 8.36A2 2 0 0 1 4.49 12H2"],
  sun: ["M16 12a4 4 0 1 1-8 0 4 4 0 0 1 8 0", "M12 2v2", "M12 20v2", "m4.93 4.93 1.41 1.41", "m17.66 17.66 1.41 1.41", "M2 12h2", "M20 12h2", "m6.34 17.66-1.41 1.41", "m19.07 4.93-1.41 1.41"],
  moon: ["M12 3a6 6 0 0 0 9 9 9 9 0 1 1-9-9Z"],
  monitor: ["M4 4h16a2 2 0 0 1 2 2v10a2 2 0 0 1-2 2H4a2 2 0 0 1-2-2V6a2 2 0 0 1 2-2z", "M8 21h8", "M12 17v4"],
};

export function icon(name, size = 20) {
  const svg = document.createElementNS(SVG, "svg");
  svg.setAttribute("viewBox", "0 0 24 24");
  svg.setAttribute("width", size);
  svg.setAttribute("height", size);
  svg.setAttribute("fill", "none");
  svg.setAttribute("stroke", "currentColor");
  svg.setAttribute("stroke-width", "1.9");
  svg.setAttribute("stroke-linecap", "round");
  svg.setAttribute("stroke-linejoin", "round");
  svg.setAttribute("aria-hidden", "true");
  svg.setAttribute("focusable", "false");
  for (const d of glyphs[name] || []) {
    const p = document.createElementNS(SVG, "path");
    p.setAttribute("d", d);
    svg.append(p);
  }
  return svg;
}

// ---------- network ----------

export async function api(path, opts) {
  let res;
  try {
    res = await fetch(path, opts);
  } catch {
    throw new Error("The server did not answer. Check that manivardd is running, then retry.");
  }
  let body = null;
  try { body = await res.json(); } catch { /* not JSON */ }
  if (!res.ok) {
    const err = new Error((body && body.error) || `The server answered ${res.status}.`);
    err.status = res.status;
    err.body = body;
    throw err;
  }
  return body;
}

export function postJSON(path, data) {
  return api(path, { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(data || {}) });
}

// ---------- text ----------

export function short(s, head = 6, tail = 4) {
  return s && s.length > head + tail + 1 ? `${s.slice(0, head)}…${s.slice(-tail)}` : s;
}

// Stellar account and contract keys (56 characters) and 64-digit hashes inside free text
// become short labels with the whole value in the tooltip and in the copied text.
const longValue = /\b(?:([A-Za-z0-9]{1,12}):)?([GC][A-Z2-7]{55}|[0-9a-f]{64})\b/g;

export function richText(text) {
  const out = [];
  let last = 0;
  for (const m of text.matchAll(longValue)) {
    if (m.index > last) out.push(text.slice(last, m.index));
    out.push(h("abbr", { class: "key", title: m[2] }, (m[1] ? `${m[1]} ` : "") + short(m[2], 6, 4)));
    last = m.index + m[0].length;
  }
  if (last < text.length) out.push(text.slice(last));
  return out;
}

const dateTime = new Intl.DateTimeFormat(undefined, { dateStyle: "medium", timeStyle: "medium" });
const relative = new Intl.RelativeTimeFormat(undefined, { numeric: "auto" });

export function absolute(iso) {
  return dateTime.format(new Date(iso));
}

// when shows recent times relative ("4 minutes ago") and older ones in full, with the exact
// time on hover.
export function when(iso) {
  const t = new Date(iso);
  const secs = Math.round((t - Date.now()) / 1000);
  const abs = Math.abs(secs);
  let text;
  if (abs < 45) text = relative.format(secs, "second");
  else if (abs < 2700) text = relative.format(Math.round(secs / 60), "minute");
  else if (abs < 86400) text = relative.format(Math.round(secs / 3600), "hour");
  else text = dateTime.format(t);
  return h("time", { datetime: iso, title: dateTime.format(t) }, text);
}

setInterval(() => {
  for (const t of document.querySelectorAll("time[datetime]")) t.replaceWith(when(t.getAttribute("datetime")));
}, 30000);

// ---------- words for states ----------

// tone: ok (done), attn (a person must act), bad (failed), wait (in progress), quiet (over).
export const depositStates = {
  credited: ["Credited", "ok"],
  held: ["Held", "attn"],
  quarantined: ["Quarantined", "attn"],
  unattributed: ["Unattributed", "attn"],
  reconciliation_required: ["Needs review", "attn"],
  credit_failed: ["Credit failed", "bad"],
  refunded: ["Refunded", "quiet"],
  detected: ["Checking", "wait"],
  attributed: ["Checking", "wait"],
  verification_pending: ["Checking", "wait"],
  verified: ["Crediting", "wait"],
  credit_pending: ["Crediting", "wait"],
};

export const intentStates = {
  open: ["Open", "wait"],
  partially_paid: ["Part paid", "attn"],
  paid: ["Paid", "ok"],
  expired: ["Expired", "quiet"],
};

export const deliveryStates = {
  pending: ["Waiting", "wait"],
  delivered: ["Delivered", "ok"],
  failed: ["Failed", "bad"],
};

export function status(table, key) {
  const [word, tone] = table[key] || [key, "quiet"];
  return h("span", { class: `st st-${tone}` }, word);
}

export const waitingStates = ["held", "quarantined", "unattributed", "credit_failed", "reconciliation_required"];

// The lifecycle's own names, for the timeline.
export function stateName(s) {
  return s === "" ? "seen on chain" : s.replaceAll("_", " ");
}

// ---------- small components ----------

export function copyButton(text, label = "Copy", extra = "") {
  const btn = h("button", { type: "button", class: `btn small ${extra}`.trim() }, icon("copy", 16), h("span", {}, label));
  btn.addEventListener("click", async () => {
    const span = btn.querySelector("span");
    try {
      await navigator.clipboard.writeText(text);
      span.textContent = "Copied";
    } catch {
      span.textContent = "Select and copy";
    }
    setTimeout(() => { span.textContent = label; }, 2000);
  });
  return btn;
}

export function command(text) {
  return h("div", { class: "cmd" }, h("pre", {}, h("code", {}, text)), copyButton(text));
}

export function errorBox(err, retry) {
  return h("div", { class: "error-box", role: "alert" },
    h("p", {}, err.message),
    retry ? h("button", { type: "button", class: "btn small", onclick: retry }, "Retry") : null);
}

// loading shows text only if the load takes longer than 200 ms, so fast loads do not
// flicker; the returned function cancels it.
export function loading(container, text) {
  const timer = setTimeout(() => mount(container, h("p", { class: "skeleton" }, text)), 200);
  return () => clearTimeout(timer);
}

export function assetCell(a) {
  return h("span", { class: "asset" }, h("span", { class: "code" }, a.code),
    a.issuer ? h("span", { class: "issuer", title: a.issuer }, short(a.issuer)) : null);
}

// The deposit address in groups of eight, so it can be read aloud and compared; the
// groups touch, so selecting the text copies it without spaces.
export function addressBlock(addr) {
  const groups = addr.match(/.{1,8}/g) || [addr];
  return h("p", { class: "address", id: "address" }, groups.map((g) => h("span", { class: "g" }, g)));
}

export function txLink(d) {
  return h("a", { href: d.tx_url, class: "mono nowrap", rel: "noopener", target: "_blank" }, short(d.tx_hash, 8, 4));
}

export function explorer(kind, id) {
  return `https://stellar.expert/explorer/${state.config.network}/${kind}/${id}`;
}

export function crumb(label, href) {
  return h("a", { class: "crumb", href }, icon("back", 16), label);
}

export function pageHead(title, ...rest) {
  return h("header", { class: "page-head" }, h("h1", {}, title), ...rest);
}

// facts builds a definition list from [term, value] pairs, skipping empty values.
export function facts(pairs) {
  return h("dl", { class: "facts" }, pairs.filter(([, v]) => v !== null && v !== undefined && v !== "").flatMap(([k, v]) =>
    [h("dt", {}, k), h("dd", {}, v)]));
}

// ---------- dialogs ----------

// openDialog shows a native dialog (focus moves in, Tab stays in, Escape closes; a
// bottom sheet on phones). It resolves when closed.
export function openDialog(title, body, { labelledby = "dlg-h", wide = false } = {}) {
  return new Promise((resolve) => {
    const dialog = h("dialog", { class: `sheet${wide ? " wide" : ""}`, "aria-labelledby": labelledby },
      h("div", { class: "sheet-head" },
        h("h2", { id: labelledby }, title),
        h("button", { type: "button", class: "btn small icon-only", "aria-label": "Close", onclick: () => dialog.close() }, icon("close", 18))),
      body);
    dialog.addEventListener("close", () => { dialog.remove(); resolve(dialog.returnValue); });
    document.body.append(dialog);
    dialog.showModal();
    dialog.close_ = (v) => dialog.close(v);
    body.dialog = dialog;
  });
}

// ---------- live events ----------

export const live = { source: null, handlers: new Set(), state: "connecting" };

export function connectLive(onReconnect) {
  if (!("EventSource" in window)) return;
  const es = new EventSource("/api/events");
  live.source = es;
  es.addEventListener("open", () => {
    const wasDown = live.state === "down";
    setLive("up");
    if (wasDown) onReconnect();
  });
  es.addEventListener("error", () => setLive("down"));
  es.addEventListener("deposit", (e) => {
    let d;
    try { d = JSON.parse(e.data); } catch { return; }
    for (const fn of live.handlers) fn(d);
  });
}

function setLive(s) {
  live.state = s;
  for (const el of document.querySelectorAll("[data-live]")) el.textContent = liveText();
}

function liveText() {
  return live.state === "up" ? "Updates live" : live.state === "down" ? "Reconnecting to live updates…" : "";
}

export function liveLabel() {
  const el = h("span", { class: "live", "data-live": true, "aria-live": "polite" });
  el.textContent = liveText();
  return el;
}

// onLive registers a handler for the current page; the router removes it on navigation.
export function onLive(gen, fn) {
  const wrapped = (d) => { if (gen === state.gen) fn(d); };
  live.handlers.add(wrapped);
  const prev = state.cleanup;
  state.cleanup = () => { live.handlers.delete(wrapped); if (prev) prev(); };
}

// every runs fn on an interval for the current page.
export function every(gen, ms, fn) {
  const id = setInterval(() => { if (gen === state.gen && !document.hidden) fn(); }, ms);
  const prev = state.cleanup;
  state.cleanup = () => { clearInterval(id); if (prev) prev(); };
}

// debounce collapses a burst of live events into one reload.
export function debounce(fn, ms = 250) {
  let t = null;
  return (...a) => { clearTimeout(t); t = setTimeout(() => fn(...a), ms); };
}

// ---------- routing helpers ----------

export function go(path, { replace = false } = {}) {
  if (replace) history.replaceState(null, "", path);
  else history.pushState(null, "", path);
  window.dispatchEvent(new Event("manivard:route"));
}

// rowNav makes the rows of a table keyboard-friendly: j and k move, Enter opens, and a
// click anywhere on the row opens it.
export function rowNav(table) {
  const rows = () => [...table.querySelectorAll("tbody tr[data-href]")];
  table.addEventListener("click", (e) => {
    if (e.target.closest("a, button, summary, details, input, select")) return;
    const tr = e.target.closest("tr[data-href]");
    if (tr) go(tr.dataset.href);
  });
  const onKey = (e) => {
    if (e.metaKey || e.ctrlKey || e.altKey || e.target.closest("input, select, textarea, dialog")) return;
    if (e.key !== "j" && e.key !== "k" && e.key !== "Enter") return;
    const list = rows();
    if (!list.length) return;
    const cur = list.findIndex((r) => r.classList.contains("cursor"));
    if (e.key === "Enter") {
      if (cur >= 0 && !document.activeElement.closest("a, button, summary")) go(list[cur].dataset.href);
      return;
    }
    const next = Math.min(list.length - 1, Math.max(0, cur + (e.key === "j" ? 1 : -1)));
    list.forEach((r) => r.classList.remove("cursor"));
    list[next].classList.add("cursor");
    list[next].scrollIntoView({ block: "nearest" });
  };
  document.addEventListener("keydown", onKey);
  const prev = state.cleanup;
  state.cleanup = () => { document.removeEventListener("keydown", onKey); if (prev) prev(); };
}
