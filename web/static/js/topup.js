// The demo top-up pages: open an account, see its W... address, send test funds.
import {
  state, h, mount, api, postJSON, short, status, depositStates, errorBox, loading, assetCell, command, copyButton,
  addressBlock, facts, liveLabel, onLive, debounce, go,
} from "./lib.js";
import { depositTable } from "./deposits.js";

// ---------- home ----------

export function home(c) {
  c.setNav("topup");
  c.setTitle("Top-up account");
  const config = state.config;
  const saved = localStorage.getItem("manivard.account");

  const openBtn = h("button", { type: "button", class: "btn primary" }, "Open a demo account");
  const openErr = h("div", { "aria-live": "polite" });
  openBtn.addEventListener("click", async () => {
    openBtn.disabled = true;
    mount(openErr);
    try {
      const u = await api("/api/users", { method: "POST" });
      localStorage.setItem("manivard.account", u.id);
      go(`/u/${u.id}`);
    } catch (err) {
      mount(openErr, errorBox(err));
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
      input.focus();
      return;
    }
    go(`/u/${v}`);
  });

  const allow = config.allow.map((a) => (a.issuer ? `${a.code} from ${short(a.issuer)}` : a.code)).join(" and ");

  mount(c.main,
    h("header", { class: "page-head" },
      h("h1", {}, "A Stellar deposit address for every account"),
      h("p", { class: "lede" },
        "This demo exchange runs on Stellar testnet. Each account gets its own W… address, so a deposit needs no memo. ",
        "Send testnet funds to it and the deposit shows up here a few seconds after its ledger closes.")),
    h("div", { class: "cols" },
      h("section", { class: "section", "aria-labelledby": "open-h" },
        h("h2", { id: "open-h" }, "Start"),
        h("div", { class: "actions" }, openBtn),
        openErr,
        h("p", { class: "step" }, "Or return to an account you opened before"),
        form, fieldErr),
      h("section", { class: "section", "aria-labelledby": "rules-h" },
        h("h2", { id: "rules-h" }, "What Umbra does with a deposit"),
        h("dl", { class: "facts" },
          h("dt", {}, status(depositStates, "credited")), h("dd", {}, `${allow}.`),
          h("dt", {}, status(depositStates, "quarantined")),
          h("dd", {}, "A USDC from any other issuer, or any asset whose issuer can claw it back or freeze it."),
          h("dt", {}, status(depositStates, "held")),
          h("dd", {}, "Anything Umbra cannot check. It never credits what it cannot check.")))));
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
      m.StellarWalletsKit.init({ modules, network: state.config.network_passphrase });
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
          h("span", { class: "muted" }, found[i] ? (mod.productId === "albedo" ? "Runs in a browser window" : "Found") : "Not installed")),
        action));
    });
    dialog.addEventListener("close", () => {
      dialog.remove();
      if (!settled) reject({ code: -1, message: "Closed" });
    });
    document.body.append(dialog);
    dialog.showModal();
    const firstUse = list.querySelector("button");
    if (firstUse) firstUse.focus();
  });
}

// Wallets Kit rejects with {code, message} objects, not Errors.
function walletMessage(err) {
  if (err && err.code === -1) return "Cancelled. Nothing was sent.";
  return (err && err.message) || String(err);
}

function txAnchor(tx) {
  return h("a", { href: tx.tx_url, class: "mono", rel: "noopener", target: "_blank" }, short(tx.tx_hash, 8, 4));
}

