// Payment intents: one W... address per payment.
import {
  state, h, mount, api, postJSON, short, when, absolute, status, intentStates, errorBox, loading, assetCell, command,
  copyButton, addressBlock, crumb, facts, liveLabel, onLive, every, debounce, rowNav, openDialog, go,
} from "./lib.js";
import { depositTable } from "./deposits.js";

function intentTable(list) {
  const body = h("tbody", {}, list.map((i) => h("tr", { "data-href": `/ops/intents/${i.id}` },
    h("td", { "data-label": "" }, h("a", { href: `/ops/intents/${i.id}`, class: "row-link" }, status(intentStates, i.status))),
    h("td", { "data-label": "For" }, i.customer_id, i.order_id ? h("span", { class: "sub" }, `Order ${i.order_id}`) : null),
    h("td", { "data-label": "Asset" }, assetCell(i.asset)),
    h("td", { class: "num" }, i.display),
    h("td", { class: "num hide-sm" }, i.received_display || "0"),
    h("td", { class: "nowrap muted", "data-label": "" }, when(i.created_at)))));
  const table = h("table", {},
    h("thead", {}, h("tr", {},
      h("th", { scope: "col" }, "State"), h("th", { scope: "col" }, "For"), h("th", { scope: "col" }, "Asset"),
      h("th", { scope: "col", class: "num" }, "Amount"), h("th", { scope: "col", class: "num hide-sm" }, "Received"),
      h("th", { scope: "col" }, "Created"))),
    body);
  rowNav(table);
  return h("div", { class: "table-wrap stack" }, table);
}

export async function intentsList(c) {
  const gen = c.gen;
  c.setNav("intents");
  c.setTitle("Payment intents");
  const body = h("div");
  const create = h("button", { type: "button", class: "btn primary" }, "New payment intent");
  create.addEventListener("click", () => newIntentDialog());
  mount(c.main,
    h("header", { class: "page-head" }, h("h1", {}, "Payment intents"), liveLabel(),
      h("div", { class: "actions" }, create),
      h("p", { class: "lede" }, "Each intent has its own W… address and an amount to match. A payment to it is attributed to the intent and checked by Umbra like any deposit.")),
    body);

  const load = async () => ((await api("/v1/payment-intents")) || {}).payment_intents || [];
  const stop = loading(body, "Loading payment intents…");
  let list;
  try {
    list = await load();
  } catch (err) {
    stop();
    if (gen === state.gen) mount(body, errorBox(err, () => intentsList(c)));
    return;
  }
  stop();
  if (gen !== state.gen) return;

  const render = () => mount(body, list.length ? intentTable(list)
    : h("p", { class: "empty" }, h("strong", {}, "No payment intents yet"),
      "Create one here, or from the Go SDK (see the README). Its W… address then accepts one payment."));
  render();
  const refresh = debounce(async () => {
    try { list = await load(); if (gen === state.gen) render(); } catch { /* keep what is shown */ }
  }, 300);
  onLive(gen, (d) => { if (d.intent_id) refresh(); });
}

async function newIntentDialog() {
  const config = state.config;
  const assets = config.allow;
  const customer = h("input", { type: "text", id: "ni-customer", autocomplete: "off", required: true });
  const order = h("input", { type: "text", id: "ni-order", autocomplete: "off" });
  const asset = h("select", { id: "ni-asset" }, assets.map((a) => h("option", { value: a.id }, a.issuer ? `${a.code} (${short(a.issuer)})` : a.code)));
  const amount = h("input", { type: "text", id: "ni-amount", inputmode: "decimal", autocomplete: "off", value: "1" });
  const err = h("div", { "aria-live": "polite" });
  const submit = h("button", { type: "submit", class: "btn primary" }, "Create intent");
  const form = h("form", { novalidate: true },
    h("div", { class: "field" }, h("label", { for: "ni-customer" }, "Customer"), customer),
    h("div", { class: "field" }, h("label", { for: "ni-order" }, "Order ", h("span", { class: "hint" }, "(optional)")), order),
    h("div", { class: "field" }, h("label", { for: "ni-asset" }, "Asset"), asset),
    h("div", { class: "field" }, h("label", { for: "ni-amount" }, "Amount"), amount),
    err,
    h("div", { class: "actions end" }, submit));
  form.addEventListener("submit", async (e) => {
    e.preventDefault();
    if (!customer.value.trim()) {
      mount(err, h("p", { class: "field-error", role: "alert" }, "Enter a customer id, such as shop-demo."));
      customer.focus();
      return;
    }
    if (!/^\d+(\.\d{1,7})?$/.test(amount.value.trim()) || Number(amount.value) <= 0) {
      mount(err, h("p", { class: "field-error", role: "alert" }, "Enter an amount such as 2.5, with at most 7 decimals."));
      amount.focus();
      return;
    }
    submit.disabled = true;
    try {
      const body = { customer_id: customer.value.trim(), asset: asset.value, amount: amount.value.trim() };
      if (order.value.trim()) body.order_id = order.value.trim();
      const made = await postJSON("/v1/payment-intents", body);
      form.dialog.close();
      go(`/ops/intents/${made.id}`);
    } catch (e2) {
      mount(err, h("p", { class: "field-error", role: "alert" }, e2.message));
      submit.disabled = false;
    }
  });
  await openDialog("New payment intent", form, { labelledby: "ni-h" });
}

