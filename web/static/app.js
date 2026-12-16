// Manivard console and demo top-up pages. Plain JavaScript modules, no build step.
// Each screen lives in its own file; this one builds the shell and routes between them.
import { state, h, mount, icon, api, short, errorBox, connectLive, go } from "./js/lib.js";
import { home, account } from "./js/topup.js";
import { depositsList, depositDetail } from "./js/deposits.js";
import { intentsList, intentDetail } from "./js/intents.js";
import { webhooksPage } from "./js/webhooks.js";

const main = document.getElementById("main");

const items = [
  { key: "deposits", label: "Deposits", short: "Deposits", href: "/ops", glyph: "deposits", group: "Console" },
  { key: "intents", label: "Payment intents", short: "Intents", href: "/ops/intents", glyph: "intents", group: "Console" },
  { key: "webhooks", label: "Webhooks", short: "Webhooks", href: "/ops/webhooks", glyph: "webhooks", group: "Console" },
  { key: "topup", label: "Top-up account", short: "Top up", href: "/", glyph: "topup", group: "Demo" },
];

function buildNav() {
  const nav = document.getElementById("nav");
  let group = null;
  for (const it of items) {
    if (it.group !== group) { group = it.group; nav.append(h("h2", {}, group)); }
    nav.append(h("a", { href: it.href, "data-nav": it.key }, icon(it.glyph, 18), it.label));
  }
  const tabs = document.getElementById("tabs");
  for (const it of items) tabs.append(h("a", { href: it.href, "data-nav": it.key }, icon(it.glyph, 22), it.short));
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

function route() {
  if (state.cleanup) { state.cleanup(); state.cleanup = null; }
  state.gen++;
  const c = ctx();
  const path = location.pathname.replace(/\/+$/, "") || "/";
  let m;
  if (path === "/ops") return depositsList(c);
  if ((m = path.match(/^\/ops\/deposits\/(\d+)$/))) return depositDetail(c, m[1]);
  if (path === "/ops/intents") return intentsList(c);
  if ((m = path.match(/^\/ops\/intents\/([^/]+)$/))) return intentDetail(c, decodeURIComponent(m[1]));
  if (path === "/ops/webhooks") return webhooksPage(c);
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

const known = /^\/(?:|ops(?:\/(?:deposits\/\d+|intents(?:\/[^/]+)?|webhooks))?|u\/[^/]+)$/;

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

(async function start() {
  buildNav();
  try {
    state.config = await api("/api/config");
  } catch (err) {
    mount(main, errorBox(err, () => location.reload()));
    return;
  }
  const c = state.config;
  document.getElementById("network").textContent = `Stellar ${c.network}`;
  mount(document.getElementById("side-foot"),
    h("p", {}, `Stellar ${c.network}. No real money.`),
    h("p", {}, "Contract ", h("a", { href: c.contract_url, class: "mono", rel: "noopener", target: "_blank" }, short(c.contract, 6, 4))));
  connectLive(route);
  route();
})();
