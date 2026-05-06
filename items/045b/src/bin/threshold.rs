// Find the smallest excess_blob_gas at which revm's u128 fake_exponential
// diverges from BigInt arithmetic (geth/besu/ethrex/nethermind semantics).

use num_bigint::BigUint;
use revm_context_interface::block::blob::fake_exponential as revm_fake_exp;

fn geth_style(factor: u64, numerator: u64, denominator: u64) -> BigUint {
    let f = BigUint::from(factor);
    let n = BigUint::from(numerator);
    let d = BigUint::from(denominator);

    let mut output = BigUint::from(0u8);
    let mut accum = &f * &d;
    let mut i: u64 = 1;
    while accum > BigUint::from(0u8) {
        output += &accum;
        accum = (&accum * &n) / &d;
        accum /= BigUint::from(i);
        i += 1;
        if i > 10_000 {
            break;
        }
    }
    output / d
}

fn main() {
    let denom: u64 = 5_007_716; // Prague BLOB_BASE_FEE_UPDATE_FRACTION
    let factor: u64 = 1;

    // Binary search for first divergence.
    let mut lo: u64 = 1;
    let mut hi: u64 = 1_000_000_000;

    // Exponential scan up first to confirm bracket
    let mut scan = 1u64;
    loop {
        let truth = geth_style(factor, scan, denom);
        let revm = match std::panic::catch_unwind(|| revm_fake_exp(factor, scan, denom)) {
            Ok(v) => Some(v),
            Err(_) => None,
        };
        println!(
            "scan excess={:<15} truth_bits={:<4} truth={} revm={}",
            scan,
            truth.bits(),
            if truth.bits() > 128 {
                "[>128 bits]".to_string()
            } else {
                truth.to_string()
            },
            revm.map(|v| v.to_string())
                .unwrap_or_else(|| "PANIC".into()),
        );
        if scan > 800_000_000 {
            break;
        }
        scan = scan.saturating_mul(2).max(scan + 1);
    }

    // Binary search
    println!("\nBinary searching for first-divergence excess_blob_gas:");
    while lo + 1 < hi {
        let mid = lo + (hi - lo) / 2;
        let truth = geth_style(factor, mid, denom);
        let revm = match std::panic::catch_unwind(|| revm_fake_exp(factor, mid, denom)) {
            Ok(v) => v,
            Err(_) => {
                println!("  mid={mid}: PANIC");
                hi = mid;
                continue;
            }
        };
        let diverges = BigUint::from(revm) != truth;
        println!(
            "  mid={:<12} truth_bits={:<4} revm={:<40} diverges={}",
            mid,
            truth.bits(),
            revm,
            diverges
        );
        if diverges {
            hi = mid;
        } else {
            lo = mid;
        }
    }
    println!("\nFirst divergent excess_blob_gas: {hi}");

    // Sanity: print values right around threshold
    for delta in [-2i64, -1, 0, 1, 2] {
        let x = (hi as i64 + delta) as u64;
        let truth = geth_style(factor, x, denom);
        let revm = revm_fake_exp(factor, x, denom);
        let truth_str = if truth.bits() > 128 {
            format!("{} ({}-bit)", &truth.to_string()[..20.min(truth.to_string().len())], truth.bits())
        } else {
            truth.to_string()
        };
        println!("  x={x}: truth={truth_str}, revm={revm}");
    }

    // Now show: does a tx with this excess survive reth but get rejected by others?
    // If truth > u128::MAX: any max_fee_per_blob_gas that fits in u128 is less than truth,
    // so geth/besu/ethrex/nethermind reject. But reth sees revm's wrapped value
    // (some u128 ≤ u128::MAX), so a tx with max_fee_per_blob_gas == revm_wrapped_value
    // is admitted by reth. That's the concrete fork.
    println!("\nConcrete fork construction:");
    let x = hi;
    let truth = geth_style(factor, x, denom);
    let revm = revm_fake_exp(factor, x, denom);
    println!(
        "  With excess_blob_gas = {x}:\n    TRUE blob_base_fee (BigInt) = {} bits\n    revm's wrapped u128 value    = {}\n    Pick tx.max_fee_per_blob_gas = {} (= revm's value, well below truth)\n    → reth admits, 4 others reject.",
        truth.bits(),
        revm,
        revm,
    );
}
