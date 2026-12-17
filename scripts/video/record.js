// Records a silent screen video of one demo case on the hosted pair (or any pair) with Playwright's Chromium, so a
// narrator can talk over it. The browser does what a person would; the on-chain steps use the same Stellar CLI
// commands as scripts/demo-*.sh. Small captions on screen say what is happening.
//
//   node scripts/video/record.js 1|2|3 [outdir]
//
// Needs: node with playwright, the stellar CLI with the keys the demo scripts use (mv-sender, mv-admin, mv-trap-issuer),
// and for case 2 MANIVARD_OPERATOR_TOKEN. MANIVARD_URL and SHOP_URL default to the hosted demo.
const { chromium } = require('playwright');
const { spawnSync } = require('node:child_process');
const fs = require('node:fs');
const path = require('node:path');

const MV = (process.env.MANIVARD_URL || 'https://manivard.fly.dev').replace(/\/$/, '');
const SHOP = (process.env.SHOP_URL || 'https://kettle-and-kiln.fly.dev').replace(/\/$/, '');
const SENDER = process.env.DEMO_SENDER || 'mv-sender';
const ADMIN = process.env.DEMO_ADMIN || 'mv-admin';
const TRAP_ISSUER = process.env.TRAP_ISSUER || 'mv-trap-issuer';
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

// The Stellar CLI prints the explorer link on stderr, so both streams are kept.
const sh = (args) => {
  const r = spawnSync('stellar', args, { encoding: 'utf8' });
  if (r.status !== 0) throw new Error(`stellar ${args.slice(0, 3).join(' ')} failed: ${(r.stderr || '').slice(0, 300)}`);
  return (r.stdout || '') + (r.stderr || '');
};
const txOf = (out) => (out.match(/tx\/([0-9a-f]{64})/) || [])[1];

const marks = [];
let t0 = Date.now();
async function cap(page, text) {
  marks.push({ t: Math.round((Date.now() - t0) / 100) / 10, text });
  await page.evaluate((t) => {
    try { sessionStorage.setItem('__cap', t); } catch (e) { /* ignore */ }
    let el = document.getElementById('__cap');
    if (!el) { el = document.createElement('div'); el.id = '__cap'; document.body.appendChild(el); }
    el.style.cssText = 'position:fixed;left:50%;bottom:22px;transform:translateX(-50%);max-width:70%;padding:10px 18px;' +
      'background:#151412;color:#f5f3ee;font:500 17px/24px system-ui,sans-serif;border-radius:6px;z-index:2147483647;text-align:center';
    el.textContent = t;
  }, text);
}

async function open(browser) {
  const dir = process.argv[3] || path.join(process.cwd(), 'video-out');
  fs.mkdirSync(dir, { recursive: true });
  const ctx = await browser.newContext({ viewport: { width: 1280, height: 720 }, recordVideo: { dir, size: { width: 1280, height: 720 } } });
  await ctx.addInitScript(() => {
    document.addEventListener('DOMContentLoaded', () => {
      let t; try { t = sessionStorage.getItem('__cap'); } catch (e) { return; }
      if (!t) return;
      const el = document.createElement('div'); el.id = '__cap';
      el.style.cssText = 'position:fixed;left:50%;bottom:22px;transform:translateX(-50%);max-width:70%;padding:10px 18px;' +
        'background:#151412;color:#f5f3ee;font:500 17px/24px system-ui,sans-serif;border-radius:6px;z-index:2147483647;text-align:center';
      el.textContent = t; document.body.appendChild(el);
    });
  });
  const page = await ctx.newPage();
  t0 = Date.now();
  return { ctx, page, dir };
}

async function go(page, url, caption, hold = 2500) {
  // The pay page reloads itself when the order's status changes; a navigation of ours can be cut off by that one.
  for (let i = 0; i < 3; i++) {
    try { await page.goto(url, { waitUntil: 'load' }); break; } catch (e) { if (i === 2) throw e; await sleep(1500); }
  }
  await page.waitForLoadState('load');
  if (caption) await cap(page, caption);
  await sleep(hold);
}