function walletForm(user) {
  const config = state.config;
  const assets = config.allow.filter((a) => a.sac);
  if (!config.wallet || !assets.length) return null;
  const defaults = { XLM: "5", USDC: "1" };

  const select = h("select", { id: "pay-asset" }, assets.map((a) => h("option", { value: a.sac }, a.code)));
  const amount = h("input", { type: "text", id: "pay-amount", inputmode: "decimal", autocomplete: "off",
    value: defaults[assets[0].code] || "1" });
  let edited = false;
  amount.addEventListener("input", () => { edited = true; });
  select.addEventListener("change", () => {
    const a = assets.find((x) => x.sac === select.value);
    if (!edited) amount.value = defaults[a.code] || "1";
  });
  const send = h("button", { type: "submit", class: "btn primary" }, "Choose a wallet and send");
  const out = h("div", { class: "pay-status", "aria-live": "polite" });

  const say = (...parts) => mount(out, h("p", {}, ...parts));
  const fail = (msg, tx) => mount(out, h("p", { class: "field-error", role: "alert" }, msg,
    tx ? [" Transaction: ", txAnchor(tx), "."] : null));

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
      const built = await postJSON("/api/pay/build", { from: address, asset_contract: select.value, user_id: user.id, amount: amount.value.trim() });
      say("Confirm the transfer in your wallet.");
      const { signedTxXdr } = await kit.signTransaction(built.xdr, { address, networkPassphrase: built.network_passphrase });
      say("Sending to Stellar testnet…");
      const sent = await postJSON("/api/pay/submit", { xdr: signedTxXdr });
      say(`Sent ${amount.value.trim()} ${code} in transaction `, txAnchor(sent),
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
    out,
  ];
}

