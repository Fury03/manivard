//! Property model for the deposit contract, shared by the `cargo fuzz` target and the
//! proptest in `src/test.rs`.
//!
//! `run` applies a random sequence of operations, by the admin and by a stranger, and
//! after every step checks the contract against a plain model of what it should do:
//!
//! - Conservation: for every asset, contract balance + swept + refunded = deposited.
//!   Nothing leaves the contract except through an admin sweep or refund, and nothing
//!   moves more than the contract holds.
//! - Sweep outcomes match the gate's rules exactly (allow list, attestation, age,
//!   severity, freeze and clawback powers), and a swept amount is the full balance.
//! - A stranger's call fails and changes nothing.
//! - A refund reference pays at most once; zero and negative amounts are refused.

extern crate std;

use crate::{registry::Safety, Deposit, DepositClient, Error, Outcome, Refusal};
use soroban_sdk::{
    contract, contractimpl,
    testutils::{
        arbitrary::{arbitrary, Arbitrary},
        Address as _, Ledger, MockAuth, MockAuthInvoke,
    },
    token, Address, BytesN, Env, IntoVal, Symbol, Val, Vec,
};
use std::collections::{BTreeMap, BTreeSet};

const ASSETS: usize = 3;
const START: u64 = 1_800_000_000;
const MAX_SEVERITY: u32 = 2;
const MAX_AGE: u64 = 86_400;
const POWERS: u32 = crate::registry::REFUSED_MECHANICS;

#[contract]
pub struct ModelRegistry;

#[contractimpl]
impl ModelRegistry {
    pub fn set(env: Env, asset: Address, safety: Safety) {
        env.storage().instance().set(&asset, &safety);
    }

    pub fn get_safety(env: Env, asset: Address) -> Option<Safety> {
        env.storage().instance().get(&asset)
    }
}

#[derive(Arbitrary, Debug, Clone)]
pub enum Op {
    Deposit {
        asset: u8,
        amount: u32,
    },
    Attest {
        asset: u8,
        severity: u8,
        flags: u8,
        age: u32,
    },
    Allow {
        asset: u8,
    },
    Disallow {
        asset: u8,
    },
    Wait {
        secs: u32,
    },
    Sweep {
        assets: std::vec::Vec<u8>,
    },
    Refund {
        asset: u8,
        amount: i128,
        reference: u8,
    },
    StrangerSweep {
        asset: u8,
    },
    StrangerRefund {
        asset: u8,
        amount: u32,
        reference: u8,
    },
    StrangerAllow {
        asset: u8,
    },
}

#[derive(Default)]
struct Ledgerbook {
    deposited: i128,
    swept: i128,
    refunded: i128,
}

struct Attestation {
    severity: u32,
    flags: u32,
    at: u64,
}

