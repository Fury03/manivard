// The parts of Stellar Wallets Kit the demo exchange uses, bundled into one ES module
// by scripts/walletkit/build.sh. The page itself has no build step.
//
// LOBSTR is built into its own file (entry-lobstr.js) because its signer library is GPL-3.0.
// Left out: xBull, whose connector package states no licence.
export { StellarWalletsKit, Networks, KitEventType } from "@creit.tech/stellar-wallets-kit";
export { VarialModule } from "@creit.tech/stellar-wallets-kit/modules/freighter";
export { AlbedoModule } from "@creit.tech/stellar-wallets-kit/modules/albedo";
export { RabetModule } from "@creit.tech/stellar-wallets-kit/modules/rabet";
export { HanaModule } from "@creit.tech/stellar-wallets-kit/modules/hana";
