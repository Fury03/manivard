// Deposits: the list the operator works from, and one deposit's full record.
import {
  state, h, mount, api, postJSON, go, short, richText, when, absolute, status, depositStates, deliveryStates, waitingStates, stateName,
  command, errorBox, loading, assetCell, txLink, crumb, facts, liveLabel, onLive, every, debounce, rowNav,
  explorer,
} from "./lib.js";

// depositTable is shared by the console, the top-up page and the intent page. Rows open the
// deposit; on phones each row becomes a short block.
function sortHead(label, key, sort, onSort, cls = "") {
  if (!onSort) return h("th", { scope: "col", class: cls }, label);
  const active = sort && sort.key === key;
  const arrow = active ? (sort.dir === "asc" ? " ↑" : " ↓") : "";
  return h("th", { scope: "col", class: cls, "aria-sort": active ? (sort.dir === "asc" ? "ascending" : "descending") : "none" },
    h("button", { type: "button", class: "th-sort", onclick: () => onSort(key) }, label + arrow));
}

export function depositTable(list, { showFor = false, sort = null, onSort = null } = {}) {
  const head = h("tr", {},
    sortHead("When", "when", sort, onSort),
    showFor ? h("th", { scope: "col" }, "For") : null,
    h("th", { scope: "col" }, "Asset"),
    sortHead("Amount", "amount", sort, onSort, "num"),
    h("th", { scope: "col" }, "State"),
    h("th", { scope: "col" }, "Why"),
    h("th", { scope: "col" }, "Transaction"));
  const body = h("tbody");
  for (const d of list) body.append(depositRow(d, showFor));
  const table = h("table", {}, h("thead", {}, head), body);
  rowNav(table);
  return h("div", { class: "table-wrap stack" }, table);
}

// openId is the deposit shown in the side panel, if any; rows keep the list's filters in their link.
let openId = null;

function depositRow(d, showFor) {
  const reason = d.reasons && d.reasons.length ? d.reasons[0] : "";
  const rowLink = `/ops/deposits/${d.id}${location.pathname === "/ops" || openId ? location.search : ""}`;
  return h("tr", { "data-href": rowLink, "data-id": d.id, class: String(d.id) === String(openId) ? "open" : null, "aria-selected": String(d.id) === String(openId) ? "true" : null },
    h("td", { class: "nowrap muted", "data-label": "" }, when(d.closed_at)),
    showFor ? h("td", { "data-label": "For" }, forCell(d)) : null,
    h("td", { "data-label": "Asset" }, assetCell(d.asset)),
    h("td", { class: "num" }, d.display),
    h("td", { "data-label": "State" }, h("a", { href: rowLink, class: "row-link" }, status(depositStates, d.state))),
    h("td", { class: "why", "data-label": "" }, reason ? h("span", {}, richText(reason)) : null),
    h("td", { "data-label": "Tx" }, txLink(d)));
}

function forCell(d) {
  if (d.intent_id) {
    return h("span", {}, d.customer_id || d.user_id,
      h("a", { class: "sub", href: `/ops/intents/${d.intent_id}` }, short(d.intent_id, 8, 4)));
  }
  return d.user_id ? h("a", { href: `/u/${d.user_id}` }, `Account ${d.user_id}`) : h("span", { class: "muted" }, "No account");
}

// ---------- list ----------

const filters = [
  ["", "Needs a person"],
  ["all", "All"],
  ["credited", "Credited"],
  ["quarantined", "Quarantined"],
  ["held", "Held"],
  ["unattributed", "Unattributed"],
];

function inFilter(d, f) {
  if (f === "all") return true;
  if (f === "") return waitingStates.includes(d.state);
  return d.state === f;
}

