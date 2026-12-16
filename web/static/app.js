// Manivard demo exchange. Plain JavaScript, no build step.
//
// Everything shown comes from the manivardd API. Asset codes, issuers and Umbra's
// reasons come from on-chain data anyone can write, so text is only ever set with
// textContent, never innerHTML.
"use strict";

const main = document.getElementById("main");
let config = null;
let pageGen = 0; // bumps on every navigation so late responses are ignored

// ---------- helpers ----------

function h(tag, attrs, ...children) {
  const el = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs || {})) {
    if (v === null || v === undefined || v === false) continue;
    if (k === "class") el.className = v;
    else if (k.startsWith("on")) el.addEventListener(k.slice(2), v);
    else el.setAttribute(k, v === true ? "" : v);
  }
  for (const c of children.flat()) {
    if (c === null || c === undefined || c === false) continue;
    el.append(c instanceof Node ? c : document.createTextNode(String(c)));
  }
  return el;
}

async function api(path, opts) {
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

function short(s, head = 6, tail = 4) {
  return s && s.length > head + tail + 1 ? `${s.slice(0, head)}…${s.slice(-tail)}` : s;
}

const timeFmt = new Intl.DateTimeFormat(undefined, { dateStyle: "medium", timeStyle: "medium" });
const relFmt = new Intl.RelativeTimeFormat(undefined, { numeric: "auto" });

function when(iso) {
  const t = new Date(iso);
  const secs = Math.round((t - Date.now()) / 1000);
  const abs = Math.abs(secs);
  let text;
  if (abs < 45) text = relFmt.format(secs, "second");
  else if (abs < 2700) text = relFmt.format(Math.round(secs / 60), "minute");
  else if (abs < 86400) text = relFmt.format(Math.round(secs / 3600), "hour");
  else text = timeFmt.format(t);
  return h("time", { datetime: iso, title: timeFmt.format(t) }, text);
}

// Refresh relative times once a minute.
setInterval(() => {
  for (const t of document.querySelectorAll("time[datetime]")) {
    t.replaceWith(when(t.getAttribute("datetime")));
  }
}, 60000);

function copyButton(text, label = "Copy") {
  const btn = h("button", { type: "button", class: "btn small" }, label);
  btn.addEventListener("click", async () => {
    try {
      await navigator.clipboard.writeText(text);
      btn.textContent = "Copied";
    } catch {
      btn.textContent = "Select and copy";
    }
    setTimeout(() => { btn.textContent = label; }, 2000);
  });
  return btn;
}

function command(text) {
  return h("div", { class: "cmd" }, h("pre", {}, h("code", {}, text)), copyButton(text));
}

function errorBox(err, retry) {
  return h("div", { class: "error-box", role: "alert" },
    h("p", {}, err.message),
    retry ? h("button", { type: "button", class: "btn small", onclick: retry }, "Retry") : null);
}

// Shows "Loading…" only if loading takes longer than 200 ms, so fast loads do not flicker.
function loading(container, text) {
  const timer = setTimeout(() => container.replaceChildren(h("p", { class: "skeleton" }, text)), 200);
  return () => clearTimeout(timer);
}

function assetCell(a) {
  return [a.code, a.issuer ? h("span", { class: "issuer", title: a.issuer }, short(a.issuer)) : null];
}

const verdictWords = {
  credit: "Credited",
  hold: "Held",
  quarantine: "Quarantined",
  refund: "Refunded",
};

// Lifecycle states (docs/deposit-lifecycle.md) as the tables show them.
const stateWords = {
  credited: "Credited",
  held: "Held",
  quarantined: "Quarantined",
  refunded: "Refunded",
  unattributed: "Unattributed",
  credit_failed: "Credit failed",
  reconciliation_required: "Needs review",
  detected: "Checking",
  attributed: "Checking",
  verification_pending: "Checking",
  verified: "Crediting",
  credit_pending: "Crediting",
};

function verdictCell(v) {
  return h("span", { class: `verdict verdict-${v}` }, verdictWords[v] || v);
}

function stateCell(d) {
  if (!d.state) return verdictCell(d.verdict);
  return h("span", { class: `verdict state-${d.state}` }, stateWords[d.state] || d.state);
}

const waitingStates = ["held", "quarantined", "unattributed", "credit_failed", "reconciliation_required"];

function txLink(d) {
  return h("a", { href: d.tx_url, class: "mono nowrap", rel: "noopener", target: "_blank" }, short(d.tx_hash, 8, 4));
}

function explorer(kind, id) {
  return `https://stellar.expert/explorer/${config.network}/${kind}/${id}`;
}

// ---------- live events ----------

const live = { source: null, handlers: new Set(), state: "connecting" };

function connectLive() {
  if (!("EventSource" in window)) return;
  const es = new EventSource("/api/events");
  live.source = es;
  es.addEventListener("open", () => {
    const wasDown = live.state === "down";
    setLive("up");
    if (wasDown) route(); // reload what the page shows; events may have been missed
  });
  es.addEventListener("error", () => setLive("down"));
  es.addEventListener("deposit", (e) => {
    let d;
    try { d = JSON.parse(e.data); } catch { return; }
    for (const fn of live.handlers) fn(d);
  });
}

function setLive(state) {
  live.state = state;
  for (const el of document.querySelectorAll("[data-live]")) {
    el.textContent = state === "up" ? "Updates live" : state === "down" ? "Reconnecting to live updates…" : "";
  }
}

function liveLabel() {
  const el = h("span", { class: "live", "data-live": true, "aria-live": "polite" });
  el.textContent = live.state === "up" ? "Updates live" : "";
  return el;
}

// ---------- pages ----------

function setNav(which) {
  for (const a of document.querySelectorAll("[data-nav]")) {
    if (a.dataset.nav === which) a.setAttribute("aria-current", "page");
    else a.removeAttribute("aria-current");
  }
}

function home(gen) {
  setNav("account");
  document.title = "Manivard demo exchange";
  const saved = localStorage.getItem("manivard.account");
  const openBtn = h("button", { type: "button", class: "btn primary" }, "Open a demo account");
  const openErr = h("div");
  openBtn.addEventListener("click", async () => {
    openBtn.disabled = true;
    openErr.replaceChildren();
    try {
      const u = await api("/api/users", { method: "POST" });
      localStorage.setItem("manivard.account", u.id);
      go(`/u/${u.id}`);
    } catch (err) {
      openErr.replaceChildren(errorBox(err));
      openBtn.disabled = false;
    }
  });

  const input = h("input", { type: "text", id: "acct", inputmode: "numeric", autocomplete: "off", value: saved || "" });
  const fieldErr = h("p", { class: "field-error", id: "acct-error", hidden: true });
  const form = h("form", { class: "inline", novalidate: true },
    h("div", {}, h("label", { for: "acct" }, "Account number"), input),
    h("button", { type: "submit", class: "btn" }, "Open"));
  form.addEventListener("submit", (e) => {
    e.preventDefault();
    const v = input.value.trim();
    if (!/^\d+$/.test(v)) {
      fieldErr.textContent = "An account number is digits only, such as 10001.";
      fieldErr.hidden = false;
      input.setAttribute("aria-describedby", "acct-error");
      return;
    }
    go(`/u/${v}`);
  });

  const allow = config.allow.map((a) => a.issuer ? `${a.code} from ${short(a.issuer)}` : a.code).join(" and ");

  main.replaceChildren(
    h("div", { class: "page-head" },
      h("h1", {}, "A Stellar deposit address for every account"),
      h("p", { class: "lede" },
        "This demo exchange runs on Stellar testnet. Each account gets its own W… address, so a deposit needs no memo. ",
        "Send testnet funds to it and the deposit shows up here a few seconds after its ledger closes.")),
    h("div", { class: "grid" },
      h("section", { class: "panel", "aria-labelledby": "open-h" },
        h("h2", { id: "open-h" }, "Start"),
        h("div", { class: "actions" }, openBtn),
        openErr,
        h("p", { class: "step" }, "Or go back to an account you opened before"),
        form, fieldErr),
      h("section", { class: "panel", "aria-labelledby": "rules-h" },
        h("h2", { id: "rules-h" }, "What Umbra does with a deposit"),
        h("table", {},
          h("tbody", {},
            h("tr", {}, h("td", {}, verdictCell("credit")), h("td", {}, `${allow}.`)),
            h("tr", {}, h("td", {}, verdictCell("quarantine")),
              h("td", {}, "A USDC from any other issuer, or any asset whose issuer can claw it back or freeze it.")),
            h("tr", {}, h("td", {}, verdictCell("hold")),
              h("td", {}, "Anything Umbra cannot check. It never credits what it cannot check."))))),
    ),
  );
}

// ---------- wallet send (Stellar Wallets Kit) ----------
//
// manivardd builds and simulates the transfer to the W... address; the wallet only signs,
// and manivardd relays it. The kit is a 134 KB bundle, so it loads on the first click.

let kitPromise = null;

// Loads the kit once. The kit's own wallet list cannot be used from a keyboard (its rows are
// not focusable and Escape does nothing), so the page draws its own list in a <dialog> and
// uses the kit only to talk to the chosen wallet.
function loadKit() {
  if (!kitPromise) {
    // LOBSTR's module is a separate file because its signer library is GPL-3.0 (web/CREDITS.md).
    kitPromise = Promise.all([
      import("/static/vendor/stellar-wallets-kit.js"),
      import("/static/vendor/stellar-wallets-kit-lobstr.js"),
    ]).then(([m, lobstr]) => {
      const modules = [new m.VarialModule(), new lobstr.LobstrModule(), new m.AlbedoModule(),
        new m.RabetModule(), new m.HanaModule()];
      m.StellarWalletsKit.init({ modules, network: config.network_passphrase });
      return { kit: m.StellarWalletsKit, modules };
    }).catch((err) => {
      kitPromise = null;
      throw new Error(`The wallet list did not load (${err.message}). Retry, or use the Stellar CLI below.`);
    });
  }
  return kitPromise;
}

// Shows the wallet list and resolves with the chosen wallet's address. Rejects with
// {code: -1} when the person closes the list.
async function chooseWallet({ kit, modules }) {
  const found = await Promise.all(modules.map((mod) => mod.isAvailable().catch(() => false)));
  return new Promise((resolve, reject) => {
    let settled = false;
    const list = h("ul", { class: "wallets" });
    const dialog = h("dialog", { class: "wallets", "aria-labelledby": "wallets-h" },
      h("h2", { id: "wallets-h" }, "Choose a wallet"),
      h("p", { class: "notice" }, "Set it to Stellar testnet before you confirm."),
      list,
      h("div", { class: "actions end" },
        h("button", { type: "button", class: "btn", onclick: () => dialog.close() }, "Cancel")));
    modules.forEach((mod, i) => {
      // The kit's Varial module talks to the Freighter extension (@stellar/freighter-api).
      const name = mod.productId === "varial" ? "Freighter / Varial" : mod.productName;
      const action = found[i]
        ? h("button", { type: "button", class: "btn small primary" }, `Use ${name}`)
        : h("a", { class: "btn small", href: mod.productUrl, rel: "noopener", target: "_blank" },
          "Install", h("span", { class: "visually-hidden" }, ` ${name} (opens a new tab)`));
      if (found[i]) {
        action.addEventListener("click", async () => {
          action.disabled = true;
          action.textContent = "Waiting for the wallet…";
          try {
            kit.setWallet(mod.productId);
            const { address } = await kit.fetchAddress();
            settled = true;
            dialog.close();
            resolve(address);
          } catch (err) {
            settled = true;
            dialog.close();
            reject(err);
          }
        });
      }
      list.append(h("li", {},
        h("span", { class: "name" }, name,
          h("span", { class: "muted" }, found[i] ? (mod.productId === "albedo" ? " runs in a browser window" : " found") : " not installed")),
        action));
    });
    dialog.addEventListener("close", () => {
      dialog.remove();
      if (!settled) reject({ code: -1, message: "Closed" });
    });
    document.body.append(dialog);
    dialog.showModal();
    // Start on the first wallet that can be used now, not on an Install link.
    const firstUse = list.querySelector("button");
    if (firstUse) firstUse.focus();
  });
}

// Wallets Kit rejects with {code, message} objects, not Errors.
function walletMessage(err) {
  if (err && err.code === -1) return "Cancelled. Nothing was sent.";
  return (err && err.message) || String(err);
}

function walletForm(user) {
  const assets = config.allow.filter((a) => a.sac);
  if (!config.wallet || !assets.length) return null;
  const defaults = { XLM: "5", USDC: "1" };

  const select = h("select", { id: "pay-asset" },
    assets.map((a) => h("option", { value: a.sac }, a.code)));
  const amount = h("input", { type: "text", id: "pay-amount", inputmode: "decimal", autocomplete: "off",
    value: defaults[assets[0].code] || "1" });
  let edited = false;
  amount.addEventListener("input", () => { edited = true; });
  select.addEventListener("change", () => {
    const a = assets.find((x) => x.sac === select.value);
    if (!edited) amount.value = defaults[a.code] || "1";
  });
  const send = h("button", { type: "submit", class: "btn primary" }, "Choose a wallet and send");
  const status = h("div", { class: "pay-status", "aria-live": "polite" });

  const say = (...parts) => status.replaceChildren(h("p", {}, ...parts));
  const fail = (msg, tx) => status.replaceChildren(h("p", { class: "field-error", role: "alert" }, msg,
    tx ? [" Transaction: ", h("a", { href: tx.tx_url, class: "mono", rel: "noopener", target: "_blank" }, short(tx.tx_hash, 8, 4)), "."] : null));

  const form = h("form", { class: "inline pay", novalidate: true },
    h("div", {}, h("label", { for: "pay-asset" }, "Asset"), select),
    h("div", {}, h("label", { for: "pay-amount" }, "Amount"), amount),
    send);

  form.addEventListener("submit", async (e) => {
    e.preventDefault();
    if (!/^\d+(\.\d{1,7})?$/.test(amount.value.trim()) || Number(amount.value) <= 0) {
      fail("Enter an amount such as 5 or 0.5, with at most 7 decimals.");
      amount.focus();
      return;
    }
    const code = select.options[select.selectedIndex].textContent;
    send.disabled = true;
    try {
      say("Opening the wallet list…");
      const loaded = await loadKit();
      const kit = loaded.kit;
      const address = await chooseWallet(loaded);
      say(`Building the transfer from ${short(address)}…`);
      const built = await api("/api/pay/build", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ from: address, asset_contract: select.value, user_id: user.id, amount: amount.value.trim() }),
      });
      say("Confirm the transfer in your wallet.");
      const { signedTxXdr } = await kit.signTransaction(built.xdr, {
        address, networkPassphrase: built.network_passphrase,
      });
      say("Sending to Stellar testnet…");
      const sent = await api("/api/pay/submit", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ xdr: signedTxXdr }),
      });
      say(`Sent ${amount.value.trim()} ${code} in transaction `,
        h("a", { href: sent.tx_url, class: "mono", rel: "noopener", target: "_blank" }, short(sent.tx_hash, 8, 4)),
        sent.error ? `. ${sent.error}` : ". It shows in Deposits as soon as the watcher reads it.");
    } catch (err) {
      fail(walletMessage(err), err && err.body && err.body.tx_hash ? err.body : null);
    } finally {
      send.disabled = false;
      send.focus();
    }
  });

  return [
    h("p", { class: "step" }, "From a browser wallet"),
    h("p", { class: "notice" },
      "Freighter (Varial), LOBSTR, Albedo, Rabet or Hana, set to testnet. Albedo runs in the browser, no extension needed. ",
      "Manivard builds the transfer; your wallet shows it and signs it."),
    form,
    status,
  ];
}

