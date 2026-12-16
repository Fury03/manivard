#![no_std]
//! Manivard deposit contract.
//!
//! Users deposit by sending a token to their own `W...` address: this contract's id plus
//! their user id (CAP-84). A SAC transfer to a contract does not call it, so there is no
//! receive hook; the watcher sees deposits through SAC `transfer` events. This contract
//! only holds the funds and lets the admin move them:
//!
//! - `sweep` moves the whole balance of each clean asset to a treasury in one call. An
//!   asset is clean if the admin allow-listed it, or if Assay's on-chain registry has a
//!   fresh attestation for it with low severity and no freeze or clawback power. Any
//!   other asset is skipped and the refusal is emitted as an event.
//! - `refund` returns a deposit to its sender, at most once per deposit reference.

mod registry;

use registry::{RegistryClient, Safety, REFUSED_MECHANICS};
use soroban_sdk::{
    contract, contracterror, contractevent, contractimpl, contracttype, panic_with_error, token,
    Address, BytesN, Env, Vec,
};

/// Most assets one `sweep` call takes, to keep it inside the transaction limits.
pub const MAX_SWEEP_ASSETS: u32 = 10;

const DAY_LEDGERS: u32 = 17_280;
const INSTANCE_BUMP: u32 = 30 * DAY_LEDGERS;
const INSTANCE_THRESHOLD: u32 = INSTANCE_BUMP - DAY_LEDGERS;
/// Refund markers must outlive any retry of the same refund; a year is far beyond that.
const REFUND_BUMP: u32 = 365 * DAY_LEDGERS;
const REFUND_THRESHOLD: u32 = REFUND_BUMP - 30 * DAY_LEDGERS;

#[contracterror]
#[derive(Copy, Clone, Debug, Eq, PartialEq, PartialOrd, Ord)]
#[repr(u32)]
pub enum Error {
    NotInitialized = 1,
    InvalidAmount = 2,
    AlreadyRefunded = 3,
    TooManyAssets = 4,
}

/// Why `sweep` left an asset where it was.
#[contracttype]
#[derive(Copy, Clone, Debug, Eq, PartialEq)]
#[repr(u32)]
pub enum Refusal {
    /// The registry call failed. Fail closed.
    RegistryUnavailable = 1,
    /// Assay has no attestation for the asset: unknown is not safe.
    NotAttested = 2,
    /// The attestation is older than `max_age_secs`.
    Stale = 3,
    /// Severity above `max_severity`.
    SeverityTooHigh = 4,
    /// The issuer can freeze or claw back balances.
    IssuerCanTakeIt = 5,
}

#[contracttype]
#[derive(Clone, Debug, Eq, PartialEq)]
pub enum Outcome {
    Swept(i128),
    Empty,
    Refused(Refusal),
}

#[contracttype]
#[derive(Clone, Debug, Eq, PartialEq)]
pub struct Config {
    pub admin: Address,
    /// Assay's safety registry (testnet: `CBK4FBIH...XQ73`).
    pub registry: Address,
    pub max_severity: u32,
    /// Oldest attestation accepted, in seconds. 0 turns the age check off.
    pub max_age_secs: u64,
}

#[contracttype]
enum DataKey {
    Config,
    Allowed(Address),
    Refunded(BytesN<32>),
}

#[contractevent(topics = ["swept"])]
pub struct Swept {
    #[topic]
    pub asset: Address,
    #[topic]
    pub treasury: Address,
    pub amount: i128,
}

#[contractevent(topics = ["sweep_refused"])]
pub struct SweepRefused {
    #[topic]
    pub asset: Address,
    pub reason: Refusal,
}

#[contractevent(topics = ["refunded"])]
pub struct Refunded {
    #[topic]
    pub asset: Address,
    #[topic]
    pub to: Address,
    pub amount: i128,
    pub deposit_ref: BytesN<32>,
}

#[contractevent(topics = ["allow"])]
pub struct AllowChanged {
    #[topic]
    pub asset: Address,
    pub allowed: bool,
}

#[contract]
pub struct Deposit;

#[contractimpl]
impl Deposit {
    pub fn __constructor(
        env: Env,
        admin: Address,
        registry: Address,
        max_severity: u32,
        max_age_secs: u64,
    ) {
        let config = Config {
            admin,
            registry,
            max_severity,
            max_age_secs,
        };
        env.storage().instance().set(&DataKey::Config, &config);
    }

    pub fn config(env: Env) -> Config {
        load_config(&env)
    }

    pub fn admin(env: Env) -> Address {
        load_config(&env).admin
    }

    /// Balance this contract holds of `token`, across every `W...` address.
    pub fn balance(env: Env, token: Address) -> i128 {
        token::TokenClient::new(&env, &token).balance(&env.current_contract_address())
    }

    pub fn is_allowed(env: Env, asset: Address) -> bool {
        is_allowed(&env, &asset)
    }