// Sends from Manivard's own demo issuers: a visitor holds none of these assets, so the
// server sends them, and the deposit list shows what Umbra did and why.
function demoBlock(user) {
  const config = state.config;
  if (!config.demo || !config.demo.length) return null;
  const out = h("div", { class: "pay-status", "aria-live": "polite" });
  const buttons = config.demo.map((a) => {
    const lookalike = config.allow.some((x) => x.code === a.code && x.issuer !== a.issuer);
    const label = lookalike ? `Send ${a.display} look-alike ${a.code}` : `Send ${a.display} ${a.code}`;
    const btn = h("button", { type: "button", class: "btn" }, label);
    btn.addEventListener("click", async () => {
      for (const b of buttons) b.disabled = true;
      mount(out, h("p", {}, `Sending ${a.display} ${a.code} from issuer ${short(a.issuer)}…`));
      try {
        const sent = await postJSON("/api/demo/send", { user_id: user.id, code: a.code });
        mount(out, h("p", {}, "Sent in transaction ", txAnchor(sent),
          sent.error ? `. ${sent.error}` : ". Umbra's decision and reason show in Deposits when the watcher reads it."));
      } catch (err) {
        mount(out, h("p", { class: "field-error", role: "alert" }, err.message,
          err.body && err.body.tx_hash ? [" Transaction: ", txAnchor(err.body), "."] : null));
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
    out,
  ];
}

function sendSection(user) {
  const config = state.config;
  const xlm = config.allow.find((a) => a.id === "native");
  const usdc = config.allow.find((a) => a.code === "USDC");
  const cmd = (sac, amount) =>
    `stellar contract invoke --network testnet --source YOUR_KEY --id ${sac} -- \\\n  transfer --from YOUR_KEY --to ${user.address} --amount ${amount}`;
  return h("section", { class: "section", "aria-labelledby": "send-h" },
    h("h2", { id: "send-h" }, "Send test funds"),
    h("p", { class: "notice" },
      "Any testnet wallet or the Stellar CLI can pay this address. For a funded testnet account, use ",
      h("a", { href: "https://lab.stellar.org/account/fund", rel: "noopener", target: "_blank" }, "Stellar Lab"),
      " for XLM, or the ",
      h("a", { href: "https://faucet.sozu.capital/", rel: "noopener", target: "_blank" }, "Sozu faucet"),
      " for USDC.",
      usdc ? ` Umbra credits USDC only from issuer ${short(usdc.issuer)}; that is Circle's testnet issuer, which the Sozu faucet pays out.` : ""),
    walletForm(user),
    demoBlock(user),
    h("details", {},
      h("summary", {}, "Send with the Stellar CLI"),
      usdc ? [h("p", { class: "step" }, "1 USDC"), command(cmd(usdc.sac, 10000000))] : null,
      xlm ? [h("p", { class: "step" }, "5 XLM"), command(cmd(xlm.sac, 50000000))] : null,
      h("p", { class: "notice" }, "YOUR_KEY is the name of a key in your stellar keys store. Amounts are in stroops: 10,000,000 is 1 unit.")));
}

// ---------- account ----------

export async function account(c, id) {
  const gen = c.gen;
  c.setNav("topup");
  c.setTitle(`Account ${id}`);
  const body = h("div");
  mount(c.main, h("header", { class: "page-head" }, h("h1", {}, `Account ${id}`), liveLabel()), body);

  const stop = loading(body, "Loading the account…");
  let user;
  try {
    user = await api(`/api/users/${encodeURIComponent(id)}`);
  } catch (err) {
    stop();
    if (gen !== state.gen) return;
    if (err.status === 404) {
      mount(body, h("p", { class: "empty" }, h("strong", {}, err.message),
        h("a", { href: "/" }, "Open a new account"), " or check the number."));
      return;
    }
    mount(body, errorBox(err, () => account(c, id)));
    return;
  }
  stop();
  if (gen !== state.gen) return;
  if (user.registered) localStorage.setItem("manivard.account", user.id);
  const config = state.config;

  const balances = h("div");
  const activity = h("div");
  const announce = h("p", { class: "visually-hidden", "aria-live": "polite" });

  const renderBalances = (list) => {
    if (!list.length) {
      mount(balances, h("p", { class: "empty" }, h("strong", {}, "Nothing credited yet"), "Credited deposits add up here."));
      return;
    }
    mount(balances, h("div", { class: "table-wrap" }, h("table", {},
      h("thead", {}, h("tr", {}, h("th", { scope: "col" }, "Asset"), h("th", { scope: "col", class: "num" }, "Balance"))),
      h("tbody", {}, list.map((b) => h("tr", {}, h("td", {}, assetCell(b.asset)), h("td", { class: "num" }, b.display)))))));
  };
  const renderActivity = (list) => {
    if (!list.length) {
      mount(activity, h("p", { class: "empty" }, h("strong", {}, "No deposits yet"),
        "Send testnet USDC or XLM to the address above; it appears here a few seconds after its ledger closes."));
      return;
    }
    mount(activity, depositTable(list));
  };
  renderBalances(user.balances);
  renderActivity(user.deposits);

  mount(body,
    user.registered ? null : h("p", { class: "banner" },
      `Account ${user.id} was never opened on this exchange, but its W… address below received deposits, so they are shown here. `,
      "To try the demo, ", h("a", { href: "/" }, "open your own account"), "."),
    h("div", { class: "cols" },
      h("section", { class: "section", "aria-labelledby": "addr-h" },
        h("h2", { id: "addr-h" }, "Deposit address"),
        h("div", { class: "card address-card" },
          h("div", {},
            addressBlock(user.address),
            h("div", { class: "toolbar" }, copyButton(user.address, "Copy address")),
            h("div", { style: "height:var(--space-4)" }),
            facts([
              ["Network", "Stellar testnet"],
              ["Memo", "None needed: the address carries the account number"],
              ["Contract", h("a", { href: config.contract_url, class: "mono", rel: "noopener", target: "_blank" }, short(config.contract, 8, 4))],
            ])),
          h("img", { class: "qr", src: `/api/qr?data=${encodeURIComponent(user.address)}`, width: 168, height: 168,
            alt: `QR code of the deposit address ${user.address}` }))),
      h("section", { class: "section", "aria-labelledby": "bal-h" }, h("h2", { id: "bal-h" }, "Balances"), balances)),
    h("section", { class: "section", "aria-labelledby": "act-h" }, h("h2", { id: "act-h" }, "Deposits"), activity, announce),
    user.registered ? sendSection(user) : null);

  const refresh = debounce(async () => {
    try {
      const fresh = await api(`/api/users/${encodeURIComponent(user.id)}`);
      if (gen !== state.gen) return;
      renderBalances(fresh.balances);
      renderActivity(fresh.deposits);
    } catch { /* the next reconnect reloads the page data */ }
  }, 250);
  onLive(gen, (d) => {
    if (d.user_id !== user.id) return;
    announce.textContent = `Deposit: ${d.display} ${d.asset.code}, ${(depositStates[d.state] || [d.state])[0]}.`;
    refresh();
  });
}