pub fn run(ops: std::vec::Vec<Op>) {
    let env = Env::default();
    env.ledger().set_timestamp(START);
    env.mock_all_auths();

    let admin = Address::generate(&env);
    let stranger = Address::generate(&env);
    let treasury = Address::generate(&env);
    let registry = env.register(ModelRegistry, ());
    let registry_client = ModelRegistryClient::new(&env, &registry);
    let deposit = env.register(Deposit, (&admin, &registry, MAX_SEVERITY, MAX_AGE));
    let client = DepositClient::new(&env, &deposit);

    let assets: std::vec::Vec<Address> = (0..ASSETS)
        .map(|_| {
            env.register_stellar_asset_contract_v2(Address::generate(&env))
                .address()
        })
        .collect();
    let mut book: std::vec::Vec<Ledgerbook> = (0..ASSETS).map(|_| Ledgerbook::default()).collect();
    let mut attested: BTreeMap<usize, Attestation> = BTreeMap::new();
    let mut allowed: BTreeSet<usize> = BTreeSet::new();
    let mut refs: BTreeSet<u8> = BTreeSet::new();
    let mut now = START;

    let pick = |i: u8| (i as usize) % ASSETS;
    let bal = |asset: &Address, who: &Address| token::TokenClient::new(&env, asset).balance(who);

    for op in ops.into_iter().take(64) {
        match op {
            Op::Deposit { asset, amount } => {
                let i = pick(asset);
                env.mock_all_auths();
                token::StellarAssetClient::new(&env, &assets[i]).mint(&deposit, &(amount as i128));
                book[i].deposited += amount as i128;
            }
            Op::Attest {
                asset,
                severity,
                flags,
                age,
            } => {
                let i = pick(asset);
                let at = now.saturating_sub(age as u64);
                let safety = Safety {
                    severity: severity as u32 % 6,
                    flags: flags as u32 & 0x3f,
                    evidence_hash: BytesN::from_array(&env, &[0; 32]),
                    attested_at: at,
                };
                registry_client.set(&assets[i], &safety);
                attested.insert(
                    i,
                    Attestation {
                        severity: safety.severity,
                        flags: safety.flags,
                        at,
                    },
                );
            }
            Op::Allow { asset } => {
                let i = pick(asset);
                env.mock_all_auths();
                client.allow(&assets[i]);
                assert_admin_only(&env, &admin);
                allowed.insert(i);
            }
            Op::Disallow { asset } => {
                let i = pick(asset);
                env.mock_all_auths();
                client.disallow(&assets[i]);
                assert_admin_only(&env, &admin);
                allowed.remove(&i);
            }
            Op::Wait { secs } => {
                now += secs as u64 % (3 * MAX_AGE);
                env.ledger().set_timestamp(now);
            }
            Op::Sweep { assets: picks } => {
                let picks: std::vec::Vec<usize> = picks.into_iter().take(10).map(pick).collect();
                let mut list = Vec::new(&env);
                for &i in &picks {
                    list.push_back(assets[i].clone());
                }
                env.mock_all_auths();
                let out = client.sweep(&list, &treasury);
                assert_admin_only(&env, &admin);
                assert_eq!(out.len() as usize, picks.len());
                for (k, &i) in picks.iter().enumerate() {
                    let expected_refusal = if allowed.contains(&i) {
                        None
                    } else {
                        match attested.get(&i) {
                            None => Some(Refusal::NotAttested),
                            Some(a) if now.saturating_sub(a.at) > MAX_AGE => Some(Refusal::Stale),
                            Some(a) if a.severity > MAX_SEVERITY => Some(Refusal::SeverityTooHigh),
                            Some(a) if a.flags & POWERS != 0 => Some(Refusal::IssuerCanTakeIt),
                            Some(_) => None,
                        }
                    };
                    let got = out.get(k as u32).unwrap();
                    match (expected_refusal, got) {
                        (Some(want), Outcome::Refused(reason)) => assert_eq!(want, reason),
                        (None, Outcome::Swept(amount)) => {
                            assert!(amount > 0);
                            book[i].swept += amount;
                        }
                        (None, Outcome::Empty) => {}
                        (want, got) => panic!("asset {i}: expected {want:?}, got {got:?}"),
                    }
                    // A clean asset listed twice is empty the second time.
                    if expected_refusal.is_none() {
                        assert_eq!(bal(&assets[i], &deposit), 0);
                    }
                }
            }
            Op::Refund {
                asset,
                amount,
                reference,
            } => {
                let i = pick(asset);
                let r = BytesN::from_array(&env, &[reference; 32]);
                let held = bal(&assets[i], &deposit);
                env.mock_all_auths();
                let result = client.try_refund(&assets[i], &admin, &amount, &r);
                if amount <= 0 {
                    assert_eq!(result, Err(Ok(Error::InvalidAmount)));
                } else if refs.contains(&reference) {
                    assert_eq!(result, Err(Ok(Error::AlreadyRefunded)));
                } else if amount > held {
                    assert!(result.is_err(), "refund above the balance succeeded");
                    assert!(!client.is_refunded(&r));
                } else {
                    assert_eq!(result, Ok(Ok(())));
                    assert_admin_only(&env, &admin);
                    refs.insert(reference);
                    book[i].refunded += amount;
                }
            }
            Op::StrangerSweep { asset } => {
                let i = pick(asset);
                let args: Vec<Val> =
                    (Vec::from_array(&env, [assets[i].clone()]), stranger.clone()).into_val(&env);
                assert_stranger_fails(&env, &deposit, &stranger, "sweep", args);
            }
            Op::StrangerRefund {
                asset,
                amount,
                reference,
            } => {
                let i = pick(asset);
                let args: Vec<Val> = (
                    assets[i].clone(),
                    stranger.clone(),
                    amount as i128,
                    BytesN::from_array(&env, &[reference; 32]),
                )
                    .into_val(&env);
                assert_stranger_fails(&env, &deposit, &stranger, "refund", args);
            }
            Op::StrangerAllow { asset } => {
                let i = pick(asset);
                let args: Vec<Val> = (assets[i].clone(),).into_val(&env);
                assert_stranger_fails(&env, &deposit, &stranger, "allow", args);
                assert_eq!(client.is_allowed(&assets[i]), allowed.contains(&i));
            }
        }

        // Conservation, after every step.
        for (i, asset) in assets.iter().enumerate() {
            let b = &book[i];
            assert_eq!(
                bal(asset, &deposit) + b.swept + b.refunded,
                b.deposited,
                "asset {i} does not add up"
            );
            assert_eq!(bal(asset, &stranger), 0, "a stranger got paid");
        }
        let swept: i128 = book.iter().map(|b| b.swept).sum();
        let in_treasury: i128 = assets.iter().map(|a| bal(a, &treasury)).sum();
        assert_eq!(swept, in_treasury);
    }
}

/// The last call was authorised by the admin and nobody else.
fn assert_admin_only(env: &Env, admin: &Address) {
    let auths = env.auths();
    assert!(!auths.is_empty(), "state change without any auth");
    for (who, _) in auths.iter() {
        assert_eq!(
            who, admin,
            "state change authorised by someone other than the admin"
        );
    }
}

fn assert_stranger_fails(
    env: &Env,
    deposit: &Address,
    stranger: &Address,
    name: &str,
    args: Vec<Val>,
) {
    let auths = [MockAuth {
        address: stranger,
        invoke: &MockAuthInvoke {
            contract: deposit,
            fn_name: name,
            args: args.clone(),
            sub_invokes: &[],
        },
    }];
    env.mock_auths(&auths);
    let result =
        env.try_invoke_contract::<Val, soroban_sdk::Error>(deposit, &Symbol::new(env, name), args);
    assert!(result.is_err(), "stranger's {name} succeeded");
    env.mock_all_auths();
}
