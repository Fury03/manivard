// Deposit Intelligence Centre: health, risk, operations and an assistant. Everything here
// reads; nothing on this page credits, holds, refunds or changes a policy.
import { state, h, mount, api, when, errorBox, loading, liveLabel, every, status, depositStates, deliveryStates, richText } from "./lib.js";

const ruleWords = {
  webhook_failures: "Webhook deliveries gave up",
  verification_pending_too_long: "Deposits waiting too long for a verdict",
  observed_not_credited: "Seen on chain, not credited",
  quarantine_spike: "Many deposits quarantined",
  repeated_intent_payments: "More than one payment to a single intent",
};
const severityWord = { high: "High", medium: "Medium", low: "Low" };

// citeLinks turns "[deposit:6]" in text into links to the record's page; depositId is the
// page an entry or decision belongs to when the text is about one deposit.
function citeLinks(text, depositId) {
  const out = [];
  let last = 0;
  for (const m of text.matchAll(/\[(deposit|decision|entry|delivery|intent|task):([A-Za-z0-9_-]+)\]/g)) {
    if (m.index > last) out.push(...richText(text.slice(last, m.index)));
    out.push(refLink(m[1], m[2], depositId));
    last = m.index + m[0].length;
  }
  if (last < text.length) out.push(...richText(text.slice(last)));
  return out;
}

function refPath(kind, id, depositId) {
  switch (kind) {
    case "deposit": return `/ops/deposits/${id}`;
    case "intent": return `/ops/intents/${id}`;
    case "delivery": return "/ops/webhooks";
    case "task": return "/ops/reconciliation";
    default: return depositId ? `/ops/deposits/${depositId}` : null;
  }
}

function refLink(kind, id, depositId) {
  const label = `${kind} ${id.length > 14 ? id.slice(0, 12) + "…" : id}`;
  const path = refPath(kind, id, depositId);
  return path ? h("a", { class: "cite", href: path, title: `${kind}:${id}` }, label) : h("span", { class: "cite" }, label);
}

function health(o) {
  const hl = o.health;
  const rate = hl.delivery_success_rate == null ? "No finished deliveries" : `${Math.round(hl.delivery_success_rate * 100)}% delivered`;
  return h("section", { class: "section", "aria-labelledby": "ic-health" },
    h("div", { class: "head" }, h("h2", { id: "ic-health" }, "Health")),
    h("div", { class: "ic-grid" },
      h("div", {}, h("h3", {}, "Deposits"),
        hl.total_deposits === 0 ? h("p", { class: "notice" }, "No deposits yet.") :
          h("table", { class: "ic-mini" }, h("tbody", {}, hl.deposits.map((r) =>
            h("tr", {}, h("th", { scope: "row" }, status(depositStates, r.name)), h("td", { class: "num" }, String(r.count))))))),
      h("div", {}, h("h3", {}, "Webhooks"),
        h("p", { class: "ic-big" }, rate),
        hl.deliveries.length ? h("table", { class: "ic-mini" }, h("tbody", {}, hl.deliveries.map((r) =>
          h("tr", {}, h("th", { scope: "row" }, status(deliveryStates, r.name)), h("td", { class: "num" }, String(r.count)))))) : null),
      h("div", {}, h("h3", {}, "Open work"),
        h("table", { class: "ic-mini" }, h("tbody", {},
          h("tr", {}, h("th", { scope: "row" }, h("a", { href: "/ops/reconciliation" }, "Reconciliation tasks")), h("td", { class: "num" }, String(hl.open_tasks))),
          h("tr", {}, h("th", { scope: "row" }, h("a", { href: "/ops/intents" }, "Open payment intents")), h("td", { class: "num" }, String(hl.open_intents))))))));
}

