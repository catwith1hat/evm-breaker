---
item: 32
title: Besu UInt256 reciprocal/div2by1 deep analysis
status: open
date_audited: original (reconfirmed 2026-04-20 via Erigon re-audit)
clients: [go-ethereum, besu, reth, ethrex, nethermind, erigon]
---

# 32. Besu UInt256 reciprocal/div2by1 deep analysis

**Status: No bug found yet — analysis ongoing**

Deep-dived into besu's Knuth division implementation:
- `reciprocal()` (line 1132): Newton-Raphson using GMP division paper (III, algorithm 2). Uses LUT[256] for initial estimate, then 3 refinement steps. Input must be >= 2^63 (i.e., normalized — MSB set).
- `div2by1()` (line 1152): Uses reciprocal to estimate quotient digit. Has two adjustment steps: one for underestimate (`q0 < r`), one for overestimate (`y <= r`). Matches GMP reference.
- `mulSub()` (line 959): Multiply-subtract step for multi-limb division. Complex carry/borrow propagation. At final limb (line 988-989), combines borrows using `|` (bitwise OR). This is correct because `vBorrow` and `carry` are each 0 or 1, and the mathematical condition ensures they can't both be 1 simultaneously (the subtraction result at the top limb inherently limits the combined error to at most 1).
- `mulSubOverflow()` (line 995): Special case when quotient estimate = 2^64-1 (0xFFFFFFFFFFFFFFFF). Avoids the multiply by observing that `q*m[i] = m[i] << 64 - m[i]`.
- `addBack()` (line 931): Quotient correction (q -= 1, remainder += divisor). Recursive with max depth 2.

No clear bug identified in these paths. The algorithm is faithful to the GMP reference. However, the width-dispatch paths (64/128/192/256-bit) each have their own implementation, and bugs in one width path might not manifest in another.

## Erigon re-audit note

**#31–#34, #37, #41, #46–#47** — Besu-specific `UInt256` audits; not applicable to erigon (which uses the battle-tested `holiman/uint256` library). (Bullet shared with items #31, #33, #34, #37, #41, #46, #47.)
