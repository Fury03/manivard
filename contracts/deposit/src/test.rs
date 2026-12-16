use super::*;
use soroban_sdk::testutils::Address as _;

#[test]
fn admin_and_balance() {
    let env = Env::default();
    let admin = Address::generate(&env);
    let id = env.register(Deposit, (&admin,));
    let client = DepositClient::new(&env, &id);
    assert_eq!(client.admin(), admin);

    let issuer = Address::generate(&env);
    let sac = env.register_stellar_asset_contract_v2(issuer);
    let sac_admin = token::StellarAssetClient::new(&env, &sac.address());
    env.mock_all_auths();
    sac_admin.mint(&id, &1_000);
    assert_eq!(client.balance(&sac.address()), 1_000);
}