export async function depositsList(c, panelId = null) {
  const gen = c.gen;
  openId = panelId;
  c.setNav("deposits");
  c.setTitle("Deposits");
  const f = new URLSearchParams(location.search).get("state") || "";
  const body = h("div");
  mount(c.main,
    h("header", { class: "page-head" }, h("h1", {}, "Deposits"), liveLabel(),
      h("p", { class: "lede" }, "Every transfer to a Manivard W… address, newest first, with what Umbra decided and why.")),
    body);

  const stop = loading(body, "Loading deposits…");
  let all;
  const load = async () => (await api("/api/deposits?state=all")) || [];
  try {
    all = await load();
  } catch (err) {
    stop();
    if (gen === state.gen) mount(body, errorBox(err, () => depositsList(c)));
    return;
  }
  stop();
  if (gen !== state.gen) return;

  const announce = h("p", { class: "visually-hidden", "aria-live": "polite" });
  let q = new URLSearchParams(location.search).get("q") || "";
  let sort = { key: "when", dir: "desc" };
  const search = h("input", { type: "search", id: "search", class: "search", autocomplete: "off", value: q,
    placeholder: "Search asset, account, reason or hash", "aria-label": "Search deposits" });
  const matchCount = h("span", { class: "muted", "aria-live": "polite" });
  const matches = (d) => !q || [d.asset.code, d.user_id, d.customer_id, d.intent_id, d.tx_hash, d.state, d.display, ...(d.reasons || [])]
    .some((v) => v && String(v).toLowerCase().includes(q.toLowerCase()));
  const onSort = (key) => { sort = { key, dir: sort.key === key && sort.dir === "desc" ? "asc" : "desc" }; render(); };
  search.addEventListener("input", () => {
    q = search.value.trim();
    history.replaceState(null, "", q ? `${location.pathname}?${new URLSearchParams({ ...(f ? { state: f } : {}), q })}` : location.pathname + (f ? `?state=${f}` : ""));
    render();
  });
  const figures = h("div");
  const filterBar = h("ul", { class: "filters", "aria-label": "Show" });
  const list = h("div");

  function render() {
    const count = (fn) => all.filter(fn).length;
    const waiting = count((d) => waitingStates.includes(d.state));
    const figs = [
      [waiting, "need a person", "", waiting > 0],
      [count((d) => d.state === "credited"), "credited", "credited", false],
      [count((d) => d.state === "quarantined"), "quarantined", "quarantined", false],
      [count((d) => ["detected", "attributed", "verification_pending", "verified", "credit_pending"].includes(d.state)), "being checked", "all", false],
    ];
    mount(figures, h("div", { class: "figures" }, figs.map(([n, label, to, attn]) =>
      h("a", { href: to ? `/ops?state=${to}` : "/ops", class: attn ? "attn" : "" },
        h("span", { class: "n" }, n), h("span", { class: "l" }, label)))));
    mount(filterBar, filters.map(([v, label]) => h("li", {},
      h("a", { href: v ? `/ops?state=${v}` : "/ops", "aria-current": v === f ? "true" : null }, label))));

    const rows = all.filter((d) => inFilter(d, f) && matches(d));
    const dir = sort.dir === "asc" ? 1 : -1;
    rows.sort((a, b) => dir * (sort.key === "amount" ? Number(BigInt(a.amount) - BigInt(b.amount)) : new Date(a.closed_at) - new Date(b.closed_at)));
    matchCount.textContent = q ? `${rows.length} of ${all.length} match` : "";
    if (!all.length) {
      mount(list, h("p", { class: "empty" }, h("strong", {}, "No deposits yet"),
        "A deposit appears here a few seconds after its ledger closes. Open a ", h("a", { href: "/" }, "top-up account"),
        " and send it testnet funds."));
    } else if (!rows.length) {
      mount(list, h("p", { class: "empty" }, h("strong", {}, f === "" ? "Nothing needs a person" : "No deposits in this view"),
        f === "" ? "Held, quarantined, unattributed and failed deposits appear here. " : "",
        h("a", { href: "/ops?state=all" }, "Show all deposits"), "."));
    } else {
      mount(list, depositTable(rows, { showFor: true, sort, onSort }));
    }
  }
  render();
  const panel = h("aside", { class: "panel", tabindex: "-1", "aria-label": "Deposit detail" });
  mount(body, figures, h("div", { class: "searchbar" }, search, matchCount), filterBar,
    panelId ? h("div", { class: "split" }, list, panel) : list, announce);
  if (panelId) {
    const close = () => go("/ops" + location.search);
    depositDetail({ ...c, main: panel, panel: true, close }, panelId);
    panel.focus({ preventScroll: true });
    const onEsc = (e) => { if (e.key === "Escape" && !e.target.closest("input, textarea, select")) close(); };
    document.addEventListener("keydown", onEsc);
    const prev = state.cleanup;
    state.cleanup = () => { document.removeEventListener("keydown", onEsc); if (prev) prev(); };
  }

  const refresh = debounce(async () => {
    try { all = await load(); if (gen === state.gen) render(); } catch { /* the next event or reconnect reloads */ }
  }, 300);
  onLive(gen, (d) => {
    announce.textContent = `Deposit ${d.display} ${d.asset.code}: ${(depositStates[d.state] || [d.state])[0]}.`;
    refresh();
  });
}

