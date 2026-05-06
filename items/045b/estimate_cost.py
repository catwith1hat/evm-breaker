#!/usr/bin/env python3
"""
Estimate the ETH cost to push excess_blob_gas from a starting value up to
the revm/reth fake_exponential divergence threshold (284,284,039).

Key insight: the blob base fee grows exponentially with excess_blob_gas
(EIP-4844's deliberate self-correction mechanism).  By the time excess
reaches ~100M the fee per blob-gas is already thousands of gwei, making
continued spam economically irrational long before the 284M threshold.

Usage:
    python3 estimate_cost.py [starting_excess_blob_gas]
"""

import sys

# EIP-4844 / Prague constants
MIN_BLOB_GASPRICE             = 1           # wei
BLOB_BASE_FEE_UPDATE_FRACTION = 3_338_477   # Cancun/Prague
GAS_PER_BLOB                  = 131_072     # blob gas units per blob
MAX_BLOBS_PER_BLOCK           = 9           # Prague
TARGET_BLOBS_PER_BLOCK        = 3           # Prague
EXCESS_GROWTH_PER_BLOCK = (MAX_BLOBS_PER_BLOCK - TARGET_BLOBS_PER_BLOCK) * GAS_PER_BLOB

DIVERGENCE_THRESHOLD          = 284_284_039

SLOT_SECONDS = 12
ETH          = 10**18


def fake_exponential(factor: int, numerator: int, denominator: int) -> int:
    """Arbitrary-precision Taylor approximation (EIP-4844 spec, BigInt)."""
    assert denominator != 0
    i, output, accum = 1, 0, factor * denominator
    while accum > 0:
        output += accum
        accum = (accum * numerator) // (denominator * i)
        i += 1
    return output // denominator


def blob_base_fee(excess: int) -> int:
    return fake_exponential(MIN_BLOB_GASPRICE, excess, BLOB_BASE_FEE_UPDATE_FRACTION)


def fmt_eth(wei: int) -> str:
    eth = wei / ETH
    if eth >= 1e15:
        return f">{1e15:.0e} ETH (astronomical)"
    if eth >= 1e6:
        return f"{eth:.3e} ETH"
    if eth >= 1:
        return f"{eth:.4f} ETH"
    gwei = wei / 1e9
    if gwei >= 1:
        return f"{gwei:.4f} gwei"
    return f"{wei} wei"


def estimate(start: int = 0) -> None:
    if start >= DIVERGENCE_THRESHOLD:
        print(f"Already above threshold ({start:,} >= {DIVERGENCE_THRESHOLD:,}).")
        return

    print(f"{'='*66}")
    print(f"  revm/reth fake_exponential divergence — cost to reach threshold")
    print(f"{'='*66}")
    print(f"  Start excess_blob_gas : {start:>15,}")
    print(f"  Threshold             : {DIVERGENCE_THRESHOLD:>15,}  (first u128 wrap)")
    print(f"  Max blob load         : {MAX_BLOBS_PER_BLOCK} blobs/block  "
          f"(+{EXCESS_GROWTH_PER_BLOCK:,} excess/block)")
    print()

    # --- per-milestone breakdown ---
    milestones = [10_000_000, 30_000_000, 50_000_000, 70_000_000,
                  100_000_000, 150_000_000, 200_000_000, DIVERGENCE_THRESHOLD]

    print(f"  {'excess_blob_gas':>18}  {'fee/blob-gas':>14}  "
          f"{'fee/blob (9×131k)':>22}  {'cumul. cost from 0':>22}")
    print(f"  {'-'*18}  {'-'*14}  {'-'*22}  {'-'*22}")

    excess       = start
    cumul_wei    = 0
    prev_excess  = start

    for target in milestones:
        if target <= start:
            continue
        while excess < target:
            fee          = blob_base_fee(excess)
            block_cost   = MAX_BLOBS_PER_BLOCK * GAS_PER_BLOB * fee
            cumul_wei   += block_cost
            excess       = min(excess + EXCESS_GROWTH_PER_BLOCK, target)

        fee_at = blob_base_fee(target)
        blob_cost_at = MAX_BLOBS_PER_BLOCK * GAS_PER_BLOB * fee_at
        print(f"  {target:>18,}  {fmt_eth(fee_at):>14}  "
              f"{fmt_eth(blob_cost_at):>22}  {fmt_eth(cumul_wei):>22}")

    blocks   = (DIVERGENCE_THRESHOLD - start + EXCESS_GROWTH_PER_BLOCK - 1) // EXCESS_GROWTH_PER_BLOCK
    duration = blocks * SLOT_SECONDS

    print()
    print(f"  Total blocks at max load : {blocks:,}  (~{duration/60:.0f} min)")
    print()
    print(f"  Key observation:")
    print(f"    The blob base fee grows as e^(excess/3,338,477).  By excess ≈ 100M the")
    print(f"    fee per blob-gas already exceeds 10,000 gwei — far above any rational")
    print(f"    market price.  The EIP-4844 fee mechanism is specifically designed to")
    print(f"    self-correct before excess can grow this large organically.")
    print()
    print(f"    Practical conclusion: the 284M threshold is NOT reachable through")
    print(f"    organic blob demand.  Deliberate attack requires an actor willing to")
    print(f"    burn exponentially growing fees — effectively unlimited capital.")
    print()
    print(f"    The divergence IS reachable on testnets / custom chains where the")
    print(f"    genesis sets currentExcessBlobGas = 284284039 directly, or via a")
    print(f"    state test.  On mainnet the severity is lower than originally assessed.")
    print(f"{'='*66}")


if __name__ == '__main__':
    start = int(sys.argv[1]) if len(sys.argv) > 1 else 0
    estimate(start)