// Sends from Manivard's own demo issuers: a visitor holds none of these assets, so the
// server sends them, and the deposit list shows what Umbra did and why.
function demoBlock(user) {
  if (!config.demo || !config.demo.length) return null;
  const status = h("div", { class: "pay-status", "aria-live": "polite" });
  const buttons = config.demo.map((a) => {
    const lookalike = config.allow.some((x) => x.code === a.code && x.issuer !== a.issuer);
    const label = lookalike ? `Send ${a.display} look-alike ${a.code}` : `Send ${a.display} ${a.code}`;
    const btn = h("button", { type: "button", class: "btn" }, label);
    btn.addEventListener("click", async () => {
      for (const b of buttons) b.disabled = true;
      status.replaceChildren(h("p", {}, `Sending ${a.display} ${a.code} from issuer ${short(a.issuer)}…`));
      try {
        const sent = await api("/api/demo/send", {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ user_id: user.id, code: a.code }),
        });
        status.replaceChildren(h("p", {}, `Sent in transaction `,
          h("a", { href: sent.tx_url, class: "mono", rel: "noopener", target: "_blank" }, short(sent.tx_hash, 8, 4)),
          sent.error ? `. ${sent.error}` : ". Umbra's verdict and reason show in Deposits when the watcher reads it."));
      } catch (err) {
        status.replaceChildren(h("p", { class: "field-error", role: "alert" }, err.message,
          err.body && err.body.tx_hash ? [" Transaction: ",
            h("a", { href: err.body.tx_url, class: "mono", rel: "noopener", target: "_blank" }, short(err.body.tx_hash, 8, 4)), "."] : null));
      } finally {
        for (const b of buttons) b.disabled = false;
      }
    });
    return btn;
  });
  const lines = config.demo.map((a) => {
    const real = config.allow.find((x) => x.code === a.code && x.issuer !== a.issuer);
    return h("li", {}, h("strong", {}, a.code), ` from ${short(a.issuer)}`,
      real ? `: same code as the USDC Umbra credits, different issuer (${short(real.issuer)} is the real one).` : ": an asset Manivard issued for this demo.");
  });
  return [
    h("p", { class: "step" }, "Watch Umbra refuse a deposit"),
    h("p", { class: "notice" }, "No wallet needed. Manivard sends these from its own testnet issuers, so you can see what Umbra does with them."),
    h("ul", { class: "plain" }, lines),
    h("div", { class: "actions" }, buttons),
    status,
  ];
}

