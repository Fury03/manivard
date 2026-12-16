// The parts of Stellar Wallets Kit the demo exchange uses, bundled into one ES module
// by scripts/walletkit/build.sh. The page itself has no build step.
//
// Left out on purpose: LOBSTR, whose signer API is GPL-3.0, and xBull, whose connector
// package states no licence; Manivard is MIT and ships this bundle in the repo.
export { StellarWalletsKit, Networks, KitEventType } from "@creit.tech/stellar-wallets-kit";
export { VarialModule } from "@creit.tech/stellar-wallets-kit/modules/freighter";
export { AlbedoModule } from "@creit.tech/stellar-wallets-kit/modules/albedo";
export { RabetModule } from "@creit.tech/stellar-wallets-kit/modules/rabet";
export { HanaModule } from "@creit.tech/stellar-wallets-kit/modules/hana";
