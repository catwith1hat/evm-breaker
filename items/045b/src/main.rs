use num_bigint::BigUint;
use revm_context_interface::block::blob::fake_exponential as revm_fake_exp;

// Matches geth fakeExponential using BigInt semantics (unbounded).
// geth: output += accum at each iteration; accum = (accum * num / denom) / i; stop when accum == 0.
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

// Matches besu/ethrex/nethermind single-step: accum = (accum * num) / (denom * i)
#[allow(dead_code)]
fn besu_style(factor: u64, numerator: u64, denominator: u64) -> BigUint {
    let f = BigUint::from(factor);
    let n = BigUint::from(numerator);
    let d = BigUint::from(denominator);

    let mut output = BigUint::from(0u8);
    let mut accum = &f * &d;
    let mut i: u64 = 1;
    while accum > BigUint::from(0u8) {
        output += &accum;
        let denom_i = &d * BigUint::from(i);
        accum = (&accum * &n) / &denom_i;
        i += 1;
        if i > 10_000 {
            break;
        }
    }
    output / d
}

fn try_revm(factor: u64, numerator: u64, denominator: u64) -> Option<u128> {
    std::panic::catch_unwind(|| revm_fake_exp(factor, numerator, denominator)).ok()
}

fn describe(label: &str, numerator: u64) {
    // Prague blob fee update fraction
    let denom: u64 = 5_007_716;
    let factor: u64 = 1;

    let geth = geth_style(factor, numerator, denom);
    let besu = besu_style(factor, numerator, denom);
    let revm = try_revm(factor, numerator, denom);

    println!("{label}: excess_blob_gas = {numerator}");
    println!("  geth  (BigInt two-step):   {geth}");
    println!("  besu  (BigInt one-step):   {besu}");
    match revm {
        Some(v) => println!("  revm  (u128 raw):          {v}"),
        None => println!("  revm  (u128 raw):          PANIC"),
    }
    if geth != besu {
        println!("  *** geth vs besu MATHEMATICAL DIVERGENCE ***");
    }
    if let Some(v) = revm {
        let revm_big = BigUint::from(v);
        if revm_big != geth {
            println!("  *** revm DIVERGES from geth (true): {v} vs {geth} ***");
        }
    }
    println!();
}

fn main() {
    println!("EIP-4844 blob base fee: fake_exponential behaviour across styles\n");

    // Known Prague-valid small values
    describe("tiny", 0);
    describe("one-blob excess", 131_072);
    describe("ten-blob excess", 1_310_720);
    describe("realistic mainnet high", 80_000_000);
    // Push past realistic range
    describe("1e9 excess", 1_000_000_000);
    describe("1e10 excess", 10_000_000_000);
    describe("1e11 excess", 100_000_000_000);
    // Scan for overflow threshold in revm (u128 intermediates)
    describe("1e12 excess", 1_000_000_000_000);
    describe("1e13 excess", 10_000_000_000_000);
    describe("1e14 excess", 100_000_000_000_000);
    describe("1e15 excess", 1_000_000_000_000_000);
    // Near u64 max — extreme
    describe("u64_max / 2", u64::MAX / 2);
    describe("u64_max", u64::MAX);
}