// ---------- detail ----------

function refundPanel(d) {
  if (d.state === "refunded") {
    return h("section", { class: "section", "aria-labelledby": "refund-h" }, h("h2", { id: "refund-h" }, "Refund"),
      h("p", { class: "notice" }, "This deposit was refunded to its sender."));
  }
  if (d.state !== "quarantined") return null;
  const cmd = `stellar contract invoke --network testnet --source ADMIN_KEY --id ${state.config.contract} -- \\\n` +
    `  refund --asset ${d.asset_contract} --to ${d.from} --amount ${d.amount} \\\n  --deposit_ref ${d.deposit_ref}`;
  const operator = h("input", { type: "text", id: "rf-operator", autocomplete: "off", value: localStorage.getItem("manivard.operator") || "" });
  const tx = h("input", { type: "text", id: "rf-tx", autocomplete: "off", spellcheck: "false", placeholder: "64-character transaction hash" });
  const token = h("input", { type: "password", id: "rf-token", autocomplete: "off", value: sessionStorage.getItem("manivard.token") || "" });
  const tokenHeader = (t) => { t = t.trim(); if (t) sessionStorage.setItem("manivard.token", t); return t ? { Authorization: `Bearer ${t}` } : {}; };
  const err = h("div", { "aria-live": "polite" });
  const submit = h("button", { type: "submit", class: "btn primary" }, "Record the refund");
  const form = h("form", { class: "inline", novalidate: true },
    h("div", {}, h("label", { for: "rf-operator" }, "Your name"), operator),
    h("div", { style: "flex-basis:320px" }, h("label", { for: "rf-tx" }, "Refund transaction"), tx),
    h("div", {}, h("label", { for: "rf-token" }, "Operator token (optional)"), token), submit);
  form.addEventListener("submit", async (e) => {
    e.preventDefault();
    if (!operator.value.trim()) { mount(err, h("p", { class: "field-error", role: "alert" }, "Enter your name, so the history shows who refunded it.")); operator.focus(); return; }
    if (!/^[0-9a-fA-F]{64}$/.test(tx.value.trim())) { mount(err, h("p", { class: "field-error", role: "alert" }, "Paste the 64-character hash of the transaction that ran the refund.")); tx.focus(); return; }
    submit.disabled = true;
    try {
      await api(`/v1/deposits/${d.id}/refund`, { method: "POST", headers: { "Content-Type": "application/json", ...tokenHeader(token.value) }, body: JSON.stringify({ operator: operator.value.trim(), refund_tx: tx.value.trim() }) });
      localStorage.setItem("manivard.operator", operator.value.trim());
      go(location.pathname, { replace: true });
    } catch (e2) {
      mount(err, h("p", { class: "field-error", role: "alert" }, e2.message));
      submit.disabled = false;
    }
  });
  return h("section", { class: "section", "aria-labelledby": "refund-h" },
    h("h2", { id: "refund-h" }, "Refund to the sender"),
    h("ol", { class: "plain" },
      h("li", {}, "Run the contract's refund with the admin key. Manivard does not hold that key."),
      h("li", {}, "Record the transaction here. The deposit moves to refunded and the journal entry is written. The contract refuses a second refund of the same deposit.")),
    command(cmd), form, err);
}

