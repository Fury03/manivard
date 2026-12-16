#![no_std]
//! Manivard deposit contract.
//!
//! M1 spike: an admin set at deploy time and a `balance` view. A SAC transfer to a
//! contract does not call it, so there is no receive hook; deposits are seen by the
//! watcher through SAC `transfer` events. Sweep and refund land in M2.

use soroban_sdk::{
    contract, contracterror, contractimpl, contracttype, panic_with_error, token, Address, Env,
};

#[contracterror]
#[derive(Copy, Clone, Debug, Eq, PartialEq)]
#[repr(u32)]
pub enum Error {
    NotInitialized = 1,
}

#[contracttype]
enum DataKey {
    Admin,
}

#[contract]
pub struct Deposit;

#[contractimpl]
impl Deposit {
    pub fn __constructor(env: Env, admin: Address) {
        env.storage().instance().set(&DataKey::Admin, &admin);
    }

    pub fn admin(env: Env) -> Address {
        env.storage()
            .instance()
            .get(&DataKey::Admin)
            .unwrap_or_else(|| panic_with_error!(&env, Error::NotInitialized))
    }

    /// Balance this contract holds of `token`, across every W- address.
    pub fn balance(env: Env, token: Address) -> i128 {
        token::TokenClient::new(&env, &token).balance(&env.current_contract_address())
    }
}

#[cfg(test)]
mod test;
