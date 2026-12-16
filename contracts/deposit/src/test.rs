extern crate std;

use super::*;
use soroban_sdk::{
    contract, contractimpl, contracttype, symbol_short,
    testutils::{Address as _, Ledger, MockAuth, MockAuthInvoke},
    vec, Address, BytesN, Env, IntoVal, Symbol,
};

const NOW: u64 = 1_800_000_000;
const DAY: u64 = 86_400;

// ---------------------------------------------------------------------------
// Mock registries. Each stores the answer a test wants, keyed by asset.
// ---------------------------------------------------------------------------

#[contract]
struct MockRegistry;

#[contractimpl]
impl MockRegistry {
    pub fn set(env: Env, asset: Address, safety: Safety) {
        env.storage().instance().set(&asset, &safety);
    }

    pub fn get_safety(env: Env, asset: Address) -> Option<Safety> {
        env.storage().instance().get(&asset)
    }
}

#[contract]
struct PanickingRegistry;

#[contractimpl]
impl PanickingRegistry {
    pub fn get_safety(_env: Env, _asset: Address) -> Option<Safety> {
        panic!("registry is down")
    }
}

/// The registry source has a fifth field the deployed registry lacks. If the deployed one
/// is upgraded to it, the extra field is ignored and sweeps keep working.
#[contracttype]
#[derive(Clone)]
struct SafetyV2 {
    severity: u32,
    flags: u32,
    evidence_hash: BytesN<32>,
    attested_at: u64,
    preimage_version: u32,
}

#[contract]
struct NewerRegistry;

#[contractimpl]
impl NewerRegistry {
    pub fn get_safety(env: Env, _asset: Address) -> Option<SafetyV2> {
        Some(SafetyV2 {
            severity: 0,
            flags: 0,
            evidence_hash: BytesN::from_array(&env, &[0; 32]),
            attested_at: NOW,
            preimage_version: 1,
        })
    }
}

/// A registry whose answer lacks `flags`. Decoding must fail, never default the flags
/// to zero, or a clawback asset would read as clean.
#[contracttype]
#[derive(Clone)]
struct SafetyNoFlags {
    severity: u32,
    evidence_hash: BytesN<32>,
    attested_at: u64,
}

#[contract]
struct BrokenRegistry;

#[contractimpl]
impl BrokenRegistry {
    pub fn get_safety(env: Env, _asset: Address) -> Option<SafetyNoFlags> {
        Some(SafetyNoFlags {
            severity: 0,
            evidence_hash: BytesN::from_array(&env, &[0; 32]),
            attested_at: NOW,
        })
    }
}

// ---------------------------------------------------------------------------
// Setup
// ---------------------------------------------------------------------------

struct Setup {
    env: Env,
    admin: Address,
    deposit: Address,
    client: DepositClient<'static>,
    registry: Address,
}

fn setup_with(registry: Address, env: Env) -> Setup {
    env.mock_all_auths();
    let admin = Address::generate(&env);
    let deposit = env.register(Deposit, (&admin, &registry, 2u32, DAY));
    let client = DepositClient::new(&env, &deposit);
    Setup {
        env,
        admin,
        deposit,
        client,
        registry,
    }
}

fn setup() -> Setup {
    let env = Env::default();
    env.ledger().set_timestamp(NOW);
    let registry = env.register(MockRegistry, ());
    setup_with(registry, env)
}

impl Setup {
    /// A SAC with `amount` already deposited into the contract.
    fn asset(&self, amount: i128) -> Address {
        let issuer = Address::generate(&self.env);
        let sac = self.env.register_stellar_asset_contract_v2(issuer);
        if amount > 0 {
            token::StellarAssetClient::new(&self.env, &sac.address()).mint(&self.deposit, &amount);
        }
        sac.address()
    }

    fn attest(&self, asset: &Address, severity: u32, flags: u32, attested_at: u64) {
        MockRegistryClient::new(&self.env, &self.registry).set(
            asset,
            &Safety {
                severity,
                flags,
                evidence_hash: BytesN::from_array(&self.env, &[7; 32]),
                attested_at,
            },
        );
    }

    fn balance(&self, asset: &Address, who: &Address) -> i128 {
        token::TokenClient::new(&self.env, asset).balance(who)
    }

    fn reference(&self, n: u8) -> BytesN<32> {
        BytesN::from_array(&self.env, &[n; 32])
    }
}

// ---------------------------------------------------------------------------
// Views
// ---------------------------------------------------------------------------

