// Manivard console and demo top-up pages. Plain JavaScript modules, no build step.
// Each screen lives in its own file; this one builds the shell and routes between them.
import { state, h, mount, icon, api, short, errorBox, connectLive, go, live, openDialog, depositStates } from "./js/lib.js";
import { home, account } from "./js/topup.js";
import { depositsList, depositDetail } from "./js/deposits.js";
import { intentsList, intentDetail } from "./js/intents.js";
import { webhooksPage } from "./js/webhooks.js";
import { reconciliationPage } from "./js/reconciliation.js";
import { treasuryPage } from "./js/treasury.js";
import { intelligencePage } from "./js/intelligence.js";
import { developersPage } from "./js/developers.js";
import { themeSwitch } from "./js/theme.js";

const main = document.getElementById("main");

const items = [
  { key: "deposits", label: "Deposits", short: "Deposits", href: "/ops", glyph: "deposits", group: "Console" },
  { key: "intents", label: "Payment intents", short: "Intents", href: "/ops/intents", glyph: "intents", group: "Console" },
  { key: "webhooks", label: "Webhooks", short: "Hooks", href: "/ops/webhooks", glyph: "webhooks", group: "Console" },
  { key: "reconciliation", label: "Reconciliation", short: "Recon", href: "/ops/reconciliation", glyph: "reconcile", group: "Console" },
  { key: "treasury", label: "Treasury", short: "Treasury", href: "/ops/treasury", glyph: "treasury", group: "Console" },
  { key: "intelligence", label: "Intelligence", short: "Insight", href: "/ops/intelligence", glyph: "intelligence", group: "Console" },
  { key: "developers", label: "Developers", short: "Dev", href: "/ops/developers", glyph: "developers", group: "Console", desk: true },
  { key: "topup", label: "Top-up account", short: "Top up", href: "/", glyph: "topup", group: "Demo" },
];

function buildNav() {
  const nav = document.getElementById("nav");
  let group = null;
  for (const it of items) {
    if (it.group !== group) { group = it.group; nav.append(h("h2", {}, group)); }
    nav.append(h("a", { href: it.href, "data-nav": it.key, title: it.label }, icon(it.glyph, 18), h("span", { class: "lbl" }, it.label)));
  }
  buildCollapse();
  const tabs = document.getElementById("tabs");
  for (const it of items) if (!it.desk) tabs.append(h("a", { href: it.href, "data-nav": it.key }, icon(it.glyph, 22), it.short));
}

function buildCollapse() {
  const root = document.documentElement;
  const btn = h("button", { type: "button", class: "collapse", "aria-controls": "nav" }, icon("panel", 20));
  const sync = () => {
    const c = root.dataset.side === "collapsed";
    btn.setAttribute("aria-expanded", String(!c));
    btn.setAttribute("aria-label", c ? "Expand sidebar" : "Collapse sidebar");
    btn.title = c ? "Expand sidebar" : "Collapse sidebar";
  };
  btn.addEventListener("click", () => {
    const c = root.dataset.side !== "collapsed";
    if (c) root.dataset.side = "collapsed"; else delete root.dataset.side;
    try { localStorage.setItem("manivard.side", c ? "collapsed" : "open"); } catch (e) { /* storage blocked */ }
    sync();
  });
  sync();
  document.getElementById("side-head").append(btn);
}

function setNav(key) {
  for (const a of document.querySelectorAll("[data-nav]")) {
    if (a.dataset.nav === key) a.setAttribute("aria-current", "page");
    else a.removeAttribute("aria-current");
  }
}

function setTitle(t) {
  document.title = t ? `${t} · Manivard` : "Manivard";
}

const ctx = () => ({ main, gen: state.gen, setNav, setTitle });

const wide = window.matchMedia("(min-width: 1100px)");

function route() {
  if (state.cleanup) { state.cleanup(); state.cleanup = null; }
  state.gen++;
  const c = ctx();
  const path = location.pathname.replace(/\/+$/, "") || "/";
  let m;
  if (path === "/ops") return depositsList(c);
  if ((m = path.match(/^\/ops\/deposits\/(\d+)$/))) {
    // Wide screens keep the list and open the deposit beside it; narrow ones get the page.
    return wide.matches && !location.hash.includes("page") ? depositsList(c, m[1]) : depositDetail(c, m[1]);
  }
  if (path === "/ops/intents") return intentsList(c);
  if ((m = path.match(/^\/ops\/intents\/([^/]+)$/))) return intentDetail(c, decodeURIComponent(m[1]));
  if (path === "/ops/webhooks") return webhooksPage(c);
  if (path === "/ops/reconciliation") return reconciliationPage(c);
  if (path === "/ops/treasury") return treasuryPage(c);
  if (path === "/ops/intelligence") return intelligencePage(c);
  if (path === "/ops/developers") return developersPage(c);
  if ((m = path.match(/^\/u\/([^/]+)$/))) return account(c, decodeURIComponent(m[1]));
  if (path === "/") return home(c);
  return notFound(c);
}

