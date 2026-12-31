# UI QA

Results of the anti-ai-frontend-ui skill's QA checklist (`.claude/skills/anti-ai-frontend-ui/references/qa-checklist.md`).
Only what was observed is ticked; what was not checked is listed at the end. M10 repeats this on every screen the
later milestones add.

## Dec 16: demo exchange screens

Screens: home `/`, account `/u/{id}` (an opened account, 10003), an address that was never opened but received
deposits (`/u/3004`), a missing account (`/u/999`), operator `/ops`, and the wallet list dialog.
Run against `manivardd` on testnet with headless Chromium (Playwright) in a cloud container; the scripts are not in
the repo.

### 1. Viewports and the small-phone sweep

- Widths 320, 340, 360, 375, 390, 414, 430, 600, 820 (touch context: `hasTouch` and `isMobile`, so
  `pointer: coarse` matches) and 1040, 1440 (mouse), every screen: no sideways scroll anywhere.
- The skill's overflow audit flags one element on the account and operator pages: the wrapper of the deposits
  table, which bleeds into the panel padding on purpose (`margin: 0 calc(-1 * var(--space-5))`). Screenshots at 360
  and 1440 show nothing clipped.
- Screenshots at 360 and 1440 of every screen were looked at; long ids and reasons wrap inside their cells.

### 2. Touch

- Every button, select, input and link is at least 44 px tall at touch widths. Fixed on Dec 16: the footer's
  contract link was 15 px tall, and links in table cells and fact lists were too; on `pointer: coarse` they now get
  a 44 px hit area through padding offset by a negative margin, so the layout does not move.
- Inputs and the select are 16 px (were 15 px, which makes iOS Safari zoom on focus).
- The wallet list is a bottom sheet under 600 px (`max-height: 85dvh`, safe-area padding).
- No hover-only behaviour.

### 3. Keyboard and screen readers

- Tab order on `/`, the account page and `/ops`: "Skip to content" first, top to bottom, no jumps back up, a visible
  focus ring on every stop (8, 18 and 21 stops).
- Wallet list: the kit's own modal failed (focus stayed on the page, its wallet rows were not focusable, its two
  icon buttons had no names, Escape did nothing). Replaced on Dec 16 by a native `<dialog>`: focus opens on the first
  usable wallet, Tab stays in the dialog, Escape closes it with "Cancelled. Nothing was sent.", and focus returns
  to "Choose a wallet and send". A full send done with the keyboard alone worked at 1280 and at 390 px (touch)
  (testnet txs `6a48d40b…`, `e66124fb…`, `dc12363d…`, all credited to account 10003).
- One `h1` per screen; headings do not skip levels.
- The QR image has alt text with the address.
- axe-core 4 on every screen, light and dark colour scheme: no violations.
- Reduced motion: the only motion is the 2 s fade on a new deposit row, which is off under
  `prefers-reduced-motion: reduce`.

### 4. Behaviour

- Every internal link answers 200. The operator page linked to accounts 3002 to 3004, whose pages said "there is
  no account": those ids received deposits before the accounts table existed. Fixed on Dec 16: an id that was never
  opened but has deposits shows them under a note saying so, without the send panel; an id with neither is still a
  404.
- Wallet send, demo sends, copy buttons and live updates worked (README, "Demo exchange").
- Console: no errors or warnings on any screen except `/u/999`, where Chromium logs the API's 404 for the missing
  account ("Failed to load resource ... 404"). The 404 is the correct answer, so it is left as is.
- In this sandbox the browser could not reach `stellar.creit.tech`; with our own wallet list the kit's icons are
  no longer loaded at all.

### 5. Performance and release (Lighthouse 12, headless Chromium)

Scores after the fixes (performance, accessibility, best practices, SEO):

| Screen | Mobile | Desktop |
|---|---|---|
| `/` | 100, 100, 100, 100 | 100, 100, 100, 100 |
| `/u/10003` | 100, 100, 100, 100 | 100, 100, 100, 100 |
| `/ops` | 100, 100, 100, 100 | 100, 100, 100, 100 |
| `/u/3004` | 100, 100, 100, 100 | 100, 100, 100, 100 |
| `/u/999` | 100, 100, 96, 100 | 100, 100, 96, 100 |

Benchmark index 1176 to 1928 (a normal laptop is about 1000). Total blocking time 0 ms everywhere; largest
contentful paint 1.4 to 1.7 s on the mobile preset, 0.33 to 0.40 s on desktop. `/u/999` loses 4 best-practice
points for the logged 404 above.

Before the fixes, performance was 78 (desktop) and 94 (mobile) on the account page, all from layout shift (CLS
0.62 and 0.15): the page loads short, then a scrollbar appeared and moved everything sideways, and the footer
jumped as content arrived. Fixed with `scrollbar-gutter: stable` on `html` and `min-height: 100svh` on `main`; CLS
is now 0.000 on every screen.