#[test]
fn constructor_stores_config() {
    let s = setup();
    let config = s.client.config();
    assert_eq!(config.admin, s.admin);
    assert_eq!(config.registry, s.registry);
    assert_eq!(config.max_severity, 2);
    assert_eq!(config.max_age_secs, DAY);
    assert_eq!(s.client.admin(), s.admin);
}

#[test]
fn balance_reads_the_contracts_balance() {
    let s = setup();
    let asset = s.asset(1_000);
    assert_eq!(s.client.balance(&asset), 1_000);
}

// ---------------------------------------------------------------------------
// Sweep: what is clean
// ---------------------------------------------------------------------------

#[test]
fn sweeps_an_attested_clean_asset() {
    let s = setup();
    let asset = s.asset(500);
    s.attest(&asset, 0, 0, NOW - 60);
    let treasury = Address::generate(&s.env);

    let out = s.client.sweep(&vec![&s.env, asset.clone()], &treasury);

    assert_eq!(out, vec![&s.env, Outcome::Swept(500)]);
    assert_eq!(s.balance(&asset, &treasury), 500);
    assert_eq!(s.balance(&asset, &s.deposit), 0);
}

#[test]
fn sweeps_an_allow_listed_asset_without_asking_the_registry() {
    // Regulated USDC: the issuer can freeze, and nobody attested it.
    let s = setup();
    let asset = s.asset(300);
    s.client.allow(&asset);
    assert!(s.client.is_allowed(&asset));
    let treasury = Address::generate(&s.env);

    let out = s.client.sweep(&vec![&s.env, asset.clone()], &treasury);

    assert_eq!(out, vec![&s.env, Outcome::Swept(300)]);
    assert_eq!(s.balance(&asset, &treasury), 300);
}

#[test]
fn allow_listing_also_works_when_the_registry_is_down() {
    let env = Env::default();
    let registry = env.register(PanickingRegistry, ());
    let s = setup_with(registry, env);
    let asset = s.asset(10);
    s.client.allow(&asset);
    let treasury = Address::generate(&s.env);
    assert_eq!(
        s.client.sweep(&vec![&s.env, asset], &treasury),
        vec![&s.env, Outcome::Swept(10)]
    );
}

#[test]
fn age_check_is_off_when_max_age_is_zero() {
    let env = Env::default();
    env.ledger().set_timestamp(NOW);
    env.mock_all_auths();
    let registry = env.register(MockRegistry, ());
    let admin = Address::generate(&env);
    let deposit = env.register(Deposit, (&admin, &registry, 2u32, 0u64));
    let client = DepositClient::new(&env, &deposit);
    let s = Setup {
        env,
        admin,
        deposit,
        client,
        registry,
    };
    let asset = s.asset(1);
    s.attest(&asset, 0, 0, 1);
    assert_eq!(s.client.check(&asset), None);
}

// ---------------------------------------------------------------------------
// Sweep: what is refused, and that it stays put
// ---------------------------------------------------------------------------

fn assert_refused(s: &Setup, asset: &Address, amount: i128, reason: Refusal) {
    let treasury = Address::generate(&s.env);
    let out = s.client.sweep(&vec![&s.env, asset.clone()], &treasury);
    assert_eq!(out, vec![&s.env, Outcome::Refused(reason)]);
    assert_eq!(s.client.check(asset), Some(reason));
    assert_eq!(s.balance(asset, &treasury), 0);
    assert_eq!(s.balance(asset, &s.deposit), amount);
}

#[test]
fn refuses_an_asset_nobody_attested() {
    let s = setup();
    let asset = s.asset(50);
    assert_refused(&s, &asset, 50, Refusal::NotAttested);
}

#[test]
fn refuses_a_stale_attestation() {
    let s = setup();
    let asset = s.asset(50);
    s.attest(&asset, 0, 0, NOW - DAY - 1);
    assert_refused(&s, &asset, 50, Refusal::Stale);
}

#[test]
fn accepts_an_attestation_exactly_at_the_age_limit() {
    let s = setup();
    let asset = s.asset(50);
    s.attest(&asset, 0, 0, NOW - DAY);
    assert_eq!(s.client.check(&asset), None);
}

#[test]
fn refuses_high_severity() {
    let s = setup();
    let asset = s.asset(50);
    s.attest(&asset, 3, 0, NOW);
    assert_refused(&s, &asset, 50, Refusal::SeverityTooHigh);
}