function sendPanel(user) {
  const xlm = config.allow.find((a) => a.id === "native");
  const usdc = config.allow.find((a) => a.code === "USDC");
  const cmd = (sac, amount) =>
    `stellar contract invoke --network testnet --source YOUR_KEY --id ${sac} -- \\\n  transfer --from YOUR_KEY --to ${user.address} --amount ${amount}`;
  return h("section", { class: "panel", "aria-labelledby": "send-h" },
    h("div", { class: "head" }, h("h2", { id: "send-h" }, "Send test funds")),
    h("p", { class: "lede" },
      "Any testnet wallet or the Stellar CLI can pay this address. ",
      "For a funded testnet account, use ",
      h("a", { href: "https://lab.stellar.org/account/fund", rel: "noopener", target: "_blank" }, "Stellar Lab"),
      " for XLM, or the ",
      h("a", { href: "https://faucet.sozu.capital/", rel: "noopener", target: "_blank" }, "Sozu faucet"),
      " for USDC.",
      usdc ? ` Umbra credits USDC only from issuer ${short(usdc.issuer)}; that is Circle's testnet issuer, which the Sozu faucet pays out.` : ""),
    walletForm(user),
    demoBlock(user),
    usdc ? [h("p", { class: "step" }, "1 USDC with the Stellar CLI"), command(cmd(usdc.sac, 10000000))] : null,
    xlm ? [h("p", { class: "step" }, "5 XLM with the Stellar CLI"), command(cmd(xlm.sac, 50000000))] : null,
    h("p", { class: "notice" }, "YOUR_KEY is the name of a key in your stellar keys store. Amounts are in stroops: 10,000,000 is 1 unit."));
}