function decisionBlock(dec) {
  const word = { credit: "Credit", hold: "Hold", quarantine: "Quarantine", refund: "Refund" }[dec.decision] || dec.decision;
  const items = dec.evidence && dec.evidence.items;
  return h("section", { class: "section", "aria-labelledby": "dec-h" },
    h("div", { class: "head" }, h("h2", { id: "dec-h" }, "Umbra's decision")),
    h("p", { class: "verdict-line" }, word),
    h("ul", { class: "plain" }, (dec.reasons || []).map((r) => h("li", {}, richText(r)))),
    h("div", { style: "height:var(--space-4)" }),
    facts([
      ["Policy", `${dec.policy_id} version ${dec.policy_version}`],
      ["Policy hash", h("abbr", { class: "key", title: dec.policy_hash }, short(dec.policy_hash, 10, 6))],
      ["Evidence from", dec.evidence_source.replaceAll("_", " ")],
      ["Evidence hash", h("abbr", { class: "key", title: dec.evidence_hash }, short(dec.evidence_hash, 10, 6))],
      ["Evidence fetched", absolute(dec.evidence_fetched_at)],
      ["Decided", absolute(dec.evaluated_at)],
    ]),
    items && items.length ? h("details", {},
      h("summary", {}, "Evidence as recorded"),
      h("pre", {}, h("code", {}, JSON.stringify(dec.evidence, null, 2)))) : null);
}

function journalBlock(entries) {
  if (!entries.length) return null;
  return h("section", { class: "section", "aria-labelledby": "jr-h" },
    h("h2", { id: "jr-h" }, "Journal"),
    entries.map((e) => h("div", { class: "table-wrap", style: "margin-bottom:var(--space-3)" },
      h("table", {},
        h("caption", { class: "visually-hidden" }, e.memo),
        h("thead", {}, h("tr", {}, h("th", { scope: "col" }, "Account"), h("th", { scope: "col" }, "Side"), h("th", { scope: "col", class: "num" }, "Amount"))),
        h("tbody", {}, e.lines.map((l) => h("tr", {},
          h("td", { class: "mono" }, l.account),
          h("td", {}, l.side),
          h("td", { class: "num" }, `${l.display} ${e.asset.code}`)))),
        h("tfoot", {}, h("tr", {}, h("td", { colspan: 3, class: "muted" }, `${e.kind}: ${e.memo}`)))))));
}

function deliveriesBlock(list) {
  if (!list || !list.length) return null;
  return h("section", { class: "section", "aria-labelledby": "wh-h" },
    h("div", { class: "head" }, h("h2", { id: "wh-h" }, "Webhook deliveries"), h("a", { href: "/ops/webhooks" }, "All webhooks")),
    h("div", { class: "table-wrap stack" }, h("table", {},
      h("thead", {}, h("tr", {}, h("th", { scope: "col" }, "Event"), h("th", { scope: "col" }, "State"),
        h("th", { scope: "col", class: "num" }, "Attempts"), h("th", { scope: "col" }, "Last error"))),
      h("tbody", {}, list.map((w) => h("tr", {},
        h("td", { class: "mono" }, w.event_type),
        h("td", { "data-label": "State" }, status(deliveryStates, w.status)),
        h("td", { class: "num" }, w.attempts),
        h("td", { class: "why", "data-label": "" }, w.last_error ? h("span", {}, w.last_error) : null)))))));
}