export async function intentDetail(c, id) {
  const gen = c.gen;
  c.setNav("intents");
  c.setTitle(`Intent ${short(id, 8, 4)}`);
  const body = h("div");
  mount(c.main, crumb("Payment intents", "/ops/intents"), body);

  const load = () => api(`/v1/payment-intents/${encodeURIComponent(id)}`);
  const stop = loading(body, "Loading the payment intent…");
  let it;
  try {
    it = await load();
  } catch (err) {
    stop();
    if (gen !== state.gen) return;
    if (err.status === 404) {
      mount(body, h("p", { class: "empty" }, h("strong", {}, `There is no payment intent ${id}`),
        "See the ", h("a", { href: "/ops/intents" }, "list of intents"), "."));
    } else {
      mount(body, errorBox(err, () => intentDetail(c, id)));
    }
    return;
  }
  stop();
  if (gen !== state.gen) return;

  const render = (it) => {
    const cfg = state.config;
    const asset = cfg.allow.find((a) => a.id === it.asset.id);
    const deposits = it.deposits || [];
    const cmd = asset && asset.sac
      ? `stellar contract invoke --network testnet --source YOUR_KEY --id ${asset.sac} -- \\\n  transfer --from YOUR_KEY --to ${it.address} --amount ${stroops(it.amount)}`
      : null;
    mount(body,
      h("header", { class: "page-head" },
        h("h1", {}, `${it.display} ${it.asset.code}`), status(intentStates, it.status), liveLabel()),
      h("div", { class: "cols" },
        h("section", { class: "section", "aria-labelledby": "ia-h" },
          h("h2", { id: "ia-h" }, "Payment address"),
          h("div", { class: "card address-card" },
            h("div", {}, addressBlock(it.address), h("div", { class: "toolbar" }, copyButton(it.address, "Copy address"))),
            h("img", { class: "qr", src: `/api/qr?data=${encodeURIComponent(it.address)}`, width: 168, height: 168,
              alt: `QR code of the payment address ${it.address}` }))),
        h("section", { class: "section", "aria-labelledby": "id-h" },
          h("h2", { id: "id-h" }, "Intent"),
          facts([
            ["Id", h("span", { class: "mono" }, it.id)],
            ["Customer", it.customer_id],
            ["Order", it.order_id],
            ["Asset", assetCell(it.asset)],
            ["Amount", `${it.display} ${it.asset.code}`],
            ["Received", `${it.received_display || "0"} ${it.asset.code}`],
            ["Created", absolute(it.created_at)],
            ["Expires", h("span", {}, absolute(it.expires_at), it.status === "open" || it.status === "partially_paid" ? h("span", { class: "muted countdown", "data-expires": it.expires_at }) : null)],
            ["Paid", it.paid_at ? absolute(it.paid_at) : null],
          ]))),
      h("section", { class: "section", "aria-labelledby": "idep-h" },
        h("h2", { id: "idep-h" }, "Payments to this intent"),
        deposits.length ? depositTable(deposits, { showFor: false })
          : h("p", { class: "empty" }, h("strong", {}, "No payment yet"),
            it.status === "expired" ? "This intent expired before anything arrived. A late payment still shows here, marked late."
              : "A payment to the address above appears here a few seconds after its ledger closes.")),
      cmd ? h("details", {}, h("summary", {}, "Pay it with the Stellar CLI"), command(cmd)) : null);
  };
  render(it);
  every(gen, 1000, tickCountdown);
  tickCountdown();

  const refresh = debounce(async () => {
    try { const fresh = await load(); if (gen === state.gen) render(fresh); } catch { /* keep what is shown */ }
  }, 300);
  onLive(gen, (d) => { if (d.intent_id === id) refresh(); });
}

// stroops turns a decimal amount such as "2.5" into 7-decimal stroops for the CLI.
function stroops(amount) {
  if (/^\d+$/.test(amount)) return amount; // the API already answers in stroops
  const [whole, frac = ""] = amount.split(".");
  return `${whole}${frac.padEnd(7, "0")}`.replace(/^0+(?=\d)/, "");
}

// tickCountdown shows how long an open intent has left, so an operator sees at a glance
// whether a payment is still on time.
function tickCountdown() {
  for (const el of document.querySelectorAll("[data-expires]")) {
    const left = Math.round((new Date(el.dataset.expires) - Date.now()) / 1000);
    if (left <= 0) { el.textContent = " (expired)"; continue; }
    const m = Math.floor(left / 60), s = left % 60;
    el.textContent = ` (${m} min ${String(s).padStart(2, "0")} s left)`;
  }
}