function activityTable(deposits, { showAccount = false, refund = false } = {}) {
  const head = h("tr", {},
    h("th", { scope: "col" }, "When"),
    showAccount ? h("th", { scope: "col" }, "Account") : null,
    h("th", { scope: "col" }, "Asset"),
    h("th", { scope: "col", class: "num" }, "Amount"),
    h("th", { scope: "col" }, "Umbra"),
    h("th", { scope: "col" }, "Reason"),
    h("th", { scope: "col" }, "Transaction"),
    refund ? h("th", { scope: "col" }, "Refund") : null);
  const body = h("tbody");
  for (const d of deposits) body.append(activityRow(d, { showAccount, refund }));
  return h("div", { class: "table-wrap" }, h("table", { class: "stack" }, h("thead", {}, head), body));
}

function activityRow(d, { showAccount, refund }) {
  return h("tr", { "data-tx": `${d.tx_hash}/${d.event_index}` },
    h("td", { class: "nowrap muted", "data-label": "" }, when(d.closed_at)),
    showAccount ? h("td", { "data-label": "Account" },
      d.user_id ? h("a", { href: `/u/${d.user_id}` }, d.user_id) : h("span", { class: "muted" }, "none")) : null,
    h("td", { class: "lead" }, assetCell(d.asset)),
    h("td", { class: "num", "data-label": "Amount" }, d.display),
    h("td", {}, stateCell(d)),
    h("td", { class: "reason muted" }, d.reasons.join(" ")),
    h("td", { "data-label": "Tx" }, txLink(d)),
    refund ? h("td", {}, refundCommand(d)) : null);
}