#[test]
fn refuses_clawback() {
    let s = setup();
    let asset = s.asset(50);
    s.attest(&asset, 0, registry::MECH_CLAWBACK_ENABLED, NOW);
    assert_refused(&s, &asset, 50, Refusal::IssuerCanTakeIt);
}

#[test]
fn refuses_revocable_auth() {
    let s = setup();
    let asset = s.asset(50);
    s.attest(&asset, 0, registry::MECH_AUTH_REVOCABLE, NOW);
    assert_refused(&s, &asset, 50, Refusal::IssuerCanTakeIt);
}

#[test]
fn ignores_reported_flags_that_are_not_powers() {
    // Bit 4 is "domain unverified" in Assay's ABI: reported, not a power.
    let s = setup();
    let asset = s.asset(50);
    s.attest(&asset, 0, 1 << 4, NOW);
    assert_eq!(s.client.check(&asset), None);
}

#[test]
fn refuses_when_the_registry_panics() {
    let env = Env::default();
    let registry = env.register(PanickingRegistry, ());
    let s = setup_with(registry, env);
    let asset = s.asset(50);
    assert_refused(&s, &asset, 50, Refusal::RegistryUnavailable);
}

#[test]
fn refuses_when_the_registry_answer_lacks_a_field() {
    let env = Env::default();
    env.ledger().set_timestamp(NOW);
    let registry = env.register(BrokenRegistry, ());
    let s = setup_with(registry, env);
    let asset = s.asset(50);
    assert_refused(&s, &asset, 50, Refusal::RegistryUnavailable);
}

#[test]
fn accepts_a_newer_registry_answer_with_an_extra_field() {
    let env = Env::default();
    env.ledger().set_timestamp(NOW);
    let registry = env.register(NewerRegistry, ());
    let s = setup_with(registry, env);
    let asset = s.asset(50);
    assert_eq!(s.client.check(&asset), None);
}

#[test]
fn refuses_when_the_registry_is_not_a_contract() {
    let env = Env::default();
    let registry = Address::generate(&env);
    let s = setup_with(registry, env);
    let asset = s.asset(50);
    assert_refused(&s, &asset, 50, Refusal::RegistryUnavailable);
}

#[test]
fn disallow_removes_an_asset_from_the_allow_list() {
    let s = setup();
    let asset = s.asset(50);
    s.client.allow(&asset);
    s.client.disallow(&asset);
    assert!(!s.client.is_allowed(&asset));
    assert_refused(&s, &asset, 50, Refusal::NotAttested);
}

#[test]
fn one_sweep_handles_clean_refused_and_empty_assets() {
    let s = setup();
    let clean = s.asset(100);
    let trap = s.asset(40);
    let empty = s.asset(0);
    s.attest(&clean, 0, 0, NOW);
    s.attest(&trap, 3, registry::MECH_CLAWBACK_ENABLED, NOW);
    s.attest(&empty, 0, 0, NOW);
    let treasury = Address::generate(&s.env);

    let out = s.client.sweep(
        &vec![&s.env, clean.clone(), trap.clone(), empty.clone()],
        &treasury,
    );

    assert_eq!(
        out,
        vec![
            &s.env,
            Outcome::Swept(100),
            Outcome::Refused(Refusal::SeverityTooHigh),
            Outcome::Empty
        ]
    );
    assert_eq!(s.balance(&clean, &treasury), 100);
    assert_eq!(s.balance(&trap, &s.deposit), 40);
}

#[test]
fn sweep_emits_swept_and_refused_events() {
    use soroban_sdk::testutils::Events as _;
    let s = setup();
    let clean = s.asset(100);
    let trap = s.asset(40);
    s.attest(&clean, 0, 0, NOW);
    let treasury = Address::generate(&s.env);
    s.client
        .sweep(&vec![&s.env, clean.clone(), trap.clone()], &treasury);

    let ours: std::vec::Vec<_> = s
        .env
        .events()
        .all()
        .filter_by_contract(&s.deposit)
        .events()
        .to_vec();
    assert_eq!(ours.len(), 2);
    let topics = |i: usize| match &ours[i].body {
        soroban_sdk::xdr::ContractEventBody::V0(v0) => v0.topics.clone(),
    };
    let first: Symbol = Symbol::try_from_val(&s.env, &topics(0)[0]).unwrap();
    let second: Symbol = Symbol::try_from_val(&s.env, &topics(1)[0]).unwrap();
    assert_eq!(first, symbol_short!("swept"));
    assert_eq!(second, Symbol::new(&s.env, "sweep_refused"));
}

