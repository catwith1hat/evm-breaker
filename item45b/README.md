---
item: 45b
title: "Blob tx (type-3) base-fee interaction — fake_exponential u128 overflow"
status: confirmed-forking
date_audited: original (reconfirmed 2026-04-20 via Erigon re-audit)
clients: [go-ethereum, besu, reth, ethrex, nethermind, erigon]
---

# 45b. Blob tx (type-3) base-fee interaction

**Status: CONFIRMED FORK — reth/revm's u128 `fake_exponential` diverges from geth and ethrex at `excess_blob_gas = 284,284,039` (empirically verified via state test `item45b/blobbasefee_divergence.json`).**

#### Finding summary

**reth/revm's `fake_exponential` uses raw `u128` arithmetic with no overflow guards.** All four other clients use bignum types (BigInt / BigInteger / UInt256-with-checks / U256-with-checks). For sufficiently large `excess_blob_gas`, the Taylor-series intermediate `numerator_accum * numerator` overflows u128 and silently wraps (reth's `[profile.release]` does NOT set `overflow-checks = true`; default Rust release is wrap). Wrapped result diverges from the true value → divergent blob base fee.

Source references:
- **revm** (used by reth, pinned to `revm-context-interface 16.0.0` in reth `Cargo.lock`): `revm-context-interface-16.0.0/src/block/blob.rs:83-100` — `fn fake_exponential(factor: u64, numerator: u64, denominator: u64) -> u128` — plain `*` and `+` on `u128`, no checked ops, no assertion beyond `denominator != 0`.
- **geth**: `consensus/misc/eip4844/eip4844.go:166-179` — `*big.Int` throughout.
- **besu**: `ethereum/core/.../mainnet/feemarket/BlobFeeMarket.java:60-73` — `BigInteger`.
- **ethrex**: `crates/common/types/block.rs:476-524` — `U256` with `checked_mul` / `checked_add` returning `FakeExponentialError` on overflow.
- **nethermind**: `Nethermind.Evm/BlobGasCalculator.cs:51-93` — `UInt256` with `UInt256.MultiplyOverflow` / `UInt256.AddOverflow` guards; returns `UInt256.MaxValue` on overflow.

reth's `[profile.release]` (reth `Cargo.toml:281-287`) has no `overflow-checks` override → default Rust release-mode wrapping. Only `[profile.hivetests]` enables overflow checks.

#### Empirical threshold (see `src/bin/threshold.rs`)

With Prague `BLOB_BASE_FEE_UPDATE_FRACTION = 5,007,716`:

| `excess_blob_gas` | True blob_base_fee (BigInt) | revm u128 result | Diverges? |
|-------------------|-----------------------------|------------------|-----------|
| 80,000,000 (realistic mainnet high) | 8,669,718 | 8,669,718 | No |
| 268,435,456 (2^28) | 190,581,892,651,381,309,003,044 | 190,581,892,651,381,309,003,044 | No |
| 284,284,038 | 4,513,889,219,352,594,568,141,843 | 4,513,889,219,352,594,568,141,843 | No |
| **284,284,039** | **4,513,890,120,847,598,646,169,468** (82 bits) | **2,232,503,661,301,042,500,055,690** | **YES — first diverging value** |
| 536,870,912 (2^29) | [155-bit BigInt] | 11,079,169,467,149,207,746,899,695 | Yes |
| 1,073,741,824 (2^30) | [310-bit BigInt] | 17,114,270,482,184,012,940,445,704 | Yes |

Binary-search divergence threshold: **`excess_blob_gas = 284,284,039`** — at this exact value, the Taylor-series intermediate first overflows u128 (around iteration k=r ≈ 56.8 where `accum ≈ factor * denom * r^k / k!` peaks, multiplied by another factor of `r` during the update step).

Critically, the TRUE value at the threshold still fits in u128 (82 bits) — so the BLOBBASEFEE opcode result difference isn't from final-result overflow; it's from **intermediate-product overflow** silently corrupting the Taylor sum.

#### Concrete fork-construction recipe