export async function depositDetail(c, id) {
  const gen = c.gen;
  c.setNav("deposits");
  c.setTitle(`Deposit ${id}`);
  const body = h("div");
  mount(c.main, c.panel ? null : crumb("Deposits", "/ops"), body);

  const load = () => api(`/v1/deposits/${id}`);
  const stop = loading(body, "Loading the deposit…");
  let data;
  try {
    data = await load();
  } catch (err) {
    stop();
    if (gen !== state.gen) return;
    if (err.status === 404) {
      mount(body, h("p", { class: "empty" }, h("strong", {}, `There is no deposit ${id}`),
        "Check the number, or open the ", h("a", { href: "/ops?state=all" }, "list of all deposits"), "."));
    } else {
      mount(body, errorBox(err, () => depositDetail(c, id)));
    }
    return;
  }
  stop();
  if (gen !== state.gen) return;

  const render = (data) => {
    const d = data.deposit;
    const latest = data.decisions && data.decisions.length ? data.decisions[data.decisions.length - 1] : null;
    c.setTitle(`Deposit ${d.id}, ${d.display} ${d.asset.code}`);
    mount(body,
      h("header", { class: "page-head" },
        h("h1", {}, `${d.display} ${d.asset.code}`),
        status(depositStates, d.state), liveLabel(),
        c.panel ? h("span", { class: "panel-tools" },
          h("a", { href: `/ops/deposits/${d.id}#page`, onclick: (e) => { e.preventDefault(); go(`/ops/deposits/${d.id}#page`); } }, "Open as page"),
          h("button", { type: "button", class: "icon-btn", "aria-label": "Close panel (Esc)", onclick: c.close }, "×")) : null),
      h("section", { class: "section", "aria-labelledby": "tx-h" },
        h("h2", { id: "tx-h" }, "Transfer"),
        facts([
          ["Transaction", h("a", { href: d.tx_url, class: "mono", rel: "noopener", target: "_blank" }, short(d.tx_hash, 12, 8))],
          ["Closed", absolute(d.closed_at)],
          ["Ledger", String(d.ledger)],
          ["From", h("a", { href: explorer("account", d.from), class: "mono", rel: "noopener", target: "_blank" }, short(d.from, 8, 6))],
          ["Asset", assetCell(d.asset)],
          ["Account", d.user_id ? h("a", { href: `/u/${d.user_id}` }, d.user_id) : "none: no one registered this address"],
          ["Customer", d.customer_id],
          ["Payment intent", d.intent_id ? h("span", {}, h("a", { href: `/ops/intents/${d.intent_id}`, class: "mono" }, short(d.intent_id, 8, 4)), d.intent_match ? ` (${d.intent_match.replaceAll("_", " ")})` : "") : null],
        ])),
      latest ? decisionBlock(latest) : h("section", { class: "section" }, h("h2", {}, "Umbra's decision"),
        h("p", { class: "notice" }, "Umbra has not decided yet. It decides within a few seconds of the deposit being attributed.")),
      refundPanel(d),
      h("section", { class: "section", "aria-labelledby": "life-h" },
        h("h2", { id: "life-h" }, "Lifecycle"),
        h("ol", { class: "timeline" }, data.transitions.map((t) =>
          h("li", {},
            h("span", { class: "what" }, stateName(t.to)),
            " ", h("span", { class: "by" }, `by ${t.actor}, `, when(t.at)),
            t.reason ? h("span", { class: "note" }, richText(t.reason)) : null)))),
      journalBlock(data.entries),
      deliveriesBlock(data.webhooks));
  };
  render(data);

  const refresh = debounce(async () => {
    try { const fresh = await load(); if (gen === state.gen) { data = fresh; render(fresh); } } catch { /* keep what is shown */ }
  }, 300);
  onLive(gen, (e) => { if (String(e.id) === String(id)) refresh(); });
  every(gen, 5000, () => {
    if (data.webhooks && data.webhooks.some((w) => w.status === "pending")) refresh();
  });
}