function risk(o) {
  const body = o.risk.length === 0
    ? h("p", { class: "empty" }, h("strong", {}, "No rule has fired"),
      `Five rules are checked over the last ${o.health.window}. Nothing is over its threshold now.`)
    : h("ul", { class: "ic-anoms" }, o.risk.map((a) => h("li", {},
      h("div", { class: "ic-anom-head" }, h("strong", {}, ruleWords[a.rule] || a.title), h("span", { class: `st st-${a.severity === "low" ? "quiet" : a.severity === "high" ? "bad" : "attn"}` }, `${severityWord[a.severity]} · ${a.count}`)),
      h("p", {}, a.detail),
      h("p", { class: "notice" }, `Rule ${a.rule.replaceAll("_", " ")}: ${a.threshold}; window ${a.window}.`),
      h("p", { class: "ic-evidence" }, h("span", { class: "muted" }, "Evidence "), a.evidence.slice(0, 12).map((e, i) => [i ? " " : "", refLink(e.kind, e.id)]),
        a.evidence.length > 12 ? h("span", { class: "muted" }, ` and ${a.evidence.length - 12} more`) : null))));
  return h("section", { class: "section", "aria-labelledby": "ic-risk" },
    h("div", { class: "head" }, h("h2", { id: "ic-risk" }, "Risk")), body);
}

function operations(o) {
  const body = o.operations.length === 0
    ? h("p", { class: "empty" }, h("strong", {}, "Nothing needs a person"),
      "No deposit is held, quarantined or unattributed, no task is open and no delivery has failed.")
    : h("ul", { class: "ic-queue" }, o.operations.map((q) => h("li", {},
      h("span", {}, h("strong", {}, q.title), q.detail ? h("span", { class: "sub" }, richText(q.detail)) : null),
      h("span", { class: "muted nowrap" }, when(q.at)),
      refLink(q.ref.kind, q.ref.id))));
  return h("section", { class: "section", "aria-labelledby": "ic-ops" },
    h("div", { class: "head" }, h("h2", { id: "ic-ops" }, "Operations")), body);
}