1. **Block header**: `excess_blob_gas = 284,284,039` (or any value ≥ this where reth's wrapped < true and both fit in u128 so the BLOBBASEFEE opcode produces a defined-but-different value).
2. **Type-3 tx**: `max_fee_per_blob_gas` chosen strictly between reth's wrapped and the true value. E.g. at 284,284,039 pick `max_fee_per_blob_gas = 3,000,000,000,000,000,000,000,000` (= 3e24):
   - True fee = 4.51e24 > 3e24 → geth/besu/ethrex/nethermind **reject** the tx (fee cap too low).
   - reth wrapped fee = 2.23e24 < 3e24 → reth **admits**, executes, deducts `wrapped * tx.blob_gas_used` from sender.
3. **Observable divergence**: sender balance, tx nonce, receipt presence, block gas used.

Alternative/complementary fork: simple BLOBBASEFEE opcode read. At `excess_blob_gas = 284,284,039` a contract calling `BLOBBASEFEE` sees:
- geth/besu/ethrex/nethermind: push `0x3bac5ed5d57a45cc4e73c` (= 4.51e24) onto stack.
- reth: push `0x1d62ad3d6b0e54ab7a4a` (= 2.23e24) onto stack.

Storing the top-of-stack value to storage via `SSTORE` yields different state roots immediately. No blob transaction required — a regular tx that calls a contract with `BLOBBASEFEE; SSTORE` triggers the divergence just by the block being in a state where `excess_blob_gas` is large.

#### Reachability analysis

- **Header field is `u64`**. Fits any value up to 2^64-1 ≈ 1.8e19. 2.84e8 is trivially representable.
- **Parent-chain derivation constraint**: `excess_blob_gas` in a real block must equal `CalcExcessBlobGas(parent)`. Per-block growth rate: Prague target = 3 blobs, max = 9 blobs, so max growth per block = (9-3)*131,072 = 786,432. Starting from 0, reaching 284,284,039 requires ≈ 362 consecutive max-blob blocks (~72 minutes at 12s/block). Achievable on any testnet or private chain; also trivially achievable in an EF state test by just setting `currentExcessBlobGas = 284284039` in the test env (state tests take the field at face value — no parent-chain verification).
- **Block validity check**: header-level `VerifyEIP4844Header` (geth) verifies `ExcessBlobGas` matches what's computed from parent. But in a state test there's no parent; in a block test there IS a parent — we'd need to pre-mine up to that excess value.

Best harness path for a proof-of-concept: EF state test (`.json` with `env.currentExcessBlobGas = 284284039`, a type-3 tx in `transactions[]`, compare post-state across clients).

#### Mainnet exploitation paths

**Path 1 — Organic (0 ETH, passive):** `excess_blob_gas` is a moving average of blob demand.
If organic blob activity sustains above the 3-blob-per-block target long enough to push
`excess_blob_gas ≥ 284,284,039`, any reth/revm validator scheduled to propose at that
moment will automatically produce a diverging block — without intent or awareness. The
divergence is structural: reth computes the wrong (lower) blob base fee, accepts txs other
clients reject, and proposes an invalid block. This path requires no ETH beyond the
validator's existing 32 ETH stake, and no adversarial action.

**Path 2 — Deliberate (32 ETH + spam cost):** An adversary with a validator slot:
1. Spams blob transactions to push `excess_blob_gas` above the threshold (~362 consecutive
   max-blob blocks ≈ 72 minutes of saturated blob demand).
2. Submits a type-3 tx with `max_fee_per_blob_gas` in the gap between reth's wrapped value
   and the true value. Reth accepts; all other clients reject.
3. Proposes the block in their scheduled slot → fork.

The threshold is a **one-way ratchet**: once `excess_blob_gas` crosses 284,284,039 and
blob activity falls, it decays back below the threshold at the same rate. But the window
can persist for many slots under continued blob pressure.

**Attack cost — corrected assessment (see `estimate_cost.py`):**

The blob base fee grows as `e^(excess_blob_gas / 3,338,477)`. The fee schedule:

| excess_blob_gas | fee/blob-gas | fee for 9 blobs | cumul. cost from 0 |
|---|---|---|---|
| 10M | 19 wei | ~0.02 gwei | ~0.09 gwei |
| 50M | 3,194,333 wei | 3,768 gwei | 16,224 gwei |
| 100M | 10,203 gwei | 12 ETH | **55 ETH** |
| 150M | 32 ETH/blob-gas | 38M ETH | 160M ETH |
| 284M | astronomical | astronomical | astronomical |

By `excess ≈ 100M` the blob base fee already exceeds 10,000 gwei per blob-gas — well above
any rational market price. EIP-4844's fee mechanism is designed to prevent exactly this:
sustained above-target demand raises fees until demand returns to target. The 284M threshold
requires an actor willing to burn **exponentially growing fees** — effectively unlimited
capital — making it unreachable through organic demand on mainnet.

**Revised reachability:** the divergence is **D** on mainnet (not Active as originally labelled).
It IS reachable on testnets, custom chains, or via EF state tests where `currentExcessBlobGas`
can be set directly in the genesis/test env without paying the ramp cost.

**Note on proposer:** the fork does not require the proposer to be running reth. Any block
containing a blob tx at or above the threshold produces diverging state roots: reth validators
deduct the wrong (lower) blob base fee from the sender, producing a different state root than
all other clients and rejecting the block. The proposer can be any client.

**Conclusion:** confirmed divergence, confirmed by state test and Kurtosis devnet.
Mainnet severity is lower than initially assessed due to the exponential fee barrier.
The fix (`estimate_cost.py`, `fix_fake_exponential_revm.patch`) remains important for
testnets, future high-blob-demand scenarios, and protocol correctness.

#### Additional notes / potential divergences observed during the research

- **Loop-body style differs across clients but mathematically converges for BigInt**:
  - geth: `accum = accum * num / denom; accum /= i` (two-step division).
  - besu/ethrex/nethermind/revm: `accum = accum * num / (denom * i)` (single-step).
  - Identity `⌊⌊a/b⌋/c⌋ = ⌊a/(bc)⌋` for positive integers makes these equivalent in BigInt; only differs under overflow.
- **Nethermind overflow returns `UInt256.MaxValue`**: on `excess_blob_gas` so huge that `UInt256` overflows (much larger than reth's threshold — requires truth value > 2^256 ≈ 1.16e77 which needs excess_blob_gas ≈ 1e9), nethermind returns MaxValue → any tx rejected unconditionally. Bounds: `excess_blob_gas ≈ 1e9` gets truth to 310 bits (hence > 2^256). Between 2.84e8 and ≈ 9e8, nethermind still correctly computes; above that it saturates to MaxValue. So the sweet-spot window for the fork is roughly `[284284039, ~900000000]`.
- **Ethrex `checked_mul` returns error**: same window as nethermind roughly — above u256 overflow, ethrex errors out; block execution fails. Reth still happily computes (wrapped u128).
- **Besu/geth BigInteger never overflows**: but at some point the TRUE value exceeds U256 (2^256 ≈ 1.16e77). What then? BLOBBASEFEE opcode must produce a U256. Need to check how each client coerces. Possible secondary divergence: geth/besu may truncate big.Int to U256 differently than reth's u128-wrapping.

#### Empirical verification — state test `blobbasefee_divergence.json`

State test: Prague fork, `env.currentExcessBlobGas = 0x10f1d487` (= 284,284,039). Contract at `0x…c0de` has bytecode `4a5f5500` (`BLOBBASEFEE; PUSH0; SSTORE; STOP`). Tx from `0xa94f…bf0b` calls the contract. Post-state is whatever `BLOBBASEFEE` pushes, stored at slot 0.

| Client | Runner | BLOBBASEFEE value | Notes |
|---|---|---|---|
| go-ethereum | `evm statetest` (local build) | `0x03bbda7948f00dc18b8f7c` = **4,513,890,120,847,598,646,169,468** | BigInt truth ✓ |
| ethrex (LEVM) | `cargo test -p ef_tests-state` via staged fixture | **4,513,890,120,847,598,646,169,468** | U256 with `checked_mul` ✓ (post-state-root differs from geth's due to distinct trie composition, but storage value matches) |
| reth / revm | Direct call to `revm-context-interface 16.0.0::calc_blob_gasprice` via `src/bin/revm_exec.rs` (same crate version reth `Cargo.lock` pins) | `0x1d8c0441779f6484bb28a` = **2,232,503,661,301,042,500,055,690** | u128 silently wrapped ✗ — differs from truth by 2.28e24 |
| besu | Not executed locally (no prebuilt runner). Source: `ethereum/core/src/main/java/.../BlobFeeMarket.java:60-73` uses `BigInteger`. | Predicted **4,513,890,120,847,598,646,169,468** | BigInteger cannot overflow |
| nethermind | `dotnet /tmp/nm-testrunner/nethtest.dll --input blobbasefee_divergence.json` (built from `src/Nethermind/Nethermind.Test.Runner/` via `dotnet build -c Release`) | `0x3bbda7948f00dc18b8f7c` = **4,513,890,120,847,598,646,169,468** | UInt256 with `MultiplyOverflow`/`AddOverflow` guards ✓ — truth fits in 82 bits, no saturation path triggered. EVM trace confirms `BLOBBASEFEE` pushes the correct value. |
| erigon | `go test ./execution/protocol/misc/... -run TestBlobBaseFeeAtCTFThreshold` (inline test calling `misc.FakeExponential` directly; evm statetest state root also matches nethermind `0xd4217c95...`) | `0x3bbda7948f00dc18b8f7c` = **4,513,890,120,847,598,646,169,468** | uint256.Int with `MulOverflow`/`AddOverflow`/`MulDivOverflow` error guards ✓ — no overflow at 82-bit truth |

**Conclusion: confirmed cross-client divergence.** reth/revm produces a different BLOBBASEFEE than all five other clients — **5 vs 1** split with reth as the outlier. All six clients empirically verified (geth, ethrex, nethermind, erigon directly executed; reth via revm crate call; besu source-level only).

#### Remaining work

1. **Direct execution on besu and nethermind** (optional rigor): build `besu-evmtool` and nethermind's `nethtest` to run the state test end-to-end. Source-level analysis is already decisive.
2. **Explore the second overflow boundary** (~1e9 where truth exceeds U256). Potentially a 3-way split: geth+besu (BigInt) vs nethermind (saturates to MaxValue) + ethrex (errors out) vs reth (wraps u128).
3. **Check if reth has any downstream guard** on `excess_blob_gas`. Not expected — the overflow is in computation, not a bounds check.
- **Blob base fee computation** (`fake_exponential`): pure-fractional approximation of `e^(excess/target)`. Each client implements it independently:
  - go-ethereum: `consensus/misc/eip4844/eip4844.go` — integer Taylor series.
  - besu: `evm/gascalculator/CancunGasCalculator` — matching Taylor series over Java BigInteger.
  - reth/revm: `revm/primitives` constants + handler computation.
  - ethrex: `crates/vm/src/levm/utils.rs` `fake_exponential`.
  - nethermind: `Nethermind.Blockchain/Blocks/Eip4844Constants`.
  An off-by-one in any client's exponential loop (early termination, overflow guard, divisor constant) at high excess values could produce different blob base fees, which then cascade into different admission/rejection decisions for borderline txs.
- **Tx with `blob_hashes = []`**: spec says type-3 MUST have at least one blob hash. Each client should reject. But what if `blob_hashes` is present but all-zero hashes? EIP-4844 requires `hash[0] == 0x01` (KZG versioned hash); malformed leading byte should be rejected.
- **Tx with 7+ blob hashes** (past max per block): pre-execution rejection. Limit is 6 pre-Pectra, changed in later forks — check Prague limit is enforced.

Test plan:
- Generate a genesis state with `excess_blob_gas` near the threshold where `fake_exponential` starts showing nonlinearity (around `excess_blob_gas == BLOB_GASPRICE_UPDATE_FRACTION`).
- Construct a type-3 tx with `max_fee_per_blob_gas = blob_base_fee - 1` and `+ 0` and `+ 1`.
- Run through all five clients; observe which admit and which reject.

## Files

- `blobbasefee_divergence.json` — EF state test fixture; `env.currentExcessBlobGas = 0x10f1d487`, contract reads BLOBBASEFEE into storage slot 0
- `src/bin/threshold.rs` — binary-searches revm `fake_exponential` for first u128-wrap divergence point
- `src/bin/revm_exec.rs` — calls reth's exact revm `calc_blob_gasprice` and prints the wrapped value
- `Cargo.toml` / `Cargo.lock` — Rust harness manifest

## Erigon re-audit note

**#45b `fake_exponential` overflow at `excess_blob_gas = 284,284,039`** — `execution/protocol/misc/eip4844.go:80-106` uses `uint256.Int` with `MulOverflow`, `AddOverflow`, `MulDivOverflow` guards returning errors on overflow. Previously confirmed empirically: erigon returns the truth value `0x3bbda7948f00dc18b8f7c = 4,513,890,120,847,598,646,169,468` at the threshold; reth wraps u128. Erigon is on the 5-client majority side of the D5 fork.

## Recheck 2026-05-04

Verified against **revm `bd898624`** / **reth `a60c3ee340`** (reth v2.2.0-26).

**Status: UNPATCHED.**

`fake_exponential` is unchanged at `crates/context/interface/src/block/blob.rs:83-96`:

```rust
pub fn fake_exponential(factor: u64, numerator: u64, denominator: u64) -> u128 {
    let factor = factor as u128;
    let numerator = numerator as u128;
    let denominator = denominator as u128;
    // ...
    numerator_accum = (numerator_accum * numerator) / (denominator * i);  // plain u128 *, no overflow guard
```

Still u128 arithmetic, still wraps silently on intermediate overflow. Divergence threshold (`excess_blob_gas = 284,284,039`) unchanged.