function refundCommand(d) {
  if (d.state === "refunded" || d.verdict === "refund") return h("span", { class: "muted" }, "Refunded");
  if (d.state !== "quarantined") return h("span", { class: "muted" }, "Not refundable");
  const text = `stellar contract invoke --network testnet --source ADMIN_KEY --id ${config.contract} -- \\\n` +
    `  refund --asset ${d.asset_contract} --to ${d.from} --amount ${d.amount} \\\n  --deposit_ref ${d.deposit_ref}`;
  return h("details", {}, h("summary", {}, "Command"), command(text));
}

async function account(gen, id) {
  setNav("account");
  document.title = `Account ${id}, Manivard demo exchange`;
  const head = h("div", { class: "page-head" }, h("h1", {}, `Account ${id}`), liveLabel());
  const body = h("div");
  main.replaceChildren(head, body);

  const stop = loading(body, "Loading the account…");
  let user;
  try {
    user = await api(`/api/users/${encodeURIComponent(id)}`);
  } catch (err) {
    stop();
    if (gen !== pageGen) return;
    if (err.status === 404) {
      body.replaceChildren(h("section", { class: "panel" },
        h("p", { class: "notice" }, err.message + ". "),
        h("div", { class: "actions" }, h("a", { href: "/", class: "btn" }, "Open a new account"))));
      return;
    }
    body.replaceChildren(errorBox(err, () => route()));
    return;
  }
  stop();
  if (gen !== pageGen) return;
  if (user.registered) localStorage.setItem("manivard.account", user.id);

  const balances = h("div");
  const activity = h("div");
  const announce = h("p", { class: "visually-hidden", "aria-live": "polite" });

  function renderBalances(list) {
    if (!list.length) {
      balances.replaceChildren(h("p", { class: "empty" }, "Nothing credited yet. Credited deposits add up here."));
      return;
    }
    balances.replaceChildren(h("div", { class: "table-wrap" }, h("table", {},
      h("thead", {}, h("tr", {}, h("th", { scope: "col" }, "Asset"), h("th", { scope: "col", class: "num" }, "Balance"))),
      h("tbody", {}, list.map((b) => h("tr", {}, h("td", {}, assetCell(b.asset)), h("td", { class: "num" }, b.display)))))));
  }

  function renderActivity(list) {
    if (!list.length) {
      activity.replaceChildren(h("p", { class: "empty" },
        "No deposits yet. Send testnet USDC or XLM to the address above; it appears here a few seconds after its ledger closes."));
      return;
    }
    activity.replaceChildren(activityTable(list));
  }

  renderBalances(user.balances);
  renderActivity(user.deposits);

  body.replaceChildren(
    user.registered ? null : h("p", { class: "notice banner" },
      `Account ${user.id} was never opened on this exchange, but its W… address below received deposits, so they are shown here. `,
      "To try the demo, ", h("a", { href: "/" }, "open your own account"), "."),
    h("div", { class: "grid" },
      h("section", { class: "panel", "aria-labelledby": "addr-h" },
        h("div", { class: "head" }, h("h2", { id: "addr-h" }, "Deposit address")),
        h("div", { class: "address-row" },
          h("div", {},
            h("p", { class: "address", id: "address" }, user.address),
            h("div", { class: "actions" }, copyButton(user.address, "Copy address")),
            h("dl", { class: "facts" },
              h("dt", {}, "Network"), h("dd", {}, "Stellar testnet"),
              h("dt", {}, "Memo"), h("dd", {}, "None needed: the address carries the account number"),
              h("dt", {}, "Contract"), h("dd", {},
                h("a", { href: config.contract_url, class: "mono", rel: "noopener", target: "_blank" }, short(config.contract, 8, 4))))),
          h("img", { class: "qr", src: `/api/qr?data=${encodeURIComponent(user.address)}`, width: 168, height: 168,
            alt: `QR code of the deposit address ${user.address}` }))),
      h("section", { class: "panel", "aria-labelledby": "bal-h" },
        h("div", { class: "head" }, h("h2", { id: "bal-h" }, "Balances")),
        balances)),
    h("section", { class: "panel", "aria-labelledby": "act-h" },
      h("div", { class: "head" }, h("h2", { id: "act-h" }, "Deposits")),
      activity, announce),
    user.registered ? sendPanel(user) : null);

  // Live: a new deposit for this account reloads balances and adds the row on top.
  const onDeposit = async (d) => {
    if (gen !== pageGen || d.user_id !== user.id) return;
    try {
      const fresh = await api(`/api/users/${encodeURIComponent(user.id)}`);
      if (gen !== pageGen) return;
      renderBalances(fresh.balances);
      renderActivity(fresh.deposits);
      const row = activity.querySelector(`tr[data-tx="${CSS.escape(`${d.tx_hash}/${d.event_index}`)}"]`);
      if (row) {
        row.classList.add("new");
        requestAnimationFrame(() => setTimeout(() => row.classList.add("settled"), 50));
      }
      announce.textContent = `Deposit: ${d.display} ${d.asset.code}, ${stateWords[d.state] || d.state}.`;
    } catch { /* the next reconnect reloads the page data */ }
  };
  live.handlers.add(onDeposit);
  cleanup = () => live.handlers.delete(onDeposit);
}

