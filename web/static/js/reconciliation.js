// Reconciliation: mismatches between what was recorded and what should follow from it.
import {
  state, h, mount, api, postJSON, when, absolute, errorBox, loading, liveLabel, every, debounce, onLive,
} from "./lib.js";

const typeWords = {
  verified_not_credited: ["Cleared but not credited", "Umbra cleared the deposit and the credit did not complete. The reconciler credits it again through the lifecycle."],
  chain_balance_mismatch: ["Contract balance differs from the journal", "What the deposit contract holds on chain is not what the journal says it should. Nothing is changed automatically: find the transfer or sweep the journal does not know about."],
  credited_not_delivered: ["Credited but not delivered", "The credit stands, but a subscriber did not get the deposit.credited event. The reconciler retries the delivery with the same event id."],
  late_intent_payment: ["Late payment", "A payment reached an intent after it expired. It was credited to the customer; a person decides what to do about the order."],
  webhook_delivery_failed: ["Webhook gave up", "A delivery used all its attempts. Retry it from Webhooks once the endpoint is back."],
};

const filters = [["open", "Open"], ["closed", "Closed"], ["", "All"]];

export async function reconciliationPage(c) {
  const gen = c.gen;
  c.setNav("reconciliation");
  c.setTitle("Reconciliation");
  const f = new URLSearchParams(location.search).get("status") ?? "open";
  const body = h("div");
  const result = h("p", { class: "notice", "aria-live": "polite" });
  const run = h("button", { type: "button", class: "btn primary" }, "Run a pass now");
  mount(c.main,
    h("header", { class: "page-head" }, h("h1", {}, "Reconciliation"), liveLabel(),
      h("div", { class: "actions" }, run),
      h("p", { class: "lede" }, "Manivard checks each credit and each event against what should follow from it, every 30 seconds. A mismatch becomes a task; a safe re-drive fixes what it can and closes the task.")),
    result, body);

  const load = async () => (await api(`/v1/reconciliation-tasks${f ? `?status=${f}` : ""}`)) || {};
  const stop = loading(body, "Loading tasks…");
  let list, meta;
  try {
    meta = await load();
    list = meta.tasks || [];
  } catch (err) {
    stop();
    if (gen === state.gen) mount(body, errorBox(err, () => reconciliationPage(c)));
    return;
  }
  stop();
  if (gen !== state.gen) return;

  const filterBar = h("ul", { class: "filters", "aria-label": "Show" }, filters.map(([v, label]) =>
    h("li", {}, h("a", { href: v ? `/ops/reconciliation?status=${v}` : "/ops/reconciliation?status=", "aria-current": v === f ? "true" : null }, label))));

  const render = () => {
    if (!list.length) {
      mount(body, filterBar, h("p", { class: "empty" }, h("strong", {}, f === "open" ? "Nothing to reconcile" : "No tasks here"),
        f === "open" ? "Every credit has its event delivered and every cleared deposit is credited." : "Closed tasks appear here with how they were settled."));
      return;
    }
    const more = meta.truncated ? h("p", { class: "sub" }, `Showing the newest ${list.length} of ${meta.total} tasks. Filter by Open to see what needs attention.`) : null;
    mount(body, filterBar, more, h("div", { class: "table-wrap stack", tabindex: "0", role: "region", "aria-label": "Reconciliation tasks" }, h("table", {},
      h("thead", {}, h("tr", {}, h("th", { scope: "col" }, "State"), h("th", { scope: "col" }, "Task"), h("th", { scope: "col" }, "What was found"),
        h("th", { scope: "col" }, "Opened"), h("th", { scope: "col" }, "Deposit"))),
      h("tbody", {}, list.map((t) => {
        const [word, about] = typeWords[t.type] || [t.type.replaceAll("_", " "), ""];
        return h("tr", {},
          h("td", { "data-label": "State" }, h("span", { class: `st ${t.status === "open" ? "st-attn" : "st-quiet"}` }, t.status === "open" ? "Open" : "Closed")),
          h("td", { "data-label": "Task" }, h("strong", {}, word), about ? h("span", { class: "sub" }, about) : null),
          h("td", { class: "why", "data-label": "" }, h("span", {}, t.detail), t.resolution ? h("span", { class: "sub" }, `Settled: ${t.resolution}`) : null),
          h("td", { class: "nowrap muted", "data-label": "Opened" }, when(t.created_at)),
          h("td", { "data-label": "Deposit" }, t.deposit_id ? h("a", { href: `/ops/deposits/${t.deposit_id}` }, `#${t.deposit_id}`) : null));
      })))));
  };
  render();

  const refresh = debounce(async () => { try { list = await load(); if (gen === state.gen) render(); } catch { /* keep what is shown */ } }, 300);
  run.addEventListener("click", async () => {
    run.disabled = true;
    try {
      const rep = await postJSON("/v1/reconciliation/run");
      mount(result, `Checked ${rep.checked_deposits} deposits at ${absolute(rep.at)}: opened ${rep.opened}, re-driven ${rep.redriven}, closed ${rep.closed}. ${rep.open} open now.`);
      await refresh();
    } catch (err) {
      mount(result, h("span", { class: "field-error", role: "alert" }, err.message));
    } finally {
      run.disabled = false;
    }
  });
  every(gen, 10000, refresh);
  onLive(gen, refresh);
}
