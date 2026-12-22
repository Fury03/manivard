// Developers: what an integrator needs on one page. Connection, policy, which routes need a token, a
// first request to copy, and the repository's own docs. Everything shown is read from /api/config or is a
// fact about the routes in internal/api; nothing here is a sample value.
import { state, h, mount, api, command, copyButton, facts, errorBox, loading, short, liveLabel } from "./lib.js";

const repo = "https://github.com/Fury03/manivard";

// routes lists the HTTP API. "token" routes need Authorization: Bearer when the server has a token set.
const routes = [
  ["POST", "/v1/payment-intents", "open", "Create a payment intent and its W… address"],
  ["GET", "/v1/payment-intents/{id}", "open", "Read one intent"],
  ["GET", "/v1/payment-intents", "open", "List intents"],
  ["GET", "/v1/deposits/{id}", "open", "One deposit with its decisions, journal and deliveries"],
  ["POST", "/v1/webhook-subscriptions", "open", "Add a webhook endpoint (the signing secret is shown once)"],
  ["GET", "/v1/webhook-deliveries", "open", "Every delivery and its attempts"],
  ["POST", "/v1/webhook-deliveries/{id}/retry", "open", "Retry a delivery now"],
  ["GET", "/v1/reconciliation-tasks", "open", "Reconciliation tasks, newest first"],
  ["GET", "/v1/treasury", "open", "Contract balances against the journal"],
  ["POST", "/v1/deposits/{id}/refund", "token", "Record a refund an operator made on chain"],
  ["POST", "/v1/treasury/sweeps", "token", "Record a sweep to the treasury"],
  ["POST", "/v1/intelligence/ask", "token", "Ask the assistant a question"],
];

const docs = [
  ["Deposit lifecycle", "docs/deposit-lifecycle.md", "The states a deposit moves through and who may move it."],
  ["Umbra", "docs/umbra.md", "How a verdict is reached, and the policy files."],
  ["Security", "docs/security.md", "What is open, what needs a token, and why."],
  ["Intelligence", "docs/intelligence.md", "The read-only anomaly and explanation layer."],
  ["Prior work", "docs/prior-work.md", "Earlier work this project builds on."],
  ["Go SDK", "sdk/go", "CreatePaymentIntent, GetDeposit, VerifyWebhook, NewAddress."],
];

export async function developersPage(c) {
  const gen = c.gen;
  c.setNav("developers");
  c.setTitle("Developers");
  const body = h("div");
  mount(c.main,
    h("header", { class: "page-head" }, h("h1", {}, "Developers"), liveLabel(),
      h("p", { class: "lede" }, "What this deployment is connected to, which routes need a token, and a first request to try. Read-only.")),
    body);
  const stop = loading(body, "Loading the configuration…");
  let cfg;
  try {
    cfg = await api("/api/config");
  } catch (err) {
    stop();
    if (gen === state.gen) mount(body, errorBox(err, () => developersPage(c)));
    return;
  }
  stop();
  if (gen !== state.gen) return;

  const base = location.origin;
  const intent = `curl -sS -X POST ${base}/v1/payment-intents \\\n  -H 'Content-Type: application/json' \\\n  -d '{"customer_id":"buyer-1","order_id":"order-1","asset":"native","amount":"5"}'`;
  const deposit = `curl -sS ${base}/v1/deposits/1`;
  const tokenNote = cfg.operator_token
    ? "A token is set on this server. Send it as Authorization: Bearer on the routes marked Token."
    : "No token is set on this server, so the routes marked Token are open. That is only right for a local run; set MANIVARD_OPERATOR_TOKEN anywhere else.";

  mount(body,
    h("section", { class: "section", "aria-labelledby": "dv-conn" }, h("h2", { id: "dv-conn" }, "Connection"),
      facts([
        ["API base URL", h("span", {}, h("code", { class: "mono" }, base), " ", copyButton(base))],
        ["Network", cfg.network],
        ["Contract", h("a", { href: cfg.contract_url, class: "mono", rel: "noopener", target: "_blank" }, short(cfg.contract, 10, 8))],
        ["Network passphrase", h("span", { class: "mono" }, cfg.network_passphrase)],
        ["Wallet send", cfg.wallet ? "On" : "Off"],
        ["Assistant", cfg.assistant ? "Has an API key" : "No key set; everything else still works"],
      ])),
    h("section", { class: "section", "aria-labelledby": "dv-pol" }, h("h2", { id: "dv-pol" }, "Umbra policy"),
      cfg.policy
        ? facts([
          ["Policy", `${cfg.policy.id} version ${cfg.policy.version}`],
          ["Policy hash", h("abbr", { class: "key", title: cfg.policy.hash }, short(cfg.policy.hash, 10, 6))],
        ])
        : h("p", { class: "notice" }, "This server did not report a policy."),
      h("div", { class: "table-wrap" }, h("table", {},
        h("caption", { class: "visually-hidden" }, "Assets Umbra may credit"),
        h("thead", {}, h("tr", {}, h("th", { scope: "col" }, "Allowed asset"), h("th", { scope: "col" }, "Issuer"), h("th", { scope: "col" }, "Contract (SAC)"))),
        h("tbody", {}, (cfg.allow || []).map((a) => h("tr", {},
          h("td", {}, a.code),
          h("td", { class: "mono" }, a.issuer ? short(a.issuer, 8, 6) : "native"),
          h("td", { class: "mono" }, a.sac ? short(a.sac, 8, 6) : ""))))))),
    h("section", { class: "section", "aria-labelledby": "dv-api" }, h("h2", { id: "dv-api" }, "API access"),
      h("p", { class: "notice" }, tokenNote),
      h("div", { class: "table-wrap stack" }, h("table", {},
        h("caption", { class: "visually-hidden" }, "HTTP routes"),
        h("thead", {}, h("tr", {}, h("th", { scope: "col" }, "Method"), h("th", { scope: "col" }, "Path"), h("th", { scope: "col" }, "Access"), h("th", { scope: "col" }, "What it does"))),
        h("tbody", {}, routes.map(([m, p, a, d]) => h("tr", {},
          h("td", { class: "mono", "data-label": "" }, m),
          h("td", { class: "mono", "data-label": "" }, p),
          h("td", { "data-label": "Access" }, a === "token" ? "Token" : "Open"),
          h("td", { class: "why", "data-label": "" }, d))))))),
    h("section", { class: "section", "aria-labelledby": "dv-start" }, h("h2", { id: "dv-start" }, "First requests"),
      h("p", { class: "notice" }, "The first creates an intent and returns its W… address; the second reads a deposit by its number. Responses are the real shapes; there is no sample output here."),
      command(intent), command(deposit)),
    h("section", { class: "section", "aria-labelledby": "dv-docs" }, h("h2", { id: "dv-docs" }, "Documentation"),
      h("ul", { class: "plain" }, docs.map(([t, path, d]) => h("li", {},
        h("a", { href: `${repo}/${path.endsWith(".md") ? "blob/main/" : "tree/main/"}${path}`, rel: "noopener", target: "_blank" }, t), ` · ${d}`)))));
}
