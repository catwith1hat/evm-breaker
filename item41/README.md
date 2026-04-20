---
item: 41
title: Besu structured 256-bit ADDMOD/MULMOD matrix
status: no-divergence
date_audited: original (reconfirmed 2026-04-20 via Erigon re-audit)
clients: [go-ethereum, besu, reth, ethrex, nethermind, erigon]
---

# 41. Besu structured 256-bit ADDMOD/MULMOD matrix

**Status: No divergence found**

Added two more focused Besu tests to move beyond random stress and cover a deterministic matrix of full-width 256-bit modulus shapes:
- `addModStructuredFullWidth256Shapes`
- `mulModStructuredFullWidth256Shapes`

Test strategy:
- Iterate all **leading-zero counts 0..63** in the top 64-bit limb, so every normalization shift used by the reducer is exercised explicitly.
- Use two exact-width 256-bit modulus families for each shift:
  - **sparse top limb**: a single high bit set in the top limb
  - **dense top limb**: all available high bits in the top limb set
- For each modulus, test a reproducible operand set containing:
  - `0, 1, 2, 3`
  - `2^256-2`, `2^256-1`
  - `m-2`, `m-1`, `m`, `m+1`, `m+2`
  - `2^256-m-1`, `2^256-m`, `2^256-m+1`
  - one-hot values at bit positions `0, 1, 63, 64, 127, 128, 191, 192, 254, 255`
- Compare every result against Java `BigInteger`.

Execution:
- `./gradlew :evm:test --tests org.hyperledger.besu.evm.UInt256Test.addModStructuredFullWidth256Shapes --tests org.hyperledger.besu.evm.UInt256Test.mulModStructuredFullWidth256Shapes`
- Result: **BUILD SUCCESSFUL**

Conclusion:
- This further weakens the generic Besu `UInt256` fork hypothesis.
- If there is still a Besu arithmetic issue here, it is likely in a much narrower internal branch than broad full-width 256-bit normalization and boundary handling.

## Erigon re-audit note

**#31–#34, #37, #41, #46–#47** — Besu-specific `UInt256` audits; not applicable to erigon (which uses the battle-tested `holiman/uint256` library). (Bullet shared with items #31, #32, #34, #37, #46, #47.)