function assistant(o) {
  const enabled = o.assistant.enabled;
  // Explain a deposit: works with no key; rewording needs one.
  const id = h("input", { type: "text", inputmode: "numeric", id: "ic-dep", autocomplete: "off", placeholder: "Deposit number, such as 6" });
  const reword = h("input", { type: "checkbox", id: "ic-reword", disabled: enabled ? null : "" });
  const exOut = h("div", { "aria-live": "polite" });
  const exBtn = h("button", { type: "submit", class: "btn primary" }, "Explain with evidence");
  const exForm = h("form", { class: "inline", novalidate: true },
    h("div", {}, h("label", { for: "ic-dep" }, "Explain this deposit"), id),
    h("div", { class: "check" }, reword, h("label", { for: "ic-reword" }, enabled ? "Reword it in plain sentences" : "Reword it (needs a model key)")), exBtn);
  exForm.addEventListener("submit", async (e) => {
    e.preventDefault();
    const n = id.value.trim().replace(/^#/, "");
    if (!/^\d+$/.test(n) || n === "0") { mount(exOut, h("p", { class: "field-error", role: "alert" }, "Enter a deposit number, such as 6. Deposit numbers are in the first column of Deposits.")); id.focus(); return; }
    exBtn.disabled = true;
    mount(exOut, h("p", { class: "skeleton" }, "Reading the records…"));
    try {
      const r = await api(`/v1/intelligence/explain/${n}${reword.checked ? "?rephrase=1" : ""}`);
      const ex = r.explanation;
      mount(exOut,
        h("p", { class: "ic-summary" }, citeLinks(ex.summary, n)),
        r.rephrase_error ? h("p", { class: "notice" }, r.rephrase_error) : null,
        ex.rephrased ? h("div", {}, h("p", { class: "ic-answer" }, citeLinks(ex.text, n)), h("details", {}, h("summary", {}, "The records it was built from"),
          h("ul", { class: "ic-facts" }, ex.facts.map((f) => h("li", {}, citeLinks(f.text, n)))))) :
          h("ul", { class: "ic-facts" }, ex.facts.map((f) => h("li", {}, citeLinks(f.text, n)))),
        h("p", { class: "notice" }, `${ex.cites.length} records cited. ${ex.rephrased ? "Reworded by a model; every citation was checked against these records." : "Built from the records alone, no model involved."}`));
    } catch (err) {
      mount(exOut, h("p", { class: "field-error", role: "alert" }, err.message));
    } finally {
      exBtn.disabled = false;
    }
  });

  // Ask: needs a model key.
  const q = h("textarea", { id: "ic-q", rows: "2", maxlength: "2000", disabled: enabled ? null : "", placeholder: enabled ? "For example: which deposits are waiting on a person, and why?" : "Questions need MANIVARD_LLM_API_KEY in .env" });
  const token = h("input", { type: "password", id: "ic-token", autocomplete: "off", value: sessionStorage.getItem("manivard.token") || "" });
  const askOut = h("div", { "aria-live": "polite" });
  const askBtn = h("button", { type: "submit", class: "btn", disabled: enabled ? null : "" }, "Ask");
  const askForm = h("form", { class: "stackform", novalidate: true },
    h("div", {}, h("label", { for: "ic-q" }, "Ask a question"), q),
    enabled ? h("div", {}, h("label", { for: "ic-token" }, "Operator token (if one is set)"), token) : null, askBtn);
  askForm.addEventListener("submit", async (e) => {
    e.preventDefault();
    if (!q.value.trim()) { mount(askOut, h("p", { class: "field-error", role: "alert" }, "Type a question first.")); q.focus(); return; }
    askBtn.disabled = true;
    mount(askOut, h("p", { class: "skeleton" }, "Looking through the records…"));
    const t = token.value.trim();
    if (t) sessionStorage.setItem("manivard.token", t);
    try {
      const a = await api("/v1/intelligence/ask", { method: "POST", headers: { "Content-Type": "application/json", ...(t ? { Authorization: `Bearer ${t}` } : {}) },
        body: JSON.stringify({ question: q.value.trim() }) });
      mount(askOut, h("p", { class: "ic-answer" }, citeLinks(a.text, null)),
        h("p", { class: "notice" }, `Read with ${a.calls.length ? a.calls.map((c) => c.name).join(", ") : "no tools"}. ${a.cites.length} records cited${a.dropped && a.dropped.length ? `; ${a.dropped.length} citation(s) removed because no tool returned them` : ""}.`));
    } catch (err) {
      mount(askOut, h("p", { class: "field-error", role: "alert" }, err.message));
    } finally {
      askBtn.disabled = !enabled;
    }
  });

  return h("section", { class: "section", "aria-labelledby": "ic-asst" },
    h("div", { class: "head" }, h("h2", { id: "ic-asst" }, "Assistant")),
    h("p", { class: "notice" }, "It reads records and cites them. It cannot credit, hold, quarantine, refund or change a policy, and it uses only the eight read-only tools below."),
    exForm, exOut,
    h("h3", {}, "Ask in your own words"),
    enabled ? null : h("p", { class: "notice" }, "No model key is set on this server, so questions and rewording are off. Everything else on this page works without one."),
    askForm, askOut,
    h("details", { class: "ic-tools" }, h("summary", {}, `The tool catalogue (${o.tools.length})`),
      h("ul", {}, o.tools.map((t) => h("li", {}, h("code", {}, t.name), " ", t.description)))));
}

export async function intelligencePage(c) {
  const gen = c.gen;
  c.setNav("intelligence");
  c.setTitle("Intelligence");
  const body = h("div");
  mount(c.main,
    h("header", { class: "page-head" }, h("h1", {}, "Deposit Intelligence"), liveLabel(),
      h("p", { class: "lede" }, "Where deposits, webhooks and reconciliation stand, which rules have fired, and what needs a person. Read-only: it explains and never acts.")),
    body);
  const stop = loading(body, "Reading the records…");
  let o;
  try {
    o = await api("/v1/intelligence/overview");
  } catch (err) {
    stop();
    if (gen === state.gen) mount(body, errorBox(err, () => intelligencePage(c)));
    return;
  }
  stop();
  if (gen !== state.gen) return;
  // The assistant forms keep what was typed; only the three read sections refresh.
  const top = h("div"), asst = assistant(o);
  const draw = (x) => mount(top, risk(x), operations(x), health(x));
  draw(o);
  mount(body, top, asst);
  every(gen, 15000, async () => { try { const x = await api("/v1/intelligence/overview"); if (gen === state.gen) draw(x); } catch { /* keep what is shown */ } });
}
