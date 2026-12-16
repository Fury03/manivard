# Credits

Third-party code shipped with the demo exchange UI. Both files are built by `scripts/walletkit/build.sh`.

- **Stellar Wallets Kit** 2.8.0, MIT, Creit Technologies LLP (https://github.com/Creit-Tech/Stellar-Wallets-Kit).
  `static/vendor/stellar-wallets-kit.js` holds the kit with its Varial (Freighter), Albedo, Rabet and Hana modules,
  and contains @albedo-link/intent (MIT), @stellar/freighter-api (Apache-2.0), preact, @preact/signals, @twind/*
  and style-vendorizer (MIT), and htm (Apache-2.0). Licence texts: `static/vendor/stellar-wallets-kit.LICENSES.txt`.
- **LOBSTR module**: `static/vendor/stellar-wallets-kit-lobstr.js` holds the kit's LOBSTR module and
  @lobstrco/signer-extension-api 2.0.0, which is **GPL-3.0**. It is a separate file so that the GPL code is not
  mixed into the MIT bundle; it is offered under GPL-3.0. Licence texts:
  `static/vendor/stellar-wallets-kit-lobstr.LICENSES.txt`.

## Fonts (self-hosted, latin subset, woff2, from the @fontsource npm packages)

- **Geist** (400, 600) and **Geist Mono** (400), (C) 2023 Vercel, in collaboration with basement.studio, SIL Open Font
  License 1.1. Licence: `static/fonts/LICENSE-Geist.txt`. Used for text, numbers, addresses and hashes.
- **Instrument Serif** (400), (C) 2022 The Instrument Serif Project Authors, SIL Open Font License 1.1. Licence:
  `static/fonts/LICENSE-InstrumentSerif.txt`. Used for page titles only.

## Icons

- **Lucide** (lucide-static), ISC licence, (C) 2026 Lucide Icons and Contributors: the ten glyphs in
  `static/js/lib.js` (arrow-down-to-line, file-text, webhook, refresh-cw, wallet, copy, check, external-link, x,
  chevron-left), inlined as SVG paths. Licence: `static/LICENSE-Lucide.txt`.

The favicon (`static/favicon.svg`) was drawn for Manivard. No photos are used.