#[test]
fn sweep_of_nothing_returns_nothing() {
    let s = setup();
    let treasury = Address::generate(&s.env);
    assert_eq!(s.client.sweep(&vec![&s.env], &treasury).len(), 0);
}

#[test]
fn sweep_caps_the_number_of_assets() {
    let s = setup();
    let treasury = Address::generate(&s.env);
    let mut assets = vec![&s.env];
    for _ in 0..=MAX_SWEEP_ASSETS {
        assets.push_back(s.asset(0));
    }
    assert_eq!(
        s.client.try_sweep(&assets, &treasury),
        Err(Ok(Error::TooManyAssets.into()))
    );
}

// ---------------------------------------------------------------------------
// Refund
// ---------------------------------------------------------------------------

#[test]
fn refund_pays_the_sender_and_marks_the_deposit() {
    let s = setup();
    let asset = s.asset(80);
    let sender = Address::generate(&s.env);
    let r = s.reference(1);

    s.client.refund(&asset, &sender, &80, &r);

    assert_eq!(s.balance(&asset, &sender), 80);
    assert_eq!(s.balance(&asset, &s.deposit), 0);
    assert!(s.client.is_refunded(&r));
}

#[test]
fn refund_works_for_a_trap_asset() {
    // Quarantined funds go back even though the registry would refuse a sweep.
    let s = setup();
    let trap = s.asset(40);
    s.attest(&trap, 4, registry::MECH_CLAWBACK_ENABLED, NOW);
    let sender = Address::generate(&s.env);
    s.client.refund(&trap, &sender, &40, &s.reference(9));
    assert_eq!(s.balance(&trap, &sender), 40);
}

#[test]
fn double_refund_is_refused() {
    let s = setup();
    let asset = s.asset(100);
    let sender = Address::generate(&s.env);
    let r = s.reference(2);
    s.client.refund(&asset, &sender, &30, &r);

    assert_eq!(
        s.client.try_refund(&asset, &sender, &30, &r),
        Err(Ok(Error::AlreadyRefunded))
    );
    assert_eq!(s.balance(&asset, &sender), 30);
    assert_eq!(s.balance(&asset, &s.deposit), 70);
}

#[test]
fn refund_rejects_zero_and_negative_amounts() {
    let s = setup();
    let asset = s.asset(100);
    let sender = Address::generate(&s.env);
    for amount in [0i128, -1, i128::MIN] {
        assert_eq!(
            s.client
                .try_refund(&asset, &sender, &amount, &s.reference(3)),
            Err(Ok(Error::InvalidAmount))
        );
    }
    assert!(!s.client.is_refunded(&s.reference(3)));
}

#[test]
fn refund_of_more_than_the_balance_fails_and_leaves_no_mark() {
    let s = setup();
    let asset = s.asset(10);
    let sender = Address::generate(&s.env);
    let r = s.reference(4);
    assert!(s.client.try_refund(&asset, &sender, &11, &r).is_err());
    assert!(!s.client.is_refunded(&r));
    assert_eq!(s.balance(&asset, &s.deposit), 10);
}

// ---------------------------------------------------------------------------
// Auth: every state change needs the admin, and only the admin
// ---------------------------------------------------------------------------

#[test]
fn every_state_change_requires_the_admin() {
    let s = setup();
    let asset = s.asset(100);
    s.attest(&asset, 0, 0, NOW);
    let treasury = Address::generate(&s.env);
    let sender = Address::generate(&s.env);
    let r = s.reference(5);

    let calls: [(&str, soroban_sdk::Vec<soroban_sdk::Val>); 4] = [
        ("allow", (asset.clone(),).into_val(&s.env)),
        ("disallow", (asset.clone(),).into_val(&s.env)),
        (
            "refund",
            (asset.clone(), sender.clone(), 10i128, r.clone()).into_val(&s.env),
        ),
        (
            "sweep",
            (vec![&s.env, asset.clone()], treasury.clone()).into_val(&s.env),
        ),
    ];

    for (name, args) in calls.iter() {
        let auths = [MockAuth {
            address: &s.admin,
            invoke: &MockAuthInvoke {
                contract: &s.deposit,
                fn_name: name,
                args: args.clone(),
                sub_invokes: &[],
            },
        }];
        s.env.mock_auths(&auths);
        let result = s
            .env
            .try_invoke_contract::<soroban_sdk::Val, soroban_sdk::Error>(
                &s.deposit,
                &Symbol::new(&s.env, name),
                args.clone(),
            );
        assert!(result.is_ok(), "{name} with admin auth failed: {result:?}");
        assert_eq!(
            s.env.auths()[0].0,
            s.admin,
            "{name} must require the admin's auth"
        );
    }
}