- Metadata: `lang`, title per screen, description, Open Graph title, description and type, `theme-color` for light
  and dark, an SVG favicon drawn for Manivard (no download).
- No web fonts and no photos, so no font or image checks apply. Third-party code is credited in `web/CREDITS.md`.

### 6. Pages added on Dec 22 (Lighthouse 12, light and dark, headless Chromium, Dec 23)

Run against the local builds (the console embedded in `manivardd`, the shop on its own database), signed in as a buyer,
a seller and the admin, with the theme set to light and then to dark. Each page was run with Lighthouse's mobile preset
and its desktop preset, 36 runs on the shop and 8 on the console. Script: a Playwright browser driving Lighthouse's
Node API (not committed).

| Screens | Performance | Accessibility | Best practices | SEO |
|---|---|---|---|---|
| Shop, buyer: Saved items, Payments, Notifications, Questions, a product page with its questions | 100 | 100 | 100 | 100 |
| Shop, seller: Sales, Enquiries | 99 to 100 | 100 | 100 | 100 |
| Shop, admin: Accounts, Audit log | 100 | 100 | 100 | 100 |
| Console, mobile preset: Developers, deposit detail | 96 to 97 | 100 | 100 | 100 |
| Console, desktop preset: Developers, deposit detail (side panel) | 100 | 100 | 100 | 100 |

Findings from this run:

- The console's mobile performance score fell from 100 (Dec 17) to 96 or 97. The cause is the larger first load (more
  modules and a fourth stylesheet): largest contentful paint is 2.4 to 2.7 s on the mobile preset's throttled network,
  where it was 1.4 to 1.7 s. Layout shift is 0.000 to 0.017 and blocking time 0 ms. A `modulepreload` hint for every
  module was tried and made it worse (94 to 95), so it was not kept. The score is above the 95 target; it is not
  perfect and the home screen `/` and `/ops` measure the same (96).
- A first pass applied the mobile preset's throttling to the desktop viewport by mistake and scored the console 78;
  that was a mistake in the test setup, and the figures above use each preset's own throttling.
- Dark mode: every page above was loaded with the dark theme stored; the document's theme attribute was `dark` and the
  background resolved to the dark token on the three shop pages checked by script, and two screens (the shop's Sales
  page and the console's deposit panel) were looked at in screenshots: legible, bars and focus ring visible. Lighthouse's
  accessibility audit (which includes colour contrast) passed in dark on every page listed.

Not covered: the Payments page was only seen empty on the local build; the hosted pages were not run through Lighthouse
over a real network; no real phone.

### 7. Console errors and horizontal scroll across every reachable page (Chromium, Dec 23)

A script (Playwright, not committed) loaded every page it could reach by following same-origin links, up to 45 per
session: the console from `/`, and the shop anonymously and signed in as a buyer, a seller and the admin. Each session ran
at 320 x 700 (touch) and 1440 x 900, in light and in dark, on the local builds. It recorded every `console.error` and
`console.warning`, every uncaught page error, every response with status 400 or higher (except the favicon) and any page
wider than the viewport.

Result: 900 page loads, 0 console errors or warnings, 0 page errors, 0 failed responses, 0 pages with horizontal scroll.

Not covered: pages only reachable by submitting a form (checkout, disputes, a seller's product editor) were not visited
by this script; actions that change data were not clicked; the hosted builds were not crawled.

### 8. Response time of console actions (Chromium, local build, Dec 23)

For each action a script clicked the control and recorded the time until the page's DOM first changed (a loading state or
the content itself), using a `MutationObserver`:

| Action | First visible change |
|---|---|
| Navigate to Payment intents | 41.9 ms |
| Navigate to Deposits | 3.9 ms |
| Filter tab: Quarantined | 3.0 ms |
| Open a deposit in the side panel | 6.6 ms |
| Close the panel | 4.1 ms |
| Switch to dark | 2.5 ms |
| Collapse the sidebar | 2.2 ms |

All are under 100 ms on a local server. Over a real network the first change still happens before the API answers, because
the route renders its loading state first, but the time to the data itself was not measured. The shop's actions are
ordinary page loads (no optimistic state): on the hosted shop pages answered in about 0.2 s on Dec 23. Live updates: a new
deposit was recorded within about 1.5 s of its ledger closing, and its row appeared 8 ms after the CLI reported the
transaction confirmed (README, "Demo exchange"). The Refund action was not timed, because it needs the operator token and
a real transaction.

### Not checked

- A real phone (only Chromium's touch emulation), and Safari or Firefox.
- A send from a real LOBSTR, Albedo, Rabet or Hana extension. A real Freighter extension sent 68 XLM to a payment
  intent on the hosted demo on Dec 31 ([`bce25623…`](https://stellar.expert/explorer/testnet/tx/bce2562326c72395c6087a8e3f821c9137e662791c0158061194bffe62b044b9)); the other wallets were only checked for "not installed" detection.
- A screen reader (axe and the keyboard pass are not a substitute).
- Lighthouse on a hosted build over a real network (M9 hosting).
