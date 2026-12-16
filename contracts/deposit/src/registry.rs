//! The one call this contract makes into Assay's safety registry.
//!
//! Assay ships this interface as the `assay-gate` crate, but that crate builds on
//! soroban-sdk 29 and this contract on 30, and one contract cannot link both. So the
//! call is declared here from Assay's published ABI instead: `get_safety(asset)` and the
//! `Safety` value as the deployed testnet registry returns it
//! (`CBK4FBIHMDTXCUPE4E3ZDVSFJSCY5FJETTKNIQPN4LFJIKKIBLKIXQ73`). See
//! https://github.com/use-assay/Assay/blob/main/docs/integrating.md.

use soroban_sdk::{contractclient, contracttype, Address, BytesN, Env};

/// Flag bits from Assay's ABI: the issuer can freeze balances, and can claw them back.
pub const MECH_AUTH_REVOCABLE: u32 = 1 << 1;
pub const MECH_CLAWBACK_ENABLED: u32 = 1 << 2;
/// Powers a custodial balance cannot survive. Assets whose issuer holds one for
/// compliance reasons go on the contract's allow list instead.
pub const REFUSED_MECHANICS: u32 = MECH_AUTH_REVOCABLE | MECH_CLAWBACK_ENABLED;

/// The attestation as the deployed registry returns it. Field names and types must match
/// exactly, or decoding the return value fails (and `sweep` refuses the asset).
#[contracttype]
#[derive(Clone, Debug, Eq, PartialEq)]
pub struct Safety {
    pub severity: u32,
    pub flags: u32,
    pub evidence_hash: BytesN<32>,
    pub attested_at: u64,
}

#[allow(dead_code)]
#[contractclient(name = "RegistryClient")]
pub trait Registry {
    fn get_safety(env: Env, asset: Address) -> Option<Safety>;
}