async function ops(gen) {
  setNav("ops");
  document.title = "Operator, Manivard demo exchange";
  const body = h("div");
  main.replaceChildren(
    h("div", { class: "page-head" },
      h("h1", {}, "Operator"),
      liveLabel(),
      h("span", { class: "break", "aria-hidden": "true" }),
      h("p", { class: "lede" }, "Deposits waiting for a person, newest first: held, quarantined, unattributed or failed. Quarantined deposits can be refunded to their sender.")),
    body);

  const stop = loading(body, "Loading deposits that need a person…");
  let list;
  try {
    list = await api("/api/deposits");
  } catch (err) {
    stop();
    if (gen === pageGen) body.replaceChildren(errorBox(err, () => route()));
    return;
  }
  stop();
  if (gen !== pageGen) return;

  const table = h("div");
  const render = () => {
    table.replaceChildren(list.length
      ? activityTable(list, { showAccount: true, refund: true })
      : h("p", { class: "empty" }, "Nothing is waiting. Held, quarantined and unattributed deposits appear here."));
  };
  render();
  body.replaceChildren(
    h("section", { class: "panel", "aria-labelledby": "q-h" },
      h("div", { class: "head" }, h("h2", { id: "q-h" }, "Waiting for a person")),
      table,
      h("p", { class: "notice" },
        "Refunding from this page is not connected yet. Each row has the exact contract call to run with the admin key; ",
        "the contract refuses a second refund of the same deposit.")),
    h("section", { class: "panel", "aria-labelledby": "c-h" },
      h("div", { class: "head" }, h("h2", { id: "c-h" }, "Deposit contract")),
      h("p", { class: "notice" },
        h("a", { href: config.contract_url, class: "mono", rel: "noopener", target: "_blank" }, config.contract),
        ". Its sweep moves allow-listed assets to the treasury and refuses the rest. Sweeping from this page is not connected yet.")));

  const onDeposit = (d) => {
    if (gen !== pageGen) return;
    list = list.filter((x) => x.id !== d.id);
    if (waitingStates.includes(d.state)) list.unshift(d);
    render();
  };
  live.handlers.add(onDeposit);
  cleanup = () => live.handlers.delete(onDeposit);
}

