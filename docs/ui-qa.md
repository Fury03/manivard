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

### Not checked

- A real phone (only Chromium's touch emulation), and Safari or Firefox.
- A send from a real wallet extension. The kit's Hana module was driven with a stand-in that signs with the Stellar
  CLI; Freighter, LOBSTR, Albedo and Rabet were only checked for "not installed" detection.
- A screen reader (axe and the keyboard pass are not a substitute).
- Lighthouse on a hosted build over a real network (M9 hosting).