function notFound(c) {
  c.setNav("");
  c.setTitle("Not found");
  mount(c.main,
    h("header", { class: "page-head" }, h("h1", {}, "That page does not exist")),
    h("p", { class: "empty" }, h("strong", {}, location.pathname),
      "Check the address, or go to ", h("a", { href: "/ops" }, "Deposits"), "."));
}

const known = /^\/(?:|ops(?:\/(?:deposits\/\d+|intents(?:\/[^/]+)?|webhooks|reconciliation|treasury|intelligence|developers))?|u\/[^/]+)$/;

document.addEventListener("click", (e) => {
  const a = e.target.closest("a");
  if (!a || a.target || a.origin !== location.origin || e.metaKey || e.ctrlKey || e.shiftKey || e.button !== 0) return;
  if (!known.test(a.pathname.replace(/(.)\/+$/, "$1"))) return;
  e.preventDefault();
  if (a.pathname + a.search === location.pathname + location.search) return;
  go(a.pathname + a.search);
});

window.addEventListener("popstate", route);
window.addEventListener("manivard:route", () => { route(); main.focus({ preventScroll: true }); window.scrollTo(0, 0); });

// ---------- toasts: a deposit's state changes anywhere in the app ----------

const toasts = h("div", { class: "toasts", "aria-live": "polite", role: "status" });
document.body.append(toasts);
const lastState = new Map();

live.handlers.add((d) => {
  const prev = lastState.get(d.id);
  lastState.set(d.id, d.state);
  if (prev === d.state) return;
  const [word] = depositStates[d.state] || [d.state];
  if (["Checking", "Crediting"].includes(word)) return; // only outcomes are worth an interruption
  const toast = h("div", { class: "toast" },
    h("p", {}, `${d.display} ${d.asset.code}: ${word.toLowerCase()}. `, h("a", { href: `/ops/deposits/${d.id}` }, "Open")),
    h("button", { type: "button", class: "btn small icon-only", "aria-label": "Dismiss", onclick: () => toast.remove() }, icon("close", 16)));
  toasts.append(toast);
  setTimeout(() => toast.remove(), 8000);
  while (toasts.children.length > 3) toasts.firstChild.remove();
});

// ---------- keyboard: / search, g then d, i, w, t to move, ? for the list ----------

let gPending = false;
document.addEventListener("keydown", (e) => {
  if (e.metaKey || e.ctrlKey || e.altKey || e.target.closest("input, select, textarea, dialog, [contenteditable]")) return;
  if (gPending) {
    gPending = false;
    const to = { d: "/ops", i: "/ops/intents", w: "/ops/webhooks", r: "/ops/reconciliation", s: "/ops/treasury", n: "/ops/intelligence", t: "/" }[e.key];
    if (to) { e.preventDefault(); go(to); }
    return;
  }
  if (e.key === "g") { gPending = true; setTimeout(() => { gPending = false; }, 1200); return; }
  if (e.key === "/") {
    const s = document.getElementById("search");
    if (s) { e.preventDefault(); s.focus(); s.select(); }
  } else if (e.key === "?") {
    openDialog("Keyboard shortcuts", h("dl", { class: "shortcuts" },
      h("dt", {}, h("kbd", {}, "/")), h("dd", {}, "Search deposits"),
      h("dt", {}, h("kbd", {}, "j"), " ", h("kbd", {}, "k")), h("dd", {}, "Move down and up a list"),
      h("dt", {}, h("kbd", {}, "Enter")), h("dd", {}, "Open the highlighted row"),
      h("dt", {}, h("kbd", {}, "g"), " ", h("kbd", {}, "d")), h("dd", {}, "Go to Deposits"),
      h("dt", {}, h("kbd", {}, "g"), " ", h("kbd", {}, "i")), h("dd", {}, "Go to Payment intents"),
      h("dt", {}, h("kbd", {}, "g"), " ", h("kbd", {}, "w")), h("dd", {}, "Go to Webhooks"),
      h("dt", {}, h("kbd", {}, "g"), " ", h("kbd", {}, "r")), h("dd", {}, "Go to Reconciliation"),
      h("dt", {}, h("kbd", {}, "g"), " ", h("kbd", {}, "s")), h("dd", {}, "Go to Treasury"),
      h("dt", {}, h("kbd", {}, "g"), " ", h("kbd", {}, "n")), h("dd", {}, "Go to Intelligence"),
      h("dt", {}, h("kbd", {}, "g"), " ", h("kbd", {}, "t")), h("dd", {}, "Go to Top-up account")), { labelledby: "kb-h" });
  }
});

(async function start() {
  buildNav();
  try {
    state.config = await api("/api/config");
  } catch (err) {
    mount(main, errorBox(err, () => location.reload()));
    return;
  }
  const c = state.config;
  mount(document.getElementById("network"), h("span", { class: "pre" }, "Stellar "), c.network);
  mount(document.getElementById("side-foot"),
    h("p", {}, `Stellar ${c.network}. No real money.`),
    h("p", {}, "Contract ", h("a", { href: c.contract_url, class: "mono", rel: "noopener", target: "_blank" }, short(c.contract, 6, 4))),
    themeSwitch());
  mount(document.getElementById("theme-top"), themeSwitch());
  connectLive(route);
  route();
})();
