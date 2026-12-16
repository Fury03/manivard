// Webhooks: where events are sent, and every delivery with its attempts.
import {
  state, h, mount, api, postJSON, short, when, absolute, status, deliveryStates, errorBox, loading, copyButton,
  liveLabel, every, openDialog,
} from "./lib.js";

const eventTypes = [
  "deposit.detected", "deposit.attributed", "deposit.verified", "deposit.held", "deposit.quarantined",
  "deposit.credited", "deposit.refunded", "deposit.reconciliation_required",
  "payment_intent.paid", "payment_intent.expired", "treasury.swept", "webhook.delivery_failed",
];

export async function webhooksPage(c) {
  const gen = c.gen;
  c.setNav("webhooks");
  c.setTitle("Webhooks");
  const subs = h("div");
  const deliveries = h("div");
  const add = h("button", { type: "button", class: "btn primary" }, "Add endpoint");
  mount(c.main,
    h("header", { class: "page-head" }, h("h1", {}, "Webhooks"), liveLabel(),
      h("div", { class: "actions" }, add),
      h("p", { class: "lede" }, "Manivard posts a signed event to each endpoint when a deposit or intent changes. A failed delivery is retried with growing delays and never reverses a credit.")),
    h("section", { class: "section", "aria-labelledby": "ep-h" }, h("h2", { id: "ep-h" }, "Endpoints"), subs),
    h("section", { class: "section", "aria-labelledby": "dl-h" }, h("h2", { id: "dl-h" }, "Deliveries"), deliveries));

  const loadSubs = async () => ((await api("/v1/webhook-subscriptions")) || {}).subscriptions || [];
  const loadDeliveries = async () => ((await api("/v1/webhook-deliveries")) || {}).deliveries || [];

  let subList = [];
  let delList = [];

  function renderSubs() {
    if (!subList.length) {
      mount(subs, h("p", { class: "empty" }, h("strong", {}, "No endpoints yet"),
        "Add the URL that should receive events. Its signing secret is shown once."));
      return;
    }
    mount(subs, h("div", { class: "table-wrap stack" }, h("table", {},
      h("thead", {}, h("tr", {}, h("th", { scope: "col" }, "URL"), h("th", { scope: "col" }, "Events"), h("th", { scope: "col" }, "Added"))),
      h("tbody", {}, subList.map((s) => h("tr", {},
        h("td", { class: "mono", "data-label": "" }, s.url, s.disabled ? h("span", { class: "sub" }, "Disabled") : null),
        h("td", { class: "why", "data-label": "Events" }, h("span", {}, s.event_types.length ? s.event_types.join(", ") : "All events")),
        h("td", { class: "nowrap muted", "data-label": "" }, when(s.created_at))))))));
  }

  function renderDeliveries() {
    if (!delList.length) {
      mount(deliveries, h("p", { class: "empty" }, h("strong", {}, "No deliveries yet"),
        "A delivery is recorded for each event and endpoint, the moment the event is committed."));
      return;
    }
    mount(deliveries, h("div", { class: "table-wrap stack" }, h("table", {},
      h("thead", {}, h("tr", {},
        h("th", { scope: "col" }, "State"), h("th", { scope: "col" }, "Event"), h("th", { scope: "col", class: "num" }, "Attempts"),
        h("th", { scope: "col" }, "Last error"), h("th", { scope: "col" }, "Next try"), h("th", { scope: "col" }, h("span", { class: "visually-hidden" }, "Actions")))),
      h("tbody", {}, delList.map(deliveryRow)))));
  }

  function deliveryRow(d) {
    const actions = h("div", { class: "toolbar" },
      h("button", { type: "button", class: "btn small", onclick: () => attemptsDialog(d) }, "Attempts"),
      d.status === "failed" ? h("button", { type: "button", class: "btn small", onclick: (e) => retry(d, e.currentTarget) }, "Retry") : null);
    return h("tr", {},
      h("td", { "data-label": "State" }, status(deliveryStates, d.status)),
      h("td", { class: "mono", "data-label": "Event" }, d.event_type),
      h("td", { class: "num" }, d.attempts),
      h("td", { class: "why", "data-label": "" }, d.last_error ? h("span", {}, d.last_error) : null),
      h("td", { class: "nowrap muted", "data-label": "" }, d.next_attempt_at ? when(d.next_attempt_at) : null),
      h("td", { "data-label": "" }, actions));
  }

  async function retry(d, btn) {
    btn.disabled = true;
    try {
      await postJSON(`/v1/webhook-deliveries/${d.id}/retry`);
      await reloadDeliveries();
    } catch (err) {
      btn.disabled = false;
      btn.replaceWith(h("span", { class: "field-error", role: "alert" }, err.message));
    }
  }

  async function reloadDeliveries() {
    try { delList = await loadDeliveries(); if (gen === state.gen) renderDeliveries(); } catch { /* keep what is shown */ }
  }

  const stop = loading(deliveries, "Loading deliveries…");
  try {
    [subList, delList] = await Promise.all([loadSubs(), loadDeliveries()]);
  } catch (err) {
    stop();
    if (gen === state.gen) mount(subs, errorBox(err, () => webhooksPage(c)));
    return;
  }
  stop();
  if (gen !== state.gen) return;
  renderSubs();
  renderDeliveries();

  add.addEventListener("click", async () => {
    await addDialog();
    try { subList = await loadSubs(); if (gen === state.gen) renderSubs(); } catch { /* shown on next load */ }
  });
  every(gen, 5000, reloadDeliveries);
}

