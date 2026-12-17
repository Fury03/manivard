// Treasury: where the contract's funds sit in the journal, and recording a sweep.
import { state, h, mount, api, go, short, errorBox, loading, assetCell, command, onLive, every, debounce, liveLabel } from "./lib.js";

// 7 decimals, trailing zeros trimmed: "20000000" is "2".
function units(stroops) {
  const n = BigInt(stroops), neg = n < 0n, a = neg ? -n : n;
  const whole = (a / 10000000n).toString(), frac = (a % 10000000n).toString().padStart(7, "0").replace(/0+$/, "");
  return `${neg ? "-" : ""}${whole}${frac ? "." + frac : ""}`;
}
const toStroops = (s) => {
  const m = /^(\d+)(?:\.(\d{1,7}))?$/.exec(s.trim());
  return m ? (BigInt(m[1]) * 10000000n + BigInt((m[2] || "").padEnd(7, "0"))).toString() : null;
};

function sweepPanel(a) {
  const operator = h("input", { type: "text", id: `sw-op-${a.asset.code}`, autocomplete: "off", value: localStorage.getItem("manivard.operator") || "" });
  const amount = h("input", { type: "text", inputmode: "decimal", id: `sw-amt-${a.asset.code}`, autocomplete: "off", value: units(a.sweepable) });
  const tx = h("input", { type: "text", id: `sw-tx-${a.asset.code}`, autocomplete: "off", spellcheck: "false", placeholder: "64-character transaction hash" });
  const token = h("input", { type: "password", id: `sw-token-${a.asset.code}`, autocomplete: "off", value: sessionStorage.getItem("manivard.token") || "" });
  const err = h("div", { "aria-live": "polite" });
  const submit = h("button", { type: "submit", class: "btn primary" }, "Record the sweep");
  const field = (label, input) => h("div", {}, h("label", { for: input.id }, label), input);
  const form = h("form", { class: "inline", novalidate: true },
    field("Your name", operator), field("Amount swept", amount), h("div", { style: "flex-basis:320px" }, field("Sweep transaction", tx)),
    field("Operator token (optional)", token), submit);
  const fail = (el, msg) => { mount(err, h("p", { class: "field-error", role: "alert" }, msg)); el.focus(); };
  form.addEventListener("submit", async (e) => {
    e.preventDefault();
    const stroops = toStroops(amount.value);
    if (!operator.value.trim()) return fail(operator, "Enter your name, so the history shows who swept.");
    if (!stroops || stroops === "0") return fail(amount, "Enter the amount the sweep moved, such as 2 or 0.5.");
    if (BigInt(stroops) > BigInt(a.sweepable)) return fail(amount, `A sweep can take at most ${units(a.sweepable)} ${a.asset.code}: the rest is held, quarantined or unattributed.`);
    if (!/^[0-9a-fA-F]{64}$/.test(tx.value.trim())) return fail(tx, "Paste the 64-character hash of the transaction that ran the sweep.");
    submit.disabled = true;
    const t = token.value.trim();
    if (t) sessionStorage.setItem("manivard.token", t);
    try {
      await api("/v1/treasury/sweeps", { method: "POST", headers: { "Content-Type": "application/json", ...(t ? { Authorization: `Bearer ${t}` } : {}) },
        body: JSON.stringify({ operator: operator.value.trim(), asset: a.asset.id, amount: stroops, sweep_tx: tx.value.trim() }) });
      localStorage.setItem("manivard.operator", operator.value.trim());
      go(location.pathname, { replace: true });
    } catch (e2) {
      mount(err, h("p", { class: "field-error", role: "alert" }, e2.message));
      submit.disabled = false;
    }
  });
  const cmd = `stellar contract invoke --network ${state.config.network} --source ADMIN_KEY --id ${state.config.contract} -- \\\n` +
    `  sweep --assets '["${a.asset.sac}"]' --treasury TREASURY_ADDRESS`;
  return h("section", { class: "section", "aria-labelledby": `sw-h-${a.asset.code}` },
    h("h2", { id: `sw-h-${a.asset.code}` }, `Sweep ${a.asset.code}`),
    h("ol", { class: "plain" },
      h("li", {}, "Run the contract's sweep with the admin key. Manivard does not hold that key, and the contract refuses an asset its safety gate flags."),
      h("li", {}, "Record the transaction here. Manivard checks it on chain before writing the journal entry.")),
    command(cmd), form, err);
}

export async function treasuryPage(c) {
  const gen = c.gen;
  c.setNav("treasury");
  c.setTitle("Treasury");
  const body = h("div");
  mount(c.main,
    h("header", { class: "page-head" }, h("h1", {}, "Treasury"), liveLabel(),
      h("p", { class: "lede" }, "What the deposit contract holds, whose it is in the journal, and what has been swept to the treasury. Customers are still owed what they paid after a sweep.")),
    body);
  const load = async () => (await api("/v1/treasury")) || { assets: [] };
  const render = (data) => {
    const list = data.assets;
    if (!list.length) {
      mount(body, h("p", { class: "empty" }, h("strong", {}, "Nothing in the contract"), "Funds appear here once a deposit is credited, held or quarantined."));
      return;
    }
    mount(body,
      h("div", { class: "table-wrap stack", tabindex: "0", role: "region", "aria-label": "Balances by asset" }, h("table", { class: "treasury" },
        h("thead", {}, h("tr", {}, ["Asset", "In the contract", "Owed to customers", "Held or quarantined", "Swept to treasury", "Can be swept"].map((t) =>
          h("th", { scope: "col" }, t)))),
        h("tbody", {}, list.map((a) => h("tr", {},
          h("td", { "data-label": "Asset" }, assetCell(a.asset)),
          h("td", { "data-label": "In the contract" }, units(a.custody)),
          h("td", { "data-label": "Owed to customers" }, units(a.customers)),
          h("td", { "data-label": "Held or quarantined" }, units((BigInt(a.held) + BigInt(a.quarantine) + BigInt(a.unattributed)).toString())),
          h("td", { "data-label": "Swept to treasury" }, units(a.treasury)),
          h("td", { "data-label": "Can be swept" }, units(a.sweepable))))))),
      ...list.filter((a) => BigInt(a.sweepable) > 0n && a.asset.sac).map(sweepPanel));
  };
  const stop = loading(body, "Loading balances…");
  let data;
  try {
    data = await load();
  } catch (err) {
    stop();
    if (gen === state.gen) mount(body, errorBox(err, () => treasuryPage(c)));
    return;
  }
  stop();
  if (gen !== state.gen) return;
  render(data);
  // Refreshing under a half-filled form would clear it, so only refresh when nothing is being typed.
  const refresh = debounce(async () => {
    if (body.contains(document.activeElement) && document.activeElement.tagName === "INPUT") return;
    try { const d = await load(); if (gen === state.gen) render(d); } catch { /* keep what is shown */ }
  }, 300);
  every(gen, 15000, refresh);
  onLive(gen, refresh);
}