// ---------- routing ----------

let cleanup = null;

function route() {
  if (cleanup) { cleanup(); cleanup = null; }
  const gen = ++pageGen;
  const path = location.pathname;
  let m;
  if (path === "/ops") return ops(gen);
  if ((m = path.match(/^\/u\/([^/]+)$/))) return account(gen, decodeURIComponent(m[1]));
  return home(gen);
}

function go(path) {
  history.pushState(null, "", path);
  route();
  main.focus();
}

document.addEventListener("click", (e) => {
  const a = e.target.closest("a");
  if (!a || a.target || a.origin !== location.origin || e.metaKey || e.ctrlKey || e.shiftKey || e.button !== 0) return;
  if (a.pathname === "/" || a.pathname === "/ops" || /^\/u\/[^/]+$/.test(a.pathname)) {
    e.preventDefault();
    go(a.pathname);
  }
});
window.addEventListener("popstate", route);

(async function start() {
  try {
    config = await api("/api/config");
  } catch (err) {
    main.replaceChildren(errorBox(err, () => location.reload()));
    return;
  }
  document.getElementById("network").textContent = `Stellar ${config.network}`;
  document.getElementById("foot").replaceChildren(h("div", { class: "inner" },
    h("span", {}, "Manivard demo exchange on Stellar testnet. No real money."),
    h("span", {}, "Deposit contract ",
      h("a", { href: config.contract_url, class: "mono", rel: "noopener", target: "_blank" }, short(config.contract, 8, 4)))));
  connectLive();
  route();
})();