async function placeOrder(page, caption) {
  await go(page, `${SHOP}/login`, 'Signing in to the demo shop as the demo buyer', 1200);
  await page.fill('input[name=email]', 'buyer@kettle-and-kiln.example');
  await page.fill('input[name=password]', 'kettle-demo');
  await Promise.all([page.waitForNavigation(), page.click('form[action="/login"] button[type=submit]')]);
  await go(page, `${SHOP}/p/matchbox-set`, caption || 'A product from one of the shop\'s sellers', 2500);
  await Promise.all([page.waitForNavigation(), page.click('form[action="/cart/add"] button[type=submit]')]);
  await cap(page, 'In the cart'); await sleep(1800);
  await go(page, `${SHOP}/checkout`, 'Checkout: one order, one payment', 1200);
  await page.fill('#name', 'Demo Buyer'); await page.fill('#email', 'buyer@kettle-and-kiln.example');
  await page.fill('#line1', '1 Demo Street'); await page.fill('#city', 'Lagos'); await page.fill('#postcode', '100001'); await page.fill('#country', 'Nigeria');
  await sleep(800);
  await Promise.all([page.waitForURL(/\/pay\/KK-/, { timeout: 90000 }), page.click('main form button[type=submit]')]);
  const order = page.url().split('/pay/')[1].split(/[?#]/)[0];
  await cap(page, `Order ${order}: the shop asked Manivard for a payment address`); await sleep(3500);
  const st = await (await page.request.get(`${SHOP}/pay/${order}/status`)).json();
  return { order, address: st.address, intent: st.intent_id, amount: st.amount };
}

async function sacOf(code) {
  const cfg = await (await fetch(`${MV}/api/config`)).json();
  const a = cfg.allow.find((x) => x.id === code || x.code === code) || cfg.allow[0];
  return { sac: a.sac, contract: cfg.contract || cfg.contract_id };
}

async function status(page, order) {
  const r = await page.request.get(`${SHOP}/pay/${order}/status`);
  const t = await r.text();
  try { const j = JSON.parse(t); status.last = j; return j; } catch (e) { status.last = t.slice(0, 120); return {}; }
}

async function waitFor(fn, what, secs = 150) {
  const end = Date.now() + secs * 1000;
  while (Date.now() < end) { const v = await fn(); if (v) return v; await sleep(2500); }
  throw new Error(`timed out waiting for ${what}`);
}

const depositFor = async (intent) => waitFor(async () => {
  const all = await (await fetch(`${MV}/api/deposits?state=all`)).json();
  return all.find((d) => d.intent_id === intent);
}, 'the deposit');

async function case1(b) {
  const { ctx, page } = await open(b);
  const o = await placeOrder(page);
  await cap(page, `Its own deposit address: ${o.address.slice(0, 12)}…${o.address.slice(-6)}`); await sleep(3500);
  const { sac } = await sacOf('native');
  const out = sh(['contract', 'invoke', '--network', 'testnet', '--source', SENDER, '--id', sac, '--', 'transfer', '--from', SENDER, '--to', o.address, '--amount', String(Math.round(parseFloat(o.amount) * 1e7))]);
  const tx = txOf(out);
  await cap(page, 'Paying it from a testnet account'); await sleep(2500);
  await waitFor(async () => (await status(page, o.order)).status === 'paid', 'the order to be paid');
  await go(page, page.url(), null, 0); await cap(page, `Order ${o.order} is paid: Manivard told the shop with a signed webhook`); await sleep(4000);
  const d = await depositFor(o.intent);
  await go(page, `${MV}/ops/deposits/${d.id}`, 'In the console: the deposit, its decision record and its journal lines', 7000);
  await page.mouse.wheel(0, 500); await sleep(3500);
  return { ctx, page, summary: { case: 1, order: o.order, tx } };
}

async function case2(b) {
  const token = process.env.MANIVARD_OPERATOR_TOKEN;
  if (!token) throw new Error('case 2 needs MANIVARD_OPERATOR_TOKEN');
  const { ctx, page } = await open(b);
  const o = await placeOrder(page, 'An order that will be paid with an asset the issuer can claw back');
  const issuer = sh(['keys', 'address', TRAP_ISSUER]).match(/G[A-Z2-7]{55}/)[0];
  const trapSac = sh(['contract', 'id', 'asset', '--network', 'testnet', '--asset', `TRAP:${issuer}`]).match(/C[A-Z2-7]{55}/)[0];
  const out = sh(['contract', 'invoke', '--network', 'testnet', '--source', SENDER, '--id', trapSac, '--', 'transfer', '--from', SENDER, '--to', o.address, '--amount', '20000000']);
  const tx = txOf(out);
  await cap(page, 'Paying with TRAP, an asset whose issuer can claw back'); await sleep(2500);
  await waitFor(async () => { const s = await status(page, o.order); return s.flag === 'payment_review'; }, 'the order to go under review');
  await go(page, page.url(), null, 0); await cap(page, 'Umbra quarantined it: the order is under review, not paid'); await sleep(4500);
  const d = await depositFor(o.intent);
  await go(page, `${MV}/ops/deposits/${d.id}`, 'The decision record: policy version, evidence and the reason (issuer can claw back)', 8000);
  await page.mouse.wheel(0, 500); await sleep(3500);
  const { contract } = await sacOf('native');
  const rOut = sh(['contract', 'invoke', '--network', 'testnet', '--source', ADMIN, '--id', contract, '--', 'refund', '--asset', d.asset_contract, '--to', d.from, '--amount', String(d.amount), '--deposit_ref', d.deposit_ref]);
  const rtx = txOf(rOut);
  await cap(page, 'The operator refunds it on chain with the contract admin key'); await sleep(2500);
  const r = await fetch(`${MV}/v1/deposits/${d.id}/refund`, { method: 'POST', headers: { 'content-type': 'application/json', authorization: `Bearer ${token}` }, body: JSON.stringify({ operator: 'demo-video', refund_tx: rtx }) });
  if (!r.ok) throw new Error(`recording the refund failed: ${r.status}`);
  await go(page, page.url(), null, 0); await cap(page, 'Recorded in Manivard after it checked the transaction against the contract\'s own events'); await sleep(5000);
  await go(page, `${SHOP}/pay/${o.order}`, `The shop shows order ${o.order} as refunded`, 5000);
  return { ctx, page, summary: { case: 2, order: o.order, tx, refund: rtx } };
}

async function case3(b) {
  const { ctx, page } = await open(b);
  await fetch(`${SHOP}/demo/endpoint`, { method: 'POST', headers: { 'content-type': 'application/x-www-form-urlencoded' }, body: 'state=down' });
  const o = await placeOrder(page, 'The shop\'s webhook endpoint is switched off (it answers 503)');
  const { sac } = await sacOf('native');
  const out = sh(['contract', 'invoke', '--network', 'testnet', '--source', SENDER, '--id', sac, '--', 'transfer', '--from', SENDER, '--to', o.address, '--amount', String(Math.round(parseFloat(o.amount) * 1e7))]);
  const tx = txOf(out);
  await cap(page, 'Paying while the shop cannot be told'); await sleep(2500);
  const d = await depositFor(o.intent);
  await waitFor(async () => { const all = await (await fetch(`${MV}/api/deposits?state=all`)).json(); return all.find((x) => x.id === d.id && x.state === 'credited'); }, 'the credit');
  await go(page, `${MV}/ops/deposits/${d.id}`, 'Manivard credited it: a webhook failure never reverses a credit', 6000);
  await waitFor(async () => { const t = await (await fetch(`${MV}/v1/reconciliation-tasks?status=open`)).json(); return t.tasks.find((x) => x.type === 'webhook_delivery_failed' && x.deposit_id === d.id); }, 'the failed-delivery task');
  await go(page, `${MV}/ops/reconciliation?status=open`, 'The delivery gave up and Manivard opened a task', 6000);
  await go(page, `${SHOP}/pay/${o.order}`, 'Meanwhile the shop still shows the order unpaid', 4500);
  await fetch(`${SHOP}/demo/endpoint`, { method: 'POST', headers: { 'content-type': 'application/x-www-form-urlencoded' }, body: 'state=up' });
  await cap(page, 'The endpoint is back: the reconciler re-drives the delivery'); await sleep(2000);
  await fetch(`${MV}/v1/reconciliation/run`, { method: 'POST' });
  await waitFor(async () => (await status(page, o.order)).status === 'paid', 'the order to be paid after recovery');
  await go(page, page.url(), null, 0); await cap(page, `Order ${o.order} is paid after recovery`); await sleep(5000);
  for (let i = 0; i < 12; i++) await fetch(`${MV}/v1/reconciliation/run`, { method: 'POST' }).then(() => sleep(2000));
  await go(page, `${MV}/ops/reconciliation?status=open`, 'The task closed once the delivery succeeded', 5000);
  return { ctx, page, summary: { case: 3, order: o.order, tx } };
}

(async () => {
  const which = process.argv[2];
  const fn = { 1: case1, 2: case2, 3: case3 }[which];
  if (!fn) { console.error('usage: node record.js 1|2|3 [outdir]'); process.exit(2); }
  const b = await chromium.launch({ slowMo: 250 });
  let res;
  try { res = await fn(b); } catch (e) { console.error('FAILED:', e.message, JSON.stringify(status.last || null)); await b.close(); process.exit(1); }
  const v = await res.page.video().path();
  await res.ctx.close(); await b.close();
  const final = path.join(path.dirname(v), `case${which}.webm`);
  fs.renameSync(v, final);
  fs.writeFileSync(path.join(path.dirname(v), `case${which}.marks.json`), JSON.stringify(marks, null, 1));
  console.log(JSON.stringify({ ...res.summary, video: final }));
})();
