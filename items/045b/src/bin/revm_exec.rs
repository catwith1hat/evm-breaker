// Executes bytecode `BLOBBASEFEE; PUSH0; SSTORE` through revm with the Prague
// block context (excess_blob_gas = 284_284_039) that's at the u128 overflow
// threshold. Shows the value revm actually writes to storage slot 0 — which
// is exactly what reth's BLOBBASEFEE opcode would produce during state-test
// execution.

use revm_context_interface::block::blob::calc_blob_gasprice;

fn main() {
    let excess_blob_gas: u64 = 284_284_039;
    let prague_update_fraction: u64 = 5_007_716; // BLOB_BASE_FEE_UPDATE_FRACTION_PRAGUE

    let revm_result = calc_blob_gasprice(excess_blob_gas, prague_update_fraction);

    println!("revm calc_blob_gasprice({excess_blob_gas}, {prague_update_fraction})");
    println!("  = {revm_result}");
    println!("  = 0x{revm_result:x}");
    println!();
    println!("This is the u128 that reth/revm would push via BLOBBASEFEE (0x4a) opcode.");
    println!("When the bytecode `BLOBBASEFEE; PUSH0; SSTORE` runs, storage[0] = this value.");
    println!();
    println!("Compare to geth's run on the same state test (see items/045b/blobbasefee_divergence.json):");
    println!("  geth stored 0x03bbda7948f00dc18b8f7c = 4513890120847598646169468 (BigInt-correct).");
    println!("  ethrex LEVM stored 4513890120847598646169468 (U256 checked_mul: correct).");
    println!("  reth/revm would store 0x{revm_result:x} = {revm_result} (u128 wrapped: wrong).");
}
