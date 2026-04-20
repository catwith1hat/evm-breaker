---
item: 50
title: BLAKE2f rounds edge cases
status: deferred
date_audited: original (reconfirmed 2026-04-20 via Erigon re-audit)
clients: [go-ethereum, besu, reth, ethrex, nethermind, erigon]
---

# 50. BLAKE2f rounds edge cases

**Status: Partially examined — rounds=0 ruled out. Other sub-leads deferred.**

#### rounds=0 sub-lead (ruled out)
EIP-152 explicitly specifies rounds=0 behavior (test vector 4 in the EIP): final XOR still runs, producing `h_new[i] = v[i+8]` where `v[8..16]` is the IV modified by `t` and `f`. All 5 clients must pass this vector to be EF-spec-compliant.

Source-confirmed for ethrex (`crates/common/crypto/blake2f/portable.rs:73-99`): `word_permutation(0, …)` is a no-op iteration, but the final XOR (line 96-98) runs unconditionally. The gas cost for rounds=0 is 0 (`precompiles.rs:877` — `u64::from(0) * BLAKE2F_ROUND_COST = 0`), no special case.

Since EF vector 4 is part of the standard test suite and ethrex passes the EF suite (confirmed in [item25/README.md](../item25/README.md) — 42048 tests), all 5 clients must agree on this boundary. No fork here.

#### Deferred sub-leads
- **rounds = 2^32 - 1**: all clients use `u64`-width multiplication for gas cost (`u32 * u64 = u64`), well below overflow; closed upstream.
- **Hand-rolled compression divergence** (ethrex `blake2f/portable.rs`, nethermind `Blake2Compression.cs`): would require differential fuzzing of random (h, m, t, f) triples against a reference (e.g. `blake2b_simd`). Not pursued this pass — low yield given EF coverage.


[item42/README.md](../item42/README.md) closed the malformed-final-flag gas seam (all clients burn full forwarded gas on failure). Remaining sub-leads:

- **rounds = 0**: valid input, gas cost = `0 * BLAKE2F_ROUND_COST = 0`. Some clients may short-circuit to an identity compression (return `h` unchanged), others may enter the main loop with zero iterations.
- **rounds = 2^32 - 1 (max uint32)**: valid input, gas cost = `~4.3B * GFROUND`. Any realistic call would OOG. But integer overflow in the gas calculation could produce a small gas charge on one client, letting the call succeed and take the client down the compression path. Each client's gas calculation:
  - go-ethereum: `gas := uint64(rounds) * params.Blake2bGasPerRound`
  - besu: `UInt64 rounds = ...; return rounds * BLAKE2F_ROUND_GAS`
  - reth: `rounds as u64 * GFROUND`
  - ethrex: `u64::from(rounds) * BLAKE2F_ROUND_COST`
  - nethermind: `(long)_rounds * GFROUND`
  - All use 64-bit multiplication; `2^32 * 1 = 2^32`, well below `2^64`. No overflow on any client. So this edge is probably closed.
- **Actual compression implementation divergence**: each client uses its own BLAKE2b compression (Go `crypto/blake2b`, Java `bouncycastle`, Rust hand-rolled, C# hand-rolled). A bug in any one of these for rounds=1 with unusual `h`, `m`, or `t` values could fork.
  - go-ethereum uses AVX2-optimized `go-crypto/blake2b`; fallback to generic.
  - besu uses `org.bouncycastle.crypto.digests.Blake2bDigest`.
  - reth uses `blake2b_simd` crate.
  - ethrex uses hand-rolled `blake2f_compress` (in-repo).
  - nethermind uses hand-rolled `Blake2Compression.cs`.
  - Ethrex and Nethermind are the most likely to harbor implementation bugs because they re-implement the compression instead of using a maintained library.

Test plan: port EIP-152 test vectors through all 5 clients. If all pass, generate random compression inputs and diff outputs.

## Erigon re-audit note

**#50 BLAKE2f rounds edge cases** — `rounds=0`: `RequiredGas` returns 0 (cost = `uint32(rounds)` = 0 since input[0:4]=0). `rounds=2^32-1`: cost = ~4.3B, well below uint64 range, no overflow. Compression via Go stdlib `golang.org/x/crypto/blake2b.F` (same library as geth). No hand-rolled rounds arithmetic.
