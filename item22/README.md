---
item: 22
title: ModExp precompile review
status: no-divergence
date_audited: original (reconfirmed 2026-04-20 via Erigon re-audit)
clients: [go-ethereum, besu, reth, ethrex, nethermind, erigon]
---

# 22. ModExp precompile review

**Status: No divergence found**

ethrex uses malachite `Natural::mod_pow`, go-ethereum uses Go's `big.Int.Exp`, others use GMP. Gas calculation matches EIP-2565 spec: `max(200, words² × iterationCount / 3)`. Key edge cases verified:
- mod=0 → result=0 (all clients)
- exp=0 → result = 1 % mod (all clients)
- base_size=0 && mod_size=0 → empty output (all clients)
- Short calldata → zero-padded correctly via `get_slice_or_default`

## Erigon re-audit note

**#22 ModExp review** — `contracts.go:573-638`: mod=0 fast-path returns `[]byte{}`; mod=1 or leading-bytes-zero with last byte ≤1 leaves result zero; base=1 shortcuts to result=1; large mod + small exp path uses Go `math/big.Int.Exp`; default path uses `evmone.ModExp`. All spec edge cases covered.