async function attemptsDialog(d) {
  const body = h("div", {}, h("p", { class: "skeleton" }, "Loading attempts…"));
  const shown = openDialog(`Delivery ${d.id}`, body, { labelledby: "att-h", wide: true });
  try {
    const full = await api(`/v1/webhook-deliveries/${d.id}`);
    const log = full.attempt_log || [];
    mount(body,
      h("p", { class: "notice" }, "Event ", h("span", { class: "mono" }, d.event_id), `, ${d.event_type}.`),
      log.length ? h("div", { class: "table-wrap" }, h("table", {},
        h("thead", {}, h("tr", {}, h("th", { scope: "col", class: "num" }, "#"), h("th", { scope: "col" }, "When"),
          h("th", { scope: "col" }, "Result"), h("th", { scope: "col", class: "num" }, "Took"))),
        h("tbody", {}, log.map((a) => h("tr", {},
          h("td", { class: "num" }, a.n), h("td", { class: "nowrap" }, absolute(a.at)),
          h("td", {}, a.error ? a.error : `HTTP ${a.status_code}`),
          h("td", { class: "num" }, `${a.duration_ms} ms`))))))
        : h("p", { class: "empty" }, "No attempt has been made yet. The first one is due within a few seconds."));
  } catch (err) {
    mount(body, errorBox(err));
  }
  await shown;
}

async function addDialog() {
  const url = h("input", { type: "url", id: "wh-url", autocomplete: "off", placeholder: "https://example.com/manivard", required: true });
  const err = h("div", { "aria-live": "polite" });
  const submit = h("button", { type: "submit", class: "btn primary" }, "Add endpoint");
  const boxes = eventTypes.map((t) => h("label", { class: "check" }, h("input", { type: "checkbox", value: t }), t));
  const form = h("form", { novalidate: true },
    h("div", { class: "field" }, h("label", { for: "wh-url" }, "URL"), url),
    h("fieldset", {}, h("legend", {}, "Events ", h("span", { class: "hint" }, "(none ticked sends all of them)")), boxes),
    err,
    h("div", { class: "actions end" }, submit));
  const wrap = h("div", {}, form);
  form.addEventListener("submit", async (e) => {
    e.preventDefault();
    if (!/^https?:\/\//.test(url.value.trim())) {
      mount(err, h("p", { class: "field-error", role: "alert" }, "Enter a full URL that starts with https://."));
      url.focus();
      return;
    }
    submit.disabled = true;
    try {
      const types = boxes.map((b) => b.querySelector("input")).filter((i) => i.checked).map((i) => i.value);
      const made = await postJSON("/v1/webhook-subscriptions", { url: url.value.trim(), event_types: types });
      mount(wrap,
        h("p", {}, "Endpoint added. This is its signing secret. It is shown once, so copy it now."),
        h("div", { class: "cmd secret" }, h("pre", {}, h("code", {}, made.secret)), copyButton(made.secret, "Copy secret")),
        h("p", { class: "notice" }, "Each request carries a ", h("span", { class: "mono" }, "Manivard-Signature"),
          " header. Check it with the SDK's VerifyWebhook, using this secret."),
        h("div", { class: "actions end" }, h("button", { type: "button", class: "btn primary", onclick: () => wrap.dialog.close() }, "Done")));
    } catch (e2) {
      mount(err, h("p", { class: "field-error", role: "alert" }, e2.message));
      submit.disabled = false;
    }
  });
  await openDialog("Add a webhook endpoint", wrap, { labelledby: "wh-h" });
}
