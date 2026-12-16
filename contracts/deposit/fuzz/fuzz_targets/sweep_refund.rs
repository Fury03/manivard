//! Random sequences of deposits, attestations, allow-list changes, sweeps and refunds, by
//! the admin and by a stranger. The checks live in `manivard_deposit::model::run`.
//!
//!     cargo +nightly fuzz run sweep_refund -- -max_total_time=600
#![no_main]

use libfuzzer_sys::fuzz_target;
use manivard_deposit::model::{run, Op};

fuzz_target!(|ops: Vec<Op>| {
    run(ops);
});