#[test]
fn a_stranger_cannot_sweep_refund_or_change_the_allow_list() {
    let s = setup();
    let asset = s.asset(100);
    s.attest(&asset, 0, 0, NOW);
    let stranger = Address::generate(&s.env);

    let deny = |name: &str, args: soroban_sdk::Vec<soroban_sdk::Val>| {
        let auths = [MockAuth {
            address: &stranger,
            invoke: &MockAuthInvoke {
                contract: &s.deposit,
                fn_name: name,
                args: args.clone(),
                sub_invokes: &[],
            },
        }];
        s.env.mock_auths(&auths);
        let result = s
            .env
            .try_invoke_contract::<soroban_sdk::Val, soroban_sdk::Error>(
                &s.deposit,
                &Symbol::new(&s.env, name),
                args,
            );
        assert!(result.is_err(), "{name} succeeded without the admin");
    };

    deny("allow", (asset.clone(),).into_val(&s.env));
    deny("disallow", (asset.clone(),).into_val(&s.env));
    deny(
        "sweep",
        (vec![&s.env, asset.clone()], stranger.clone()).into_val(&s.env),
    );
    deny(
        "refund",
        (asset.clone(), stranger.clone(), 100i128, s.reference(6)).into_val(&s.env),
    );
    assert_eq!(s.balance(&asset, &s.deposit), 100);
    assert!(!s.client.is_allowed(&asset));
}

use soroban_sdk::TryFromVal;

// ---------------------------------------------------------------------------
// Property test: the shared model (src/model.rs) over random operation sequences.
// The same model runs under `cargo fuzz run sweep_refund` for longer runs.
// ---------------------------------------------------------------------------

mod properties {
    extern crate std;
    use crate::model::{run, Op};
    use proptest::prelude::*;
    use std::vec::Vec;

    /// Weighted toward the sequences that matter: deposits, attestations near the limits
    /// (severity 0 to 4, every power bit, ages around one day), then sweeps and refunds.
    fn op() -> impl Strategy<Value = Op> {
        let asset = 0u8..3;
        prop_oneof![
            4 => (asset.clone(), 1u32..1_000_000).prop_map(|(asset, amount)| Op::Deposit { asset, amount }),
            4 => (asset.clone(), 0u8..5, 0u8..64, 0u32..200_000)
                .prop_map(|(asset, severity, flags, age)| Op::Attest { asset, severity, flags, age }),
            1 => asset.clone().prop_map(|asset| Op::Allow { asset }),
            1 => asset.clone().prop_map(|asset| Op::Disallow { asset }),
            1 => (0u32..200_000).prop_map(|secs| Op::Wait { secs }),
            4 => proptest::collection::vec(0u8..3, 0..5).prop_map(|assets| Op::Sweep { assets }),
            3 => (asset.clone(), -10i128..2_000_000, 0u8..4)
                .prop_map(|(asset, amount, reference)| Op::Refund { asset, amount, reference }),
            1 => asset.clone().prop_map(|asset| Op::StrangerSweep { asset }),
            1 => (asset.clone(), 0u32..1_000_000, 0u8..4)
                .prop_map(|(asset, amount, reference)| Op::StrangerRefund { asset, amount, reference }),
            1 => asset.prop_map(|asset| Op::StrangerAllow { asset }),
        ]
    }

    proptest! {
        #![proptest_config(ProptestConfig::with_cases(256))]
        #[test]
        fn sweeps_and_refunds_keep_every_token_accounted_for(
            ops in proptest::collection::vec(op(), 1..40)
        ) {
            run(ops);
        }
    }

    #[test]
    fn extreme_refund_amounts() {
        run(Vec::from([
            Op::Deposit {
                asset: 0,
                amount: u32::MAX,
            },
            Op::Refund {
                asset: 0,
                amount: i128::MAX,
                reference: 0,
            },
            Op::Refund {
                asset: 0,
                amount: i128::MIN,
                reference: 1,
            },
            Op::Refund {
                asset: 0,
                amount: u32::MAX as i128,
                reference: 2,
            },
            Op::Refund {
                asset: 0,
                amount: 1,
                reference: 2,
            },
        ]));
    }
}
