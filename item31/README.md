---
item: 31
title: Besu UInt256 arithmetic rewrite
status: open
date_audited: original (reconfirmed 2026-04-20 via Erigon re-audit)
clients: [go-ethereum, besu, reth, ethrex, nethermind, erigon]
---

# 31. Besu UInt256 arithmetic rewrite

**Status: Under investigation — MOST PROMISING**

Besu 26.4.0 has a completely new hand-rolled UInt256 implementation (1918 lines in `UInt256.java`) replacing Java BigInteger. Multiple recent bug fixes indicate ongoing edge cases:
- MOD edge case (#9934)
- addMod 256-bit (#10001)
- MULMOD worst cases (#10088)
- addBack fix (#10078)
- Blob fee bug (#9868)

All known fixes ARE in the CTF version. However, the pattern of finding multiple bugs in fresh arithmetic code suggests more edge cases may exist. Key areas to test:
- `modReduce` / `divReduce` width-based dispatch (128/192/256-bit paths)
- `mulSubOverflow` / `addBack` in division
- Signed operations (`signedDiv`, `signedMod`) using `abs()`/`neg()`
- ADDMOD with carry across 256-bit boundary
- MULMOD with 256-bit modulus near 2^255

## Erigon re-audit note

**#31–#34, #37, #41, #46–#47** — Besu-specific `UInt256` audits; not applicable to erigon (which uses the battle-tested `holiman/uint256` library). (Bullet shared with items #32, #33, #34, #37, #41, #46, #47.)