    /// Allow-list an asset the admin has checked by hand, such as a regulated stablecoin
    /// whose issuer keeps freeze powers for compliance. Sweeps skip the registry for it.
    pub fn allow(env: Env, asset: Address) {
        require_admin(&env);
        env.storage()
            .persistent()
            .set(&DataKey::Allowed(asset.clone()), &());
        AllowChanged {
            asset,
            allowed: true,
        }
        .publish(&env);
    }

    pub fn disallow(env: Env, asset: Address) {
        require_admin(&env);
        env.storage()
            .persistent()
            .remove(&DataKey::Allowed(asset.clone()));
        AllowChanged {
            asset,
            allowed: false,
        }
        .publish(&env);
    }

    /// Checks `asset` against the allow list and the registry without moving anything.
    pub fn check(env: Env, asset: Address) -> Option<Refusal> {
        let config = load_config(&env);
        refusal(&env, &config, &asset)
    }

    /// Moves the full balance of every clean asset in `assets` to `treasury`, and leaves
    /// the rest. Returns one outcome per asset, in order.
    pub fn sweep(env: Env, assets: Vec<Address>, treasury: Address) -> Vec<Outcome> {
        let config = require_admin(&env);
        if assets.len() > MAX_SWEEP_ASSETS {
            panic_with_error!(&env, Error::TooManyAssets);
        }
        let this = env.current_contract_address();
        let mut out = Vec::new(&env);
        for asset in assets.iter() {
            if let Some(reason) = refusal(&env, &config, &asset) {
                SweepRefused {
                    asset: asset.clone(),
                    reason,
                }
                .publish(&env);
                out.push_back(Outcome::Refused(reason));
                continue;
            }
            let client = token::TokenClient::new(&env, &asset);
            let amount = client.balance(&this);
            if amount <= 0 {
                out.push_back(Outcome::Empty);
                continue;
            }
            client.transfer(&this, &treasury, &amount);
            Swept {
                asset: asset.clone(),
                treasury: treasury.clone(),
                amount,
            }
            .publish(&env);
            out.push_back(Outcome::Swept(amount));
        }
        out
    }

    /// Sends `amount` of `asset` back to `to`, once per `deposit_ref`. The watcher derives
    /// `deposit_ref` from the deposit's transaction hash and event index, so a retried
    /// refund of the same deposit fails instead of paying twice.
    pub fn refund(
        env: Env,
        asset: Address,
        to: Address,
        amount: i128,
        deposit_ref: BytesN<32>,
    ) -> Result<(), Error> {
        require_admin(&env);
        if amount <= 0 {
            return Err(Error::InvalidAmount);
        }
        let key = DataKey::Refunded(deposit_ref.clone());
        if env.storage().persistent().has(&key) {
            return Err(Error::AlreadyRefunded);
        }
        env.storage().persistent().set(&key, &());
        env.storage()
            .persistent()
            .extend_ttl(&key, REFUND_THRESHOLD, REFUND_BUMP);
        token::TokenClient::new(&env, &asset).transfer(
            &env.current_contract_address(),
            &to,
            &amount,
        );
        Refunded {
            asset,
            to,
            amount,
            deposit_ref,
        }
        .publish(&env);
        Ok(())
    }

    pub fn is_refunded(env: Env, deposit_ref: BytesN<32>) -> bool {
        env.storage()
            .persistent()
            .has(&DataKey::Refunded(deposit_ref))
    }
}

fn load_config(env: &Env) -> Config {
    let config = env
        .storage()
        .instance()
        .get(&DataKey::Config)
        .unwrap_or_else(|| panic_with_error!(env, Error::NotInitialized));
    env.storage()
        .instance()
        .extend_ttl(INSTANCE_THRESHOLD, INSTANCE_BUMP);
    config
}

fn require_admin(env: &Env) -> Config {
    let config = load_config(env);
    config.admin.require_auth();
    config
}

fn is_allowed(env: &Env, asset: &Address) -> bool {
    env.storage()
        .persistent()
        .has(&DataKey::Allowed(asset.clone()))
}

/// `None` means the asset may be swept. Every error path refuses.
fn refusal(env: &Env, config: &Config, asset: &Address) -> Option<Refusal> {
    if is_allowed(env, asset) {
        return None;
    }
    let safety: Safety = match RegistryClient::new(env, &config.registry).try_get_safety(asset) {
        Ok(Ok(Some(safety))) => safety,
        Ok(Ok(None)) => return Some(Refusal::NotAttested),
        _ => return Some(Refusal::RegistryUnavailable),
    };
    let age = env.ledger().timestamp().saturating_sub(safety.attested_at);
    if config.max_age_secs != 0 && age > config.max_age_secs {
        return Some(Refusal::Stale);
    }
    if safety.severity > config.max_severity {
        return Some(Refusal::SeverityTooHigh);
    }
    if safety.flags & REFUSED_MECHANICS != 0 {
        return Some(Refusal::IssuerCanTakeIt);
    }
    None
}

#[cfg(any(test, feature = "testutils"))]
pub mod model;

#[cfg(test)]
mod test;
