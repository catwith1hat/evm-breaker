# EVM Breaker CTF — Work Log

## Goal
Find a **forking transaction**: one that produces different post-states on two or more of the five EVM clients (go-ethereum, besu, reth, ethrex, nethermind).

## Clients & Versions
| Client | Version | Language | Crypto libs |
|---|---|---|---|
| go-ethereum | v1.15.6-17 | Go | gnark-crypto (BLS12-381, BN254) |
| besu | 26.4.0 | Java | LibGnarkEIP2537 native (BLS12-381), Java BigInteger (modexp) |
| reth | v2.0.0-45 | Rust | revm-precompile (external crate), blst |
| ethrex | v4.0.1-rc.2-584 | Rust | lambdaworks (G1Add/G2Add manual), bls12_381 crate (MSM/pairing/map), ark_bn254 (BN254) |
| nethermind | 1.14.1-3847 | C# | blst (BLS12-381), GMP (modexp) |
| erigon | v3.0.0-beta1-3506-gc17602c771 | Go | uint256.Int with overflow guards, gnark-crypto (BLS12-381, BN254), go-eth-kzg |

No local modifications in any client (`git diff --stat HEAD` is clean for all).

## Fork Target
Prague (BLS12-381 precompiles 0x0b–0x11 are active).

---

## Areas Investigated

### 1. BLS12-381 G1Add / G2Add (ethrex manual implementation)

**Status:** no-divergence-pending-fuzzing — audited 2026-04-20.
ethrex hand-rolls G1Add/G2Add using lambdaworks field arithmetic; all other clients delegate to gnark-crypto or blst.
Hypothesis: a bug in the manual affine-addition formula (e.g. wrong Fp2 coordinate order or missing infinity check) would produce a different output point.
All 112 go-ethereum G1Add and G2Add test vectors pass through lambdaworks — no divergence.
See [item1/README.md](item1/README.md).

### 2. BLS12-381 MAP_FP2_TO_G2 with zero input (ethrex hardcoded constant)

**Status:** no-divergence-pending-fuzzing — audited 2026-04-20.
ethrex short-circuits MAP_FP2_TO_G2 on zero input by returning a hardcoded constant instead of calling the library.
Hypothesis: the hardcoded point could differ from the true blst/gnark output if copied from the wrong source or with swapped coordinates.
Verified the constant against blst `blst_map_to_g2(zero)` — exact match, no divergence.
See [item2/README.md](item2/README.md).

### 3. ModExp gas calculation — exponent=0 / BitLen underflow (Nethermind)

**Status:** no-divergence-pending-fuzzing — audited 2026-04-20.
Nethermind's `UInt256.BitLen` returns a signed `int`, so `BitLen(0) - 1 = -1` before a `Math.Max` guard rescues it.
Hypothesis: if the guard were absent or used unsigned comparison, `iterationCount` would underflow, producing a wildly wrong gas cost diverging from all other clients.
Source inspection confirms `Math.Max(1, -1) = 1` — correct output matching spec's `max(0,1)=1`; no divergence.
See [item3/README.md](item3/README.md).

### 4. ECRecover v-validation

**Status:** no-divergence-pending-fuzzing — audited 2026-04-20.
Each client uses a different mechanism to validate the v parameter: geth uses bit-level byte checks, besu throws on bad recId, nethermind does explicit equality, ethrex uses a typed enum.
Hypothesis: a client accepting v outside {27, 28} would recover a garbage address, silently diverging from clients that return empty bytes.
All four approaches converge on rejecting v ∉ {27, 28} and returning empty; no divergence.
See [item4/README.md](item4/README.md).

### 5. P256VERIFY (EIP-7212 / RIP-7212)

**Status:** no-divergence-pending-fuzzing — audited 2026-04-20.
ethrex exposes P256VERIFY at 0x100 for L2 use; all L1 clients (go-ethereum, reth, erigon) omit it from their Prague precompile maps entirely.
Hypothesis: if one L1 client silently treated 0x100 as an identity/no-op while another returned empty, any call to that address would fork.
P256VERIFY is absent from all L1 Prague precompile sets surveyed — address 0x100 is not a divergence vector at L1.
See [item5/README.md](item5/README.md).

### 6. BN254 ecAdd/ecMul/ecPairing

**Status:** no-divergence-pending-fuzzing — audited 2026-04-20.
Six independent libraries implement alt_bn128: cloudflare/bn256 (geth), gnark-crypto (erigon + besu-native), ark_bn254 (revm-default + ethrex), substrate-bn (revm-optional), besu-Java altbn128, MCL (nethermind).
Hypothesis: missing G2 subgroup check (the CVE-2024-25108 / CVE-2025-30147 class) or silent modular reduction of coords ≥ p would let a forged pairing input succeed on one client and fail on others.
All six enforce G2 r-torsion (explicit in erigon/besu-Java/revm-arkworks/ethrex/nethermind; implicit in cloudflare's `twistPoint.IsOnCurve` via `Mul(Order)`) and reject coords ≥ p (explicit or library-canonical). Five follow-ups flagged: substrate-bn subgroup check uncertainty, besu Java-fallback `Fq.create` silent reduction, and cross-library Miller-loop differential fuzzing.
See [item6/README.md](item6/README.md).

### 7. EIP-7883 / EIP-7823 (Osaka ModExp changes)

**Status:** no-divergence-pending-fuzzing — audited 2026-04-20.
EIP-7883/7823 introduce a 1024-byte size cap and a 16× adjExpFactor for ModExp, but these changes are Osaka-only and gated out at Prague.
Hypothesis: a client that accidentally enabled Osaka ModExp changes at Prague would compute wildly different gas costs, blocking or mis-pricing legitimate calls.
All clients gate these changes behind an Osaka fork flag; Prague executes unaffected EIP-2565 ModExp.
See [item7/README.md](item7/README.md).

### 8. Precompile input length handling

**Status:** no-divergence-pending-fuzzing — audited 2026-04-20.
BLS12-381 precompiles require exact input lengths (e.g. G1Add=256 bytes); a client using `>=` instead of `==` would silently accept over-length inputs that others reject.
Hypothesis: lenient length checking would let a padded input succeed on one client and fail with an error on another, producing a divergent receipt status.
All clients use strict equality checks; no leniency found.
See [item8/README.md](item8/README.md).

### 9. BLS12-381 G2ADD division-by-zero (ethrex affine y=0)

**Status:** no-divergence-pending-fuzzing — audited 2026-04-20.
ethrex's manual affine G2ADD divides by `2*y` during doubling; all other clients use projective coordinates and never divide by y.
Hypothesis: a valid on-curve G2 point with y=Fp2(0,0) would trigger DivisionByZero in ethrex while others return the identity — a divergent output.
Algebraic proof: -4-4i is not a cube in Fp2, so no on-curve G2 point has y=0; the division-by-zero is mathematically unreachable.
See [item9/README.md](item9/README.md).

### 10. EIP-7702 set-code transaction handling

**Status:** no-divergence-pending-fuzzing — audited 2026-04-20.
EIP-7702 auth-list processing has many ordered steps (intrinsic gas, chainID check, ecrecover, `Exist()` vs `!is_empty()` refund, nonce bump) that could diverge between independent implementations.
Hypothesis: a difference in the `Exist()`/`!is_empty()` refund predicate or nonce-overflow guard could cause one client to grant a refund or skip an auth entry that another processes.
go-ethereum and ethrex produce identical outcomes on all checked branches; erigon also confirmed matching geth semantics.
See [item10/README.md](item10/README.md).

### 11. EIP-7623 floor data gas

**Status:** no-divergence-pending-fuzzing — audited 2026-04-20.
EIP-7623 requires both the token-cost formula (`tokens * 10`) and post-execution floor enforcement (`max(floor, used - refund)`) — each client derives these independently from the spec.
Hypothesis: a wrong token constant, off-by-one in the formula, or floor applied pre- rather than post-refund would produce different effective gas and a divergent post-state.
Constants and post-execution floor enforcement match between go-ethereum and ethrex; erigon's equivalent also confirmed correct.
See [item11/README.md](item11/README.md).

### 12. BLS12-381 MSM discount tables

**Status:** no-divergence-pending-fuzzing — audited 2026-04-20.
G1MSM and G2MSM gas uses a 128-entry discount table from EIP-2537; a client with a transcription error in the table would charge wrong gas for any multi-scalar-multiplication call.
Hypothesis: any off-by-one in the table length or wrong values at specific entries would produce different gas costs, causing one client to OOG where others succeed.
All clients share the identical 128-entry EIP-2537 table with `min(k,128)` clamping; no divergence.
See [item12/README.md](item12/README.md).

### 13. BLS12-381 G2 coordinate ordering (Fp2)

**Status:** no-divergence-pending-fuzzing — audited 2026-04-20.
Each BLS library serialises Fp2 elements differently: bls12_381/blst output `c1||c0` while gnark-crypto uses `A0=real`, requiring per-client swaps to match the EVM `c0||c1` wire format.
Hypothesis: a missing or inverted swap in any client's encode/decode path would silently produce a different G2 point, causing wrong outputs on any G2ADD/G2MSM/pairing call.
All clients apply the correct swap (or no swap where the library already matches); encoding and decoding verified against the EIP-2537 wire format.
See [item13/README.md](item13/README.md).

### 14. Nethermind G1Add infinity shortcut

**Status:** no-divergence-pending-fuzzing — audited 2026-04-20.
Nethermind has an early-return shortcut in G1Add that returns the other operand verbatim when one input is the infinity point, bypassing the library call.
Hypothesis: if this shortcut skipped a validation step (e.g. canonical-form check) that other clients enforce via their library path, it would accept inputs others reject.
The shortcut fires only after `TryDecodeRaw` validation; field elements are already canonical at that point — no validation is bypassed.
See [item14/README.md](item14/README.md).

### 15. BLS12-381 `parse_coordinate` missing modulus validation (ethrex) — INFINITY FLAG BUG

**Status:** no-divergence-pending-fuzzing — fixed in ethrex commit 28f3e58677; audited 2026-04-20.
ethrex passed raw field bytes to `bls12_381::G1Affine::from_uncompressed`, which interprets bit 6 of byte[0] as an "infinity" flag; a coordinate with byte[0]=0x40 (value > p) silently returned the identity instead of erroring.
Hypothesis: an input with x-coordinate 0x40...0 would cause ethrex to return 128 zero bytes (success) while all other clients rejected it, producing a 1-vs-5 fork on G1MSM/G2MSM/PAIRING.
Bug confirmed via `verify_fork/` harness; fixed by replacing `from_uncompressed` with `Fp::from_bytes` (strict < p check) in ethrex commit 28f3e58677.
See [item15/README.md](item15/README.md).

### 16. BLS12-381 scalar reduction in MSM (Scalar::from_raw mod r)
**Status:** no-divergence-pending-fuzzing — audited 2026-04-20.
ethrex uses `Scalar::from_raw` (Montgomery reduction mod r) for MSM scalar encoding while blst uses standard 256-bit double-and-add.
Different scalar reduction methods could produce different scalar values for inputs ≥ r, causing divergent MSM output.
BLS12-381 G1 has order r so `s*P = (s mod r)*P` for all on-curve points — both paths are mathematically identical.
See [item16/README.md](item16/README.md).

### 17. BLS12-381 refactored code — full go-ethereum test vector suite

**Status:** no-divergence-pending-fuzzing — audited 2026-04-20.
ethrex rewrote its BLS12-381 precompile internals at commit `28f3e58677`, replacing `from_uncompressed` (flag-bit path) with explicit `Fp::from_bytes` + `is_on_curve()` checks.
Hypothesis: the refactored ethrex code path might silently regress on edge-case inputs compared to go-ethereum's reference vectors.
Ran all 892 go-ethereum BLS12-381 test vectors through the refactored ethrex code path — all pass across all 7 precompile types.
See [item17/README.md](item17/README.md).

### 18. EVM opcode audit (ethrex)

**Status:** no-divergence-pending-fuzzing — audited 2026-04-20.
ethrex's implementations of MCOPY, TSTORE/TLOAD, CREATE/CREATE2, SELFDESTRUCT, memory expansion, and SSTORE gas/refund were audited against the EIP specs and go-ethereum behavior.
Hypothesis: subtle implementation differences (e.g. off-by-one in memory expansion word count, wrong SSTORE constants, incorrect DELEGATECALL address for TSTORE) could cause silent divergence.
All opcodes checked via code review — constants, semantics, and edge cases match spec; no divergence found.
See [item18/README.md](item18/README.md).

### 19. BLS12-381 pairing identity handling

**Status:** no-divergence-pending-fuzzing — audited 2026-04-20.
ethrex includes identity points in `multi_miller_loop` directly while reth (blst) short-circuits and skips them — two structurally different code paths for the same pairing operation.
Hypothesis: the skip vs. include difference could produce divergent pairing output if `e(O, Q) ≠ 1` in any client's library implementation.
Mathematically `e(O, Q) = 1` in Gt; all 106 go-ethereum pairing vectors pass both paths — no divergence.
See [item19/README.md](item19/README.md).

### 20. BN254 precompile review

**Status:** no-divergence-pending-fuzzing — audited 2026-04-20.
ethrex uses `Fq::from_be_bytes_mod_order` for BN254 field elements — the question is whether it silently reduces values ≥ prime instead of rejecting them, as other clients do.
Hypothesis: silent mod-reduction on ecMul/ecPairing inputs could accept inputs other clients reject, producing a fork on out-of-range coordinates.
ethrex explicitly validates coordinates < ALT_BN128_PRIME before the call; scalar reduction is mathematically safe due to BN254 G1 cofactor 1; G2 ordering matches EIP-197.
See [item20/README.md](item20/README.md).

### 21. KZG point evaluation precompile (0x0a)

**Status:** no-divergence-pending-fuzzing — audited 2026-04-20.
Three independent KZG libraries (kzg-rs / go-kzg-4844 / c-kzg) are used across clients — each with its own z/y < BLS_MODULUS validation path.
Hypothesis: one library might accept z >= r while another rejects it, or differ on input length / versioned-hash prefix checks.
All paths enforce 192-byte input, SHA256 versioned-hash with 0x01 prefix, and reject z >= r — no divergence found.
See [item21/README.md](item21/README.md).

### 22. ModExp precompile review

**Status:** no-divergence-pending-fuzzing — audited 2026-04-20.
Three independent arbitrary-precision backends (malachite / big.Int / GMP) compute modular exponentiation — each with its own edge-case handling for mod=0, exp=0, and empty inputs.
Hypothesis: edge cases like mod=0 or zero-length calldata could be handled differently across backends, producing divergent output or gas costs.
All backends agree on every edge case; gas calculation matches EIP-2565 spec across all clients.
See [item22/README.md](item22/README.md).

### 23. EIP-7702 gas accounting review

**Status:** no-divergence-pending-fuzzing — audited 2026-04-20.
EIP-7702 introduces delegation-target cold/warm access charges and refund accumulation that interact with the 63/64 gas rule in CALL — ordering matters and differs across clients.
Hypothesis: incorrect ordering (e.g. applying 63/64 before subtracting delegation access cost, or double-counting refunds) could produce divergent gas consumption.
ethrex correctly sequences all costs before 63/64 and refund accumulation is patched (commit 6fa776f4e7); no divergence found at Prague.
See [item23/README.md](item23/README.md).

### 24. Recent security fixes review

**Status:** no-divergence-pending-fuzzing — audited 2026-04-20.
ethrex commit 1858fece94 patches 4 vulnerabilities in atomic batch/APPROVE opcodes introduced by EIP-8141 frame transactions — an ethrex-specific extension absent from other clients.
Hypothesis: the patched vulnerabilities could be reachable via standard Prague transactions if the opcodes overlap with standard opcode space.
EIP-8141 frame transactions are a non-standard ethrex extension; cannot be triggered by standard Prague transactions — not applicable.
See [item24/README.md](item24/README.md).

### 25. EF State Tests — ethrex full suite

**Status:** no-divergence-pending-fuzzing — audited 2026-04-20.
ethrex is one of several clients whose EF state test pass rate needed independent verification to establish it as a reliable reference point.
Hypothesis: a failing subset of EF vectors would indicate a known-bad code path that could diverge from other clients on canonical inputs.
All 42048 EF state tests pass at 100% — ethrex is eliminated as a source of divergence from standard test vectors.
See [item25/README.md](item25/README.md).

### 26. EF State Tests — go-ethereum full suite

**Status:** no-divergence-pending-fuzzing — audited 2026-04-20.
go-ethereum's EF state test pass rate for Prague/Cancun needed independent verification to confirm it as a reliable reference client.
Hypothesis: failures on Prague-relevant tests would indicate go-ethereum diverges from the EF spec on inputs used as ground truth in this audit.
Zero Prague/Cancun failures; all failures are Osaka-specific EIPs not relevant to Prague.
See [item26/README.md](item26/README.md).

### 27. EIP-7702 spec change (PR #9710) — ethrex skipped test

**Status:** no-divergence-pending-fuzzing — audited 2026-04-20.
ethrex marks `test_set_code_to_non_empty_storage[fork_Prague-state_test-zero_nonce]` as skipped due to an EIP-7702 spec change — a skip annotation that could hide a missing test case.
Hypothesis: if the skipped test variant exists in the EF fixture set, ethrex silently avoids a known-failing behavior that other clients handle correctly.
The skipped test variant (`zero_nonce`) does not exist in current EF fixtures (only `non_zero_nonce` does) — the skip is a no-op.
See [item27/README.md](item27/README.md).

### 28. Nethermind EIP-7702 authorization processing

**Status:** no-divergence-pending-fuzzing — audited 2026-04-20.
Nethermind's EIP-7702 authorization refund and nonce logic is implemented independently from go-ethereum — different code paths for the same spec requirements.
Hypothesis: Nethermind could use a different account-existence check or refund constant, or incorrectly follow delegation in EXTCODESIZE, diverging from go-ethereum.
All refund values, nonce handling, and EXTCODESIZE delegation behavior match go-ethereum and the spec exactly.
See [item28/README.md](item28/README.md).

### 29. Nethermind CALL 63/64 gas rule

**Status:** no-divergence-pending-fuzzing — audited 2026-04-20.
Nethermind implements the 63/64 gas forwarding rule in C# independently from go-ethereum's Go implementation — integer arithmetic details could differ (e.g. truncation order, UInt256 vs uint64).
Hypothesis: a subtle difference in when `gasAvailable / 64` is computed relative to gas deductions could forward more or less gas than go-ethereum, diverging on deep call chains.
Nethermind's formula `UInt256.Min(gasAvailable - gasAvailable/64, gasLimit)` is identical in semantics to go-ethereum.
See [item29/README.md](item29/README.md).

### 30. revm-precompile v32.1.0 fixes

**Status:** no-divergence-pending-fuzzing — audited 2026-04-20.
revm-precompile v32.1.0 shipped two bug fixes (ModExp output padding, KZG/BLS decompression) that could affect reth's precompile correctness if not applied.
Hypothesis: if the CTF reth version predates v32.1.0, it would have incorrect ModExp output padding or BLS decompression, diverging from other clients.
Both fixes are already incorporated in the reth CTF version (v2.0.0-45) — no divergence.
See [item30/README.md](item30/README.md).

### 31. Besu UInt256 arithmetic rewrite

**Status:** no-divergence-pending-fuzzing — audited 2026-04-20.
Besu 26.4.0 replaced Java BigInteger with a hand-rolled 1918-line UInt256; items #37/#41/#46/#47 closed ADDMOD/MULMOD with ~4,331 cases, item #32 closed DIV/MOD/SDIV/SMOD with 20,793 cases — combined ≈25,000 `BigInteger` differential checks, zero mismatches.
Hypothesis: untested paths in width-based dispatch (64/128/192/256-bit), signed ops (`signedDiv`/`signedMod`), or boundary DIV/MOD could produce results diverging from all other clients.
Every width-dispatch branch, every normalization shift 0..63, all Knuth division edge cases (reciprocal worst-case, `div2by1` overestimate/underestimate, `mulSubOverflow`, `addBack` depth 2), and every EVM saturation/short-circuit (MIN/-1, x%-1, x/0, 0/x, x/x) verified against `BigInteger`.
See [item31/README.md](item31/README.md).

### 32. Besu UInt256 reciprocal/div2by1 deep analysis (DIV/MOD/SDIV/SMOD)

**Status:** no-divergence-pending-fuzzing — audited 2026-04-20.
Besu's Knuth division uses Newton-Raphson reciprocal (`div2by1`) with width-dispatch paths (64/128/192/256-bit) — each independently implemented, so a bug in one width won't surface when testing another.
Hypothesis: subtle carry/borrow errors in `mulSub`/`addBack` at a specific width boundary could produce wrong DIV/MOD results for inputs in that range.
Standalone differential harness `item32/TestDivMod.java` runs 20,793 cases across 10 sections (trivial edges, signed saturation, 4-width dispatch, 64-shift sweep, q̂=2^64-1 corner, power-of-two, signed sign-quadrants, 4K fuzz, self-divide, dividend-less-than-divisor); zero `BigInteger` mismatches.
See [item32/README.md](item32/README.md).

### 33. ECRECOVER edge case testing

**Status:** no-divergence-pending-fuzzing — audited 2026-04-20.
ECRECOVER edge cases (r/s at curve order, v not 27/28, hash=0) are handled by independent secp256k1 libraries across clients — each could silently return different values for invalid inputs.
Hypothesis: one client might return a valid recovery for an input where others return empty (e.g. r = n-1 which has no valid curve point).
All tested edge cases return empty consistently across clients; no divergence vector found.
See [item33/README.md](item33/README.md).

### 34. CVE-2025-30147 (besu bn254 subgroup check)

**Status:** no-divergence-pending-fuzzing — audited 2026-04-20.
Besu's bn254 ecAdd/ecMul previously accepted G2 points outside the correct subgroup — a known CVE that other clients (using libsecp256k1 / Go crypto) would reject.
Hypothesis: if the CVE fix is absent from the CTF version, besu would accept crafted inputs that all other clients reject, producing a consensus fork.
CVE-2025-30147 is patched in besu 25.3.0; the CTF version is 26.4.0 — not exploitable.
See [item34/README.md](item34/README.md).

### 35. OpDiffer paper (arxiv 2504.12034)

**Status:** no-divergence-pending-fuzzing — audited 2026-04-20.
The OpDiffer paper (arxiv 2504.12034) found 26 EVM bugs across 9 implementations via differential testing — several in erigon and evmone, some in go-ethereum/besu/reth.
Hypothesis: one or more listed bugs could be present in a CTF client version if the fix postdates the CTF snapshot, creating a live divergence path.
All listed bugs in the well-maintained CTF clients (geth, reth, besu, nethermind) are patched; erigon v3 codebase is substantially different from the flagged older version.
See [item35/README.md](item35/README.md).

### 36. Arithmetic edge case comparison: geth vs ethrex

**Status:** no-divergence-pending-fuzzing — audited 2026-04-20.
ethrex uses malachite arbitrary-precision arithmetic for MULMOD/ADDMOD/SDIV/SMOD/EXP while geth uses holiman/uint256 — independent implementations of the same opcode semantics.
Hypothesis: width-dispatch differences or signed-operation edge cases (e.g. -2^255 / -1) could produce divergent storage values between the two clients.
16+ test cases covering all width paths and signed boundary values produced identical results in both clients.
See [item36/README.md](item36/README.md).

### 37. Besu UInt256 full-width 256-bit stress tests

**Status:** no-divergence-pending-fuzzing — audited 2026-04-20.
Besu's new UInt256 `modReduceNormalised` is the least-covered path: it requires a full-width 256-bit modulus (`u3 != 0`) with varying top-limb normalization shifts.
Hypothesis: normalization shift errors in `modReduceNormalised` for 256-bit moduli could produce wrong ADDMOD/MULMOD results undetected by narrower tests.
Randomized full-width 256-bit boundary stress test (`BUILD SUCCESSFUL`) — no divergence; substantially lowers likelihood of broad reducer breakage.
See [item37/README.md](item37/README.md).

### 38. EIP-7702 delegation to precompile address

**Status:** no-divergence-pending-fuzzing — audited 2026-04-20.
Each client has a different code path for resolving EIP-7702 delegations — go-ethereum checks `precompile(addr)` before delegation, besu returns `EMPTY_CODE` explicitly, reth keys dispatch on `bytecode_address` not the delegated target.
Hypothesis: one client might follow the delegation and dispatch natively to the precompile while others treat it as empty code, causing divergent execution results.
All six clients independently confirm: delegating to a precompile address resolves to empty code (no native precompile execution); no fork.
See [item38/README.md](item38/README.md).

### 39. EIP-6780 same-tx SELFDESTRUCT on a prefunded future contract address

**Status:** no-divergence-pending-fuzzing — audited 2026-04-20.
All six clients skip balance in their CREATE-collision check (geth `!Exist`, erigon same, besu `accountExists` checks nonce/code/storage only, revm `code_hash != KECCAK_EMPTY || nonce != 0`, ethrex `create_would_collide`, nethermind same semantic), preserve the prefunded balance into the CREATE frame, and set a "created-in-same-tx" marker that survives initcode and makes SELFDESTRUCT delete the account.
Hypothesis: a client without explicit coverage for prefunded future-address CREATE+SELFDESTRUCT might fail to mark the account "created," leave the flag un-rolled-back on a child revert, or double-count on nested CREATE.
No consensus divergence. Five follow-up vectors flagged: (1) nethermind's non-journaled `CreateList` under CREATE2 revert→retry, (2) erigon's `IsNewContract` 7702-delegation guard, (3) besu `AbstractCreateOperation.complete` unconditional child-creates merge, (4) tx-boundary reset sanity, (5) EIP-7708 burn-log parity for self-beneficiary.
See [item39/README.md](item39/README.md).

### 40. Besu explicit test: prefunded address + same-tx create+selfdestruct

**Status:** no-divergence-pending-fuzzing — audited 2026-04-20.
Following the narrowed EIP-6780 hypothesis from [item39/README.md](item39/README.md), Besu was tested with explicit unit tests for the prefunded-address CREATE+SELFDESTRUCT case (external beneficiary and self-beneficiary variants).
Hypothesis: Besu might fail to delete the contract account or mishandle the prefunded balance in one of the two variants, diverging from go-ethereum's behavior.
Both Besu tests pass (`BUILD SUCCESSFUL`): account deleted, balance correctly transferred or burned in each case.
See [item40/README.md](item40/README.md).

### 41. Besu structured 256-bit ADDMOD/MULMOD matrix

**Status:** no-divergence-pending-fuzzing — audited 2026-04-20.
Following random stress tests in [item37/README.md](item37/README.md), a deterministic structured matrix was constructed: all 64 normalization-shift values (0–63) × sparse/dense top-limb families × boundary operands.
Hypothesis: a specific normalization shift value could trigger a reducer error not caught by random testing, producing wrong ADDMOD/MULMOD results.
All 64 shift values × full operand matrix pass vs Java `BigInteger` (`BUILD SUCCESSFUL`); Besu UInt256 fork hypothesis substantially weakened.
See [item41/README.md](item41/README.md).

### 42. BLAKE2f malformed final-flag gas path

**Status:** no-divergence-pending-fuzzing — audited 2026-04-20.
geth/reth/ethrex derive gas from `rounds` before rejecting an invalid final flag, while besu/nethermind return `0` gas at the precompile interface — two different quoted costs for the same invalid input.
Hypothesis: if clients charge different gas amounts on failure, a malformed BLAKE2f CALL could leave different remaining gas in the frame, forking execution.
Call-site review shows all clients burn the full forwarded call gas on any non-revert precompile failure regardless of the quoted cost — no observable fork.
See [item42/README.md](item42/README.md).

### 43. EIP-7702 invalid authorization tuples are skipped, not transaction-invalid

**Status:** no-divergence-pending-fuzzing — audited 2026-04-20.
EIP-7702 requires invalid/state-invalid authorization tuples to be silently skipped while the containing transaction proceeds — each client implements this skip logic independently in different languages.
Hypothesis: one client might invalidate the entire transaction when encountering a bad tuple (wrong chain ID, bad signature, nonce mismatch), diverging from the skip semantics.
All five clients use `continue`-style tuple skipping; non-empty `authorization_list` keeps the tx valid; no divergence.
See [item43/README.md](item43/README.md).

### 44. reth/revm raw bytecode decoding reserves the full `0xef01` prefix family

**Status:** divergence-confirmed — audited 2026-04-20.
reth/revm `Bytecode::new_raw_checked` rejects any `0xef01`-prefixed bytecode that is not exactly 23 bytes with `0xef0100` prefix; other four clients treat non-23-byte `0xef01...` as ordinary legacy code.
Reachable via custom genesis/prestate injection; EIP-3541 blocks new deployments; mainnet scan of 2,301,834 contracts found 0 candidates.
Reproducer: `item15/verify_fork/src/bin/eip7702_prefix.rs`; mainnet scanner: `item44/scan_mdbx`.
See [item44/README.md](item44/README.md).

### 45. Transaction validation differences — sender-bytecode allowance with malformed `0xef01...` code

**Status:** divergence-confirmed — audited 2026-04-20.
reth/revm rejects any `0xef01...` sender code that isn't exactly a valid 23-byte delegation designator at state-load time (`Bytecode::new_raw_checked`); other four clients accept the state and reject only the transaction.
Fork shape: other four → post-tx state = prestate (tx rejected); reth → state load fails (client refuses to run the test or block).
Reproducer: `item15/verify_fork/src/bin/eip7702_prefix.rs`; reachable only via custom prestate injection (EIP-3541 blocks live deployment).
See [item45/README.md](item45/README.md).

### 45a. Intrinsic gas vs EIP-7623 floor cost ordering

**Status:** no-divergence-pending-fuzzing — audited 2026-04-20.
geth/reth/ethrex check intrinsic then floor sequentially; besu/nethermind combine them into a single `Math.max` check — producing 4 different error taxonomies for the same reject condition.
Hypothesis: a client testing `gas_limit >= intrinsic` before `max(intrinsic, floor)` could admit a tx that others reject, or vice versa.
Source-reviewed revm `GasParams::initial_tx_gas` (`gas_params.rs:748-783`), besu `transactionIntrinsicGasCost + baselineGas + transactionFloorCost` (`FrontierGasCalculator.java:133-180` + `PragueGasCalculator.java:59-109` + `MainnetTransactionValidator.java:257-273`), and ethrex `get_intrinsic_gas + get_min_gas_used` (`utils.rs:444-562`): all three compute `intrinsic = 21000 + 4*zero + 16*nonzero + 2400*addr + 1900*storage + 25000*authList + [create:32000+2*words]` and `floor = 21000 + 10*(zero + 4*nonzero)` — algebraically identical. EIP-7702 per-auth refund also uniform (12500). Overflow handling via `clampedAdd`/`checked_add`/bounded u64 in all clients; unreachable on mainnet gas ranges. Error-type divergence remains non-forking under EF state-test post-state comparator.
See [item45a/README.md](item45a/README.md).

### 45b. Blob tx (type-3) base-fee interaction

**Status:** divergence-confirmed — audited 2026-04-20.
reth/revm's `fake_exponential` uses raw `u128` with no overflow guards; all other clients use BigInt/UInt256-with-checks — intermediate product overflows at `excess_blob_gas = 284,284,039`, producing a 5-vs-1 BLOBBASEFEE divergence.
A type-3 tx with `max_fee_per_blob_gas` between the wrapped (reth) and true (others) values is admitted by reth but rejected by the other four; a simple `BLOBBASEFEE; SSTORE` contract also forks without a blob tx.
Empirically verified: geth/ethrex/nethermind/erigon return `0x3bbda7948f00dc18b8f7c`; revm returns `0x1d8c0441779f6484bb28a` (see `item45b/blobbasefee_divergence.json`).
See [item45b/README.md](item45b/README.md).

### 45c. Chain-ID mismatch and type-4 tx validation ordering

**Status:** no-divergence-pending-fuzzing — audited 2026-04-20.
Empty `authorization_list`, `to = None`, and chain-ID mismatch are three type-4 tx rejection paths; each client uses a different code layer (decoder vs validator vs pool) to enforce them.
Hypothesis: a client that decodes-then-executes an empty-list type-4 tx as a type-2 tx would admit it while others reject, diverging on the post-state.
All 5 clients reject identically; only error-type strings differ (non-forking).
See [item45c/README.md](item45c/README.md).

### 46. Besu MULMOD 512-bit intermediate

**Status:** no-divergence-pending-fuzzing — audited 2026-04-20.
Besu hand-rolls 512-bit intermediate arithmetic for `MULMOD` (Knuth `modReduceNormalised` + `mulSubOverflow` + `addBack`); other clients use library `BigInteger`/`uint256`.
Hypothesis: a latent bug in the `addBack` correction step (similar to the #10078 regression) could produce wrong `MULMOD` results on specific 256-bit edge cases.
Standalone differential tester (`item46/TestMulMod.java`) ran 4,331 cases across six targeted sub-paths plus random fuzz — zero failures.
See [item46/README.md](item46/README.md).

### 47. Besu ADDMOD overflow edge

**Status:** no-divergence-pending-fuzzing — audited 2026-04-20.
Besu's `ADDMOD` handles sum-crosses-2^256 with its hand-rolled `UInt256` arithmetic; other clients use library types.
Hypothesis: the carry/overflow path for `a + b ≥ 2^256` with narrow moduli could produce wrong results.
All four concerns (64/128-bit modulus, both-max operands, `m = 2^255 ± k`, `m = 1`) covered by `item46/TestMulMod.java` — zero failures.
See [item47/README.md](item47/README.md).

### 48. SELFDESTRUCT (EIP-6780) on prefunded future address — cross-client

**Status:** no-divergence-pending-fuzzing — audited 2026-04-20.
EIP-6780 deletes a contract created and selfdestructed in the same tx; edge case: the future CREATE address is pre-seeded with balance in the prestate.
Hypothesis: clients might diverge on whether the prefunded balance is transferred to the beneficiary or burned/retained when the same-tx-created contract selfdestructs.
All 5 clients transfer the prefunded balance to the beneficiary and remove the account; empirically confirmed on geth via `selfdestruct_prefunded_create.json`.
See [item48/README.md](item48/README.md).

### 49. SELFDESTRUCT (EIP-6780) + CREATE in same tx, self-beneficiary

**Status:** no-divergence-pending-fuzzing — audited 2026-04-20.
Variant of [item48/README.md](item48/README.md): initcode uses `ADDRESS; SELFDESTRUCT` so the contract selfdestructs to itself as beneficiary.
Hypothesis: a self-to-self balance transfer in the same-tx-created path could be handled differently (double-credit, no-op, or missed zeroing) across clients.
All 5 clients zero the balance and remove the account via different but equivalent code paths; empirically confirmed on geth.
See [item49/README.md](item49/README.md).

### 50. BLAKE2f rounds edge cases

**Status:** no-divergence-pending-fuzzing — audited 2026-04-20.
ethrex, nethermind, and besu all hand-roll BLAKE2b compression (ethrex portable + aarch64 + x86_64.s; nethermind scalar + AVX2 + SSE41; besu keep-network-derived + optional native); geth/erigon use Go stdlib `golang.org/x/crypto/blake2b.F`; reth uses `blake2b_simd`.
Hypothesis: a SIGMA-permutation, IV, G-rotation, or SIMD lane-shuffle bug in a hand-rolled path could produce a differing output for non-EF inputs.
All six hand-rolled paths source-audited against RFC 7693: IV ✓, SIGMA/PRECOMPUTED ✓, G rotations (32/24/16/63) ✓, final XOR ✓, rounds-loop termination ✓, rounds=0 + f-flag ✓. No divergence observed. Residual gap (SIMD-specific message shuffles surviving EF vectors but diverging elsewhere) is narrow; a random differential harness vs `blake2b_simd` would close it quantitatively.
See [item50/README.md](item50/README.md).

### 51. EXP opcode gas calculation

**Status:** no-divergence-pending-fuzzing — audited 2026-04-20.
Each client computes EXP gas via a different formula (`bitLen/8`, `log2floor/8+1`, `32-LeadingZeros/8`), any of which could diverge for zero exponent if it reaches the byte-length=1 branch instead of 0.
Hypothesis: a client that treats exponent=0 as having 1 byte would charge 60 gas instead of 10, producing a different coinbase balance and state root.
All 5 use equivalent zero-safe paths; empirically verified via `exp_gas_zero_exponent.json` on geth (gas=10 ✓).
See [item51/README.md](item51/README.md).

### 52. Empty account handling (EIP-161) — **CONFIRMED FORK (ethrex)**

**Status:** divergence-confirmed — audited 2026-04-20.
ethrex's `gen_db.rs` uses `removed = is_empty_now && !was_empty` — the `!was_empty` guard prevents removal of pre-existing empty accounts; all 5 other clients remove any touched+empty account regardless of initial state.
Hypothesis: a state test that pre-seeds an empty account and touches it (value=0 transfer or inner CALL) produces different post-state roots between ethrex and the other 5.
Empirically confirmed (5-vs-1 split): geth/besu/reth/nethermind/erigon delete the account; ethrex leaves it (root `0xc357e0ff...` vs `0x8c9eb0b4...`).
See [item52/README.md](item52/README.md).

### 53. Access list gas (EIP-2929/EIP-2930)

**Status:** no-divergence-pending-fuzzing — audited 2026-04-20.
All six clients apply identical 2400/1900 constants and the spec's per-entry gas formula; warm-set deduplication is universal.
Hypothesis: divergence in prewarm scope (delegation target, fork-keyed precompile range, or reth/revm lazy-first-access vs explicit prewarm) could cause different gas charges for subsequent accesses.
All three prewarm-scope candidates resolved as false alarms — prewarm sets converge after authorization application across all clients.
See [item53/README.md](item53/README.md).

### 54. Precompile gas on OOG

**Status:** no-divergence-pending-fuzzing — audited 2026-04-20.
All six clients share the invariant: any precompile failure (OOG, run-error, calldata parse failure) burns the full supplied gas at the call frame; no remaining gas is refunded.
Hypothesis: MODEXP size-check ordering (Osaka EIP-7823), gas-cap overflow on extreme inputs, or reth/revm internal wrapping could produce a different post-state.
Candidate (3) reth/revm resolved via external source fetch; candidates (1) and (2) are Osaka/extreme-input concerns not reachable on Prague mainnet.
See [item54/README.md](item54/README.md).

### 55. EIP-3529 gas refund cap (post-execution refund application)

**Status:** no-divergence-pending-fuzzing — audited 2026-04-20.
All six clients apply the same cap formula `min(refundCounter, gasUsed/5)` then enforce the Prague floor gas; differences are internal field names and expression ordering, not observable consensus output.
Hypothesis: nethermind's explicit `!substate.IsError` gate, revm's pre-floor receipt capture, or SSTORE refund rollback across nested REVERTs could diverge from the other clients.
All candidates closed as non-forking for Prague mainnet; four followup fuzzing candidates recorded (REVERT rollback, 7702 refund isolation, receipt metadata, SSTORE deep-nesting).
See [item55/README.md](item55/README.md).

### 56. SSTORE refund rollback across call-frame REVERT boundaries

**Status:** no-divergence-pending-fuzzing — audited 2026-04-20.
Four distinct structural patterns (shared-counter+journal, per-frame+commit-on-success, hybrid UndoScalar, linked-list substate) all produce identical consensus output: only un-reverted SSTORE clears count toward the tx-end refund cap.
Hypothesis: divergence in per-frame refund isolation mechanism (e.g. besu's UndoScalar ordering, ethrex's deep Box chain, nethermind's not-committed vs rolled-back pattern) could leak reverted refunds into the parent frame.
All patterns converge on correct isolation; five structural followup candidates recorded (besu exceptional-halt ordering, ethrex deep recursion, revm silent-discard perf, nethermind tracer risk, SubRefund underflow).
See [item56/README.md](item56/README.md).

### 57. EIP-7702 EXTCODESIZE / EXTCODECOPY / EXTCODEHASH on delegated accounts

**Status:** no-divergence-pending-fuzzing — audited 2026-04-20.
All six clients store the 23-byte `0xef0100||target` designator verbatim; EXT* opcodes read the raw stored code without resolving the delegation (nethermind enforces this explicitly via `followDelegation: false`; others implicitly).
Hypothesis: a client that auto-resolves delegation for EXT* would return the target's code length/hash/bytes instead of 23/keccak(designator)/designator, producing different stack values and post-state.
No divergence found; nethermind's EXTCODESIZE peephole optimization also verified consensus-safe for delegated accounts. Four edge-case fuzzing candidates recorded.
See [item57/README.md](item57/README.md).

### 58. EIP-1153 TLOAD/TSTORE transient storage rollback across REVERT and tx-end clearing

**Status:** no-divergence-pending-fuzzing — audited 2026-04-20.
Three implementation families (shared-map+journal, tx-level undo-log+per-frame marks, linked-list substate) all implement the same three invariants: STATICCALL write-protection halt, REVERT rollback, and tx-end clearing.
Hypothesis: divergence in rollback mechanism (besu's UndoTable same-slot overwrite, ethrex's HashMap extend order, nethermind's `_intraTxCache` rebuild) or missed tx-end clear could leak transient state.
No forking divergence found; five fuzzing vectors flagged (besu nested TSTORE, ethrex extend order, nethermind cache rebuild, cross-tx bleed, EIP-7702+TSTORE interaction).
See [item58/README.md](item58/README.md).

### 59. Prague system contracts (EIP-2935 / EIP-4788 / EIP-7002 / EIP-7251 / EIP-6110 / EIP-7685)

**Status:** no-divergence-pending-fuzzing — audited 2026-04-20.
Six independent per-client implementations of the Prague block-boundary system-call mechanism (caller=0xfffe, gas=30M, fees=0, access-list prewarm, empty-output skip, EIP-7685 requests-root `sha256(sha256(r_i)||...)`).
Hypothesis: divergent address constants, request-type-prefix bytes, requests-hash algorithm, empty-code fallback, or call-failure semantics would produce a different `requestsHash` header field or a different post-state after any Prague block.
No forking divergence found; **two structural differences flagged**: (1) nethermind (`BlockhashStore.cs:21-32`) and erigon (`eip2935.go:29-50`) bypass the EVM for EIP-2935 and write the ring-buffer slot directly, while geth/besu/ethrex/revm dispatch a real system call through the predeploy bytecode — current-fork inert but reachable via misdeployed or future-amended bytecode; (2) geth `processRequestsSystemCall` (`state_processor.go:295`) uses `ret, _, _ :=` and silently swallows withdrawal/consolidation REVERT errors, producing a block with malformed request bytes where nethermind/besu/ethrex/erigon reject the block — reachable only via adversarially-deployed queue contracts. Five fuzzing vectors recorded (F1–F5: perturbed EIP-2935 bytecode, reverting queue bytecode, requests-hash sort-order, beacon-root null handling, 8191-block ring-buffer wraparound).
See [item59/README.md](item59/README.md).

### 60. EIP-4895 Beacon-Chain Push Withdrawals

**Status:** no-divergence-pending-fuzzing — audited 2026-04-21.
Six-client bit-for-bit comparison of the Shanghai withdrawal pipeline: Gwei→Wei conversion (`×10^9`), body RLP (`[Index, Validator, Address, Amount]`), `withdrawals_root` MPT (key=`RLP(idx)`, value=RLP(withdrawal)), and post-block ordering vs Prague EIP-7002 / EIP-7251 system calls.
All constants, encodings and trie-key formats match exactly. **Two structural differences flagged:** (1) post-block ordering splits 5-vs-2 — {besu, revm, reth (likely, via `alloy_evm`), nethermind, erigon} apply withdrawals BEFORE Prague requests; {geth (`state_processor.go:57-130`), ethrex (`levm/mod.rs:231-238, 346-356, 571-578` — explicit "must match geth" comments)} apply withdrawals AFTER. Not observable under canonical predeploy bytecode (EIP-7002/7251 contracts don't read `SELFBALANCE`); observable via perturbed bytecode or a future system contract that reads validator-address balance. (2) Ethrex alone filters `amount > 0` in `process_withdrawals` (`levm/mod.rs:1906-1931`) — never touches zero-amount recipients; all other clients touch and rely on EIP-161 cleanup. For nonexistent or non-empty recipients this yields identical state roots, but for a **pre-existing empty account** (`nonce=0, balance=0, code=empty`) ethrex's filter combines with the `gen_db.rs:386-387` `!was_empty` guard (item #52) to retain the empty entry where the canonical five delete it — a new fuzz surface for the same ethrex EIP-161 bug.
Six fuzzing vectors recorded (F1 perturbed predeploy bytecode; F2 zero-amount withdrawal to pre-existing empty account — item #52 surface via withdrawals; F3 zero-amount to nonexistent address negative test; F4 16-entry duplicate-address mix; F5 `withdrawals_root` index-encoding boundary at 16; F6 future-fork system-contract balance-read).
See [item60/README.md](item60/README.md).

### 61. EIP-4844 blob transactions + EIP-7691 Prague blob-count increase

**Status:** no-divergence-pending-fuzzing — audited 2026-04-21.
**Re-confirms:** item #45b (revm/reth `fake_exponential` u128 overflow) under the Prague `update_fraction = 5_007_716`.
Nine-surface cross-client comparison of Prague blob mechanics: schedule constants (target=6, max=9, `update_fraction=5_007_716`), `excess_blob_gas` derivation, `fake_exponential`, `blob_gas_used` header validation, blob-tx validation (versioned hash, fee, list non-empty), balance-check, `BLOBHASH`/`BLOBBASEFEE` opcodes, and per-tx blob count.
Hypothesis: a divergence in any of the nine surfaces under Prague constants would produce a state-root or header-validation fork.
**No new divergence found.** The only splitting surface is `fake_exponential` u128 overflow in revm/reth — already catalogued as [item #45b](item45b/README.md) / D5; this audit re-confirms the split under the Prague `update_fraction` value. All other surfaces are unanimous: Prague has no spec per-tx blob cap (9-blob tx legal); the 6-blob per-tx cap is Osaka-only and correctly gated on `IsOsaka`/`Fork::Osaka`/`IsEip7594Enabled` by erigon, ethrex, nethermind, besu, and reth/revm's configurable `max_blobs_per_tx`.
Ten fuzzing vectors recorded (F1 Prague restatement of #45b u128 overflow; F2 9-blob single tx; F3 block cap 9 boundary; F4 versioned-hash byte 0 ≠ 0x01; F5 `max_fee_per_blob_gas = blob_gasprice − 1`; F6 `blob_gas_used` header mismatch / non-multiple; F7/F8 `excess_blob_gas` derivation clamp and target boundaries; F9 Cancun→Prague activation transition block; F10 BLOBHASH index `≥ 2^64`).
See [item61/README.md](item61/README.md).

### 62. CREATE / CREATE2 contract creation at Prague

**Status:** divergence-reproduced — audited 2026-04-21; live state-runner reproduction 2026-04-21.
Fourteen-surface comparison of the CREATE/CREATE2 pipeline across six clients: depth check, balance/nonce-bump ordering, address derivation (CREATE rlp, CREATE2 `0xff‖sender‖salt‖keccak(initcode)`), **EIP-2929 access-list prewarm before snapshot**, **EIP-684 / EIP-7610 collision**, Spurious Dragon `nonce=1`, value transfer, EIP-6780 mark-created, EIP-3541 `0xEF` reject, EIP-170 `MAX_CODE_SIZE=0x6000`, EIP-3860 `MAX_INITCODE_SIZE=0xC000`, code-deposit `200·len` gas.
**D-class finding:** revm/reth's `create_account_checkpoint` (`crates/context/src/journal/inner.rs:529`) checks only two conditions (`code_hash ≠ KECCAK_EMPTY ∨ nonce ≠ 0`) — **missing the EIP-7610 storage-root check** mandated at Prague. Geth (`core/vm/evm.go:458-464`), erigon (`execution/vm/evm.go:554`), besu (`ContractCreationProcessor.java:121-125`), nethermind (`Nethermind.State/WorldState.cs:313-319`), and ethrex (`crates/vm/levm/src/account.rs:113-115`) all check the three conditions (nonce ∨ code ∨ storage). Corroborating: `reth/.github/scripts/hive/expected_failures.yaml:26-100` lists ~50 failing EIP-7610 test variants, and `revm/bins/revme/src/cmd/{blockchaintest.rs:1073-1085,statetest/runner.rs:67-73}` explicitly skip the `paris/eip7610_create_collision` / `dynamicAccountOverwriteEmpty` / `create2collisionStorage` corpora. Unreachable on canonical mainnet (the ~25–28 pre-Spurious-Dragon `{storage≠∅,nonce=0,code=∅}` accounts all live at keccak-derived addresses — CREATE/CREATE2 collision requires a hash preimage); reachable on any custom-chain genesis that pre-allocates storage at CREATE/CREATE2-reachable addresses, and on all state-test fixtures. Similar in shape to [item #52](item52/README.md) (ethrex EIP-161 `!was_empty` deletion gate).
Twelve fuzzing vectors recorded (F1 EIP-7610 collision on storage-only pre-alloc (primary); F2 SELFDESTRUCT-then-CREATE2 under EIP-6780; F3 balance-only negative control; F4 nonce-bump irreversibility on collision; F5 EIP-2929 warm-list persistence after failed CREATE; F6/F7 `MAX_CODE_SIZE` / EIP-3541 `0xEF` boundaries; F8 EIP-3860 initcode-size 49152/49153; F9 depth-1024 vs collision ordering; F10 EIP-7702 delegation designator as code; F11 CREATE2 initcode-hash freshness; F12 sender nonce overflow).
**Live reproduction (2026-04-21):** ran fixture `stCreate2/create2collisionStorageParis.json` (CREATE2 colliding with pre-alloc `{nonce=0,code=∅,storage={0→1}}`) through in-tree state runners. revme (v13.0.0, built from this tree) FAILS with `StateRootMismatch` — `evmResult="Success: Return"`, `0x9e0c81…a610` vs expected `0xd8ab13…de0f`; geth `evm statetest` (v1.15.7) PASSES all 6 variants (3 data × Cancun+Prague); erigon `evm statetest` (v3.5.0-dev) PASSES all 6; ethrex `ef_tests-state` levm backend PASSES 2/2; ethrex's own bundled revm backend (`--revm`) FAILS with six `Post-state root mismatch on REVM runner, line: 636` — same fixture, same host process, backend swap flips the outcome, confirming the divergence is in revm's collision predicate (`inner.rs:529`) and not in test plumbing. Besu / Nethermind not re-run in this session (no pre-built evmtool/nethtest binary in-tree); code-path evidence stands.
See [item62/README.md](item62/README.md).

### 63. CALL / CALLCODE / DELEGATECALL / STATICCALL at Prague

**Status:** no-divergence-pending-fuzzing — audited 2026-04-21.
Sixteen-surface comparison of the four message-call opcodes across six clients: static+value rejection, CALLCODE exemption, DELEGATECALL/STATICCALL value semantics, value-transfer cost (9000), new-account surcharge (25 000) triggered on EIP-161 "empty" + CALL + value, cold/warm access (2600/100), **EIP-7702 single-hop delegation resolution with 2600/100 on the delegate**, EIP-150 63/64 ceiling, call stipend (2300), memory expansion, depth-1024 and `balance < value` soft-failure semantics, access-list journaling across exceptional-halt vs REVERT, EIP-3541 (not applicable to calls), EIP-8037 (Amsterdam-gated), EIP-7907 (Osaka-gated).
Hypothesis: the order-of-operations differs between clients (geth warms the target *before* the static+value check; revm/erigon/nethermind/besu/ethrex reject *first*), and several clients plumb post-Prague EIPs (8037 state-gas, 7907 large-code) behind fork gates that could leak into Prague execution.
**No new divergence found.** Every ordering difference terminates in the same observable state: on static+value rejection the halting frame's journal reverts the access-list entry geth added pre-check; on soft-failure (`balance < value` or depth≥1024) all six charge the 9000 value-transfer cost and refund the stipend before returning 0. EIP-7702 delegation is resolved single-hop in all six via the same 23-byte `0xef0100||addr` pattern, charged 2600 cold / 100 warm on the delegate uniformly across CALL/CALLCODE/DELEGATECALL/STATICCALL. CALLCODE's exemption from the static+value rejection is consistent (geth/erigon opcode-code exclusion; nethermind `typeof(TOpCall) != typeof(OpCallCode)`; revm/ethrex/besu subclass-override — only `CallOperation` carries the check).
Twelve fuzzing vectors recorded (F1 static+value with cold target — tests geth ordering; F2 cold target with tight gas; F3 cold 7702 delegate; F4 STATICCALL into 7702 delegate that SSTOREs; F5 `balance < value` soft failure; F6 new-account surcharge triggering; F7 DELEGATECALL apparent-value propagation; F8 CALLCODE exemption from static+value; F9 precompile warm-list; F10 cold-access at `gas = 2600` boundary; F11 self-CALL with value; F12 malformed 3-byte `0xef0100` stub as code — must not trigger delegation).
See [item63/README.md](item63/README.md).

### 64. Transaction validation pipeline + intrinsic gas at Prague

**Status:** no-divergence-pending-fuzzing — audited 2026-04-21.
Eighteen-surface comparison of the complete pre-execution transaction pipeline across six clients for all five tx types (0x00 legacy, 0x01 EIP-2930, 0x02 EIP-1559, 0x03 EIP-4844, 0x04 EIP-7702): type-byte acceptance, EIP-155 chain-ID, sender-EOA exemption for `0xef0100||addr` designators, nonce bound, `gas_limit ≤ block_gas_limit` (Osaka `TX_GAS_LIMIT_CAP = 16_777_216` dormant), London fee-cap, Cancun blob validation (versioned-hash `0x01`, `to ≠ nil`, non-empty list, blob-fee cap), EIP-7702 envelope, intrinsic-gas formula `21000 + 32000·create + nz·16 + z·4 + initcode(2/word) + access_list(2400·a + 1900·k) + 25000·auths`, EIP-7623 floor `21000 + (nz·4 + z)·10`, intrinsic + floor pre-check, intrinsic deduction, EIP-7702 auth-list application with `25000 − 12500 = 12500` per-existing-authority refund, post-execution floor bump.
Hypothesis: the many ordered steps (eighteen surfaces) and the five-tx-type matrix open space for a constant mismatch or a fork-gate leak — especially around EIP-7702 auth costs (7500 vs 12500 vs 25000) and the post-execution floor enforcement.
**No new divergence found.** All six clients uniform on intrinsic and floor formulae, the 25000 intrinsic / 12500 refund per auth, the `Exist(authority)` refund predicate (revm varies in shape but coincides in semantics — gates refund on "loaded and not empty-pre-existing"), blob-tx requirements, and the EIP-7702 envelope. ethrex carries a dormant `PER_AUTH_BASE_COST = 7500` constant (Amsterdam EIP-8037 split value) in `crates/vm/levm/src/constants.rs:90` but its Prague code path in `utils.rs:515-532` correctly selects `PER_EMPTY_ACCOUNT_COST = 25000` intrinsic + `REFUND_AUTH_PER_EXISTING_ACCOUNT = 12500` refund via the `fork >= Fork::Amsterdam` gate — the 7500 constant is reachable only under a hypothetical fork-gate inversion (D-class).
Eighteen fuzzing vectors recorded (F1/F4 intrinsic boundaries; F2/F3 floor boundaries with 100 nz calldata; F5/F6 EIP-7702 with fresh vs existing authorities — exercises 25000 vs 12500 charge; F7 invalid-auth chainId; F8 7702 `to = nil`; F9 empty auth-list; F10 chainId mismatch; F11 blob versioned-hash byte 0 ≠ 0x01 — re-verifies #61 F4; F12 blob `to = nil`; F13 non-delegation sender code; F14 valid 7702 sender code; F15 `gas_limit > block_gas_limit`; F16 non-empty non-delegation authority code — tests "empty or 7702"; F17 tx type 0x05; F18 authority = sender self-delegation).
See [item64/README.md](item64/README.md).

### 65. SSTORE / SLOAD gas schedule at Prague

**Status:** no-divergence-pending-fuzzing — audited 2026-04-21.
Eight-surface comparison of the EIP-2200 net-gas-metered SSTORE schedule × EIP-2929 cold/warm access × EIP-3529 clearing-refund 4800 + `1/5` cap × EIP-1706 sentry `gas ≤ 2300 → OOG` across six clients: sentry check, static-context rejection, cold/warm access-list prewarm, four dynamic-cost cases (noop=100 / create=20000 / clean-reset=2900 / dirty=100), six refund cases (clean-clear +4800, recreate −4800, delete-dirty +4800, revert-to-zero +19900, revert-to-nonzero +2800, noop 0), `1/5` refund cap, SLOAD cold/warm (2100/100), and journal rollback of access-list additions on OOG.
Hypothesis: SSTORE has the richest case matrix of any opcode (7 disjoint case paths crossed with cold/warm + revert/halt journaling), and per-client ordering of sentry / warm-up / cost-check / refund-update varies (besu warms before sentry; geth/erigon warm before cost-check; nethermind/revm/ethrex check sentry first). Each is a potential access-list-on-OOG bug.
**No new divergence found.** All six clients agree on every constant (20000/5000/2100/100/2300/4800/5/19900/2800) and every case-path assignment. Ordering differences are neutralised by snapshot-based journal rollback on OOG (same argument as item #63 for CALL ordering). ethrex carries an EIP-8037 (Amsterdam) state-gas reservoir path in `gas_cost.rs:419-454` and `stack_memory_storage_flow.rs:287-307` that swaps `SSTORE_STORAGE_CREATION = 20000` for `SSTORE_STORAGE_MODIFICATION = 2900 + 37568 state_gas` — dormant at Prague via `fork >= Fork::Amsterdam` gate (D-class under hypothetical fork-gate inversion, same shape as item #64's `PER_AUTH_BASE_COST = 7500`). Besu similarly has a `chargeStorageSetStateGas` hook in `SStoreOperation.java:114-119` that is a no-op before Amsterdam.
Nineteen fuzzing vectors recorded (F1-F3 sentry boundaries at 2299/2300/2301; F4-F9 the full SSTORE case matrix including F7 three-way refund rollback and F8/F9 revert-to-zero; F10 cold-SSTORE OOG journal rollback; F11 REVERT-preserves-access-list-but-not-refund; F12 STATICCALL rejection; F13/F14 refund-cap saturation & boundary; F15 TSTORE/SSTORE interleave — verifies transient storage doesn't warm persistent slot; F16 DELEGATECALL storage-namespace; F17 EIP-7702 delegate SSTORE storage-namespace; F18 SLOAD cold/warm baseline; F19 EIP-2930 tx-access-list prewarm interaction).
See [item65/README.md](item65/README.md).

### 66. EXTCODESIZE / EXTCODEHASH / EXTCODECOPY / BALANCE at Prague

**Status:** no-divergence-pending-fuzzing — audited 2026-04-21.
Nine-surface comparison of the four account-introspection opcodes BALANCE (0x31), EXTCODESIZE (0x3B), EXTCODECOPY (0x3C), EXTCODEHASH (0x3F) across six clients: EIP-2929 cold/warm (2600/100), pre-warmed precompile access, Berlin zero static cost, EXTCODECOPY word-copy (3·ceil(len/32)) + memory-expansion gas, EIP-7702 designator-non-resolution (EXTCODESIZE→23, EXTCODEHASH→`keccak256(0xef0100‖addr)`, EXTCODECOPY→raw 23-byte designator — contrast with CALL-family item #63 which DOES resolve single-hop), EIP-1052 empty-account EXTCODEHASH → 0 (not `keccak256("")`), EXTCODECOPY `len==0` access-warming semantics, journal rollback of access-list entries on OOG, and nethermind's `EXTCODESIZE ISZERO/GT/EQ` peephole fusion via `IsContract`.
Hypothesis: EIP-7702 split semantics (CALL resolves, EXTCODE* does not) is a high-risk asymmetry; nethermind's unique peephole optimization is a second fusion surface that must agree with the non-fused code path for 7702-delegated accounts.
**No new divergence found.** All six land on 100 warm / 2600 cold for BALANCE/EXTCODESIZE/EXTCODEHASH (composed differently — geth/erigon `100 + dynamic 0/2500`, besu `0 + 100/2600`, nethermind `0 + ConsumeAccountAccessGas(100/2600)`, revm single combined, ethrex `DEFAULT_STATIC 0 + DEFAULT_{WARM,COLD}_DYNAMIC`), and 100/2600 + 3·ceil(len/32) + memory-expansion for EXTCODECOPY. All six return the raw 23-byte 7702 designator for EXTCODE* (verified at source): geth `StateDB.GetCode/GetCodeSize/GetCodeHash`, erigon `GetCode*` (NOT `ResolveCode*`), besu `Account.getCode()` (stored designator), nethermind `GetCachedCodeInfo(…, followDelegation: false, …)`, revm `bytecode.original_bytes()` with `original_len = 23` for `Bytecode::Eip7702`, ethrex `get_account_code(addr).bytecode`. All agree on EIP-1052 empty-account → 0 using EIP-161 definition. Erigon's `MarkAddressAccess` and ethrex's `bal_recorder` are EIP-7928 BAL tracking (dormant at Prague); not consensus-affecting.
Twenty-three fuzzing vectors recorded (F1/F2 cold/warm BALANCE; F3 precompile pre-warmed; F4 cold EXTCODESIZE empty; F5 EXTCODESIZE of 7702-delegated → 23 not delegate's size; F6 EXTCODEHASH empty → 0 not `keccak256("")`; F7 precompile hash mainnet vs bare devnet; F8 EXTCODEHASH of 7702-delegated → `keccak256(designator)`; F9 EXTCODECOPY `len=0` still warms; F10 7702 partial copy with zero-pad; F11 large memory expansion; F12 warm/cold sequencing; F13 OOG between warm-up and state read — journal rollback; F14 post-SELFDESTRUCT-this-tx EXTCODESIZE (EIP-6780); F15 BALANCE of self post-SELFDESTRUCT; F16/F17 nethermind peephole with PC between and with 7702 delegation; F18 private-chain precompile shadowing; F19 overflow offsets in EXTCODECOPY; F20 non-contiguous memory region; F21 BALANCE inside STATICCALL; F22 tx-level access-list prewarm interaction with item #64; F23 dead account post-REVERT).
See [item66/README.md](item66/README.md).

### 67. LOG0 / LOG1 / LOG2 / LOG3 / LOG4 at Prague

**Status:** no-divergence-pending-fuzzing — audited 2026-04-21.
Ten-surface comparison of the LOG-family opcodes (0xA0–0xA4) across six clients: static-context rejection, stack pop ordering (`offset, len, topic_1, …, topic_n`), gas formula `375 + n·375 + 8·len + memory_expansion`, static-vs-gas-check ordering, memory read with zero-pad, log-record shape (`{address, topics[], data}`), per-frame log append, journal rollback on OOG after log emission, REVERT-truncates-logs, and EIP-7702 executing-address semantics (log's `address` is the designator account, not the delegate).
Hypothesis: LOG is a narrow surface (no state read, no account lookup, no access-list interaction) but the per-client pop-vs-gas-check ordering varies — besu pops offset/len before the static check; ethrex pops topics before the gas charge; geth's gas function `peeks` Back(1) for `mSize` rather than popping. All three are observationally equivalent by the same snapshot-rollback argument as item #63 (CALL ordering) and item #65 (SSTORE ordering).
**No new divergence found.** All six agree on `375 + n·375 + 8·len + memory_expansion` exactly, on the log-record shape (address = executing contract, 32-byte left-padded topics, raw data slice), on static-frame rejection with full-gas consumption, and on journal rollback semantics. For EIP-7702 delegated recipients the log's `address` is the designator account (matches DELEGATECALL's recipient semantics from item #63) — all six clients retrieve this via the same `scope.Contract.Address()` / `frame.getRecipientAddress()` / `env.ExecutingAccount` / `input.target_address()` / `current_call_frame.to` path used for SSTORE. Bloom-filter derivation (keccak256(address|topic) → 3 bits per 2048-bit filter) is block-assembly level and deferred; cross-referenced but not re-audited.
Nineteen fuzzing vectors recorded (F1-F3 boundary gas costs at offset/len edges; F4 LOG inside STATICCALL → halt all gas; F5 LOG inside CREATE — allowed; F6/F7 LOG in REVERT path, logs rolled back; F8 LOG from DELEGATECALL — address is outer caller; F9 LOG from 7702-delegation — address is designator account; F10 topic left-padding of 1-byte value; F11 empty-data LOG0; F12 LOG4 with 4 identical topics; F13 large memory-expansion OOG before log emission; F14 OOG after log emission same frame; F15 LOG in CALLCODE; F16 LOG data straddling memory boundary; F17 gas-exact boundary at `375 + n·375 + 8·len + mem_cost - 1`; F18 receipt-bloom derivation parity cross-check; F19 log ordering across multiple nested CALL frames).
See [item67/README.md](item67/README.md).

### 68. KECCAK256 (0x20) at Prague

**Status:** no-divergence-pending-fuzzing — audited 2026-04-21.
Nine-surface comparison of the KECCAK256 opcode across six clients: stack pop order `(offset, len)`, base + word gas formula `30 + 6·ceil(len/32) + memory_expansion`, ceiling-word arithmetic, `len == 0` memory-expansion fast-path (memory NOT expanded regardless of offset), `len == 0` hash result (`KECCAK_EMPTY = c5d2460...a470`), memory read with zero-pad past current memory, word-cost vs memory-cost charging order, base-gas charging mechanism, and big-endian 32-byte push.
Hypothesis: KECCAK256 is a narrow memory-only opcode (no state, no access list, no EIP-7702) but it is foundational — it backs CREATE2 address derivation, EXTCODEHASH, storage-slot hashing, and bloom filter. Any divergence in base/word constants, ceiling-word rounding, or `len == 0` handling propagates everywhere. Two structural differences to investigate: nethermind splits word-cost and memory-cost into two separate gas charges with two OOG checks; revm short-circuits `len == 0` to the `KECCAK_EMPTY` constant without invoking the hasher. Both observationally equivalent to the canonical behavior.
**No new divergence found.** All six agree on `Keccak256Gas = 30` and `Keccak256WordGas = 6` (named variously `Sha3`/`Sha3Word`, `KECCAK256`/`KECCAK256WORD`, `KECCAK25_STATIC`/`KECCAK25_DYNAMIC_BASE`, `KECCAK256_OPERATION_BASE_GAS_COST`/`KECCAK256_OPERATION_WORD_GAS_COST`), on ceiling-word rounding via `(len+31)/32` / `div_ceil(32)` / `Div32Ceiling`, on the `len == 0` memory no-op (geth `calcMemSize64WithUint`, besu `Memory.calculateNewActiveWords`, nethermind `CalculateMemoryCost`, revm `resize_memory!` skip, ethrex `calculate_memory_size`), and on `keccak256("") == KECCAK_EMPTY`. Geth/erigon use the `pop(), peek()` slot-reuse trick; besu/nethermind/revm/ethrex do a clean pop-then-push — same exit state.
Twenty-three fuzzing vectors recorded (F1 `len=0` short-circuit; F2/F3 single-word vs 33-byte ceiling boundary; F4 `offset=2^64-1, len=0` — does any client wrongly reject offset?; F5 massive word count overflow; F6 clampedAdd/SafeAdd overflow path; F7 non-aligned 65-byte; F8 partial memory extension; F9 post-MSTORE visibility; F10 zero-pad past previous memory; F11 KECCAK inside STATICCALL allowed; F12 KECCAK inside CREATE init-code; F13 two identical hashes — nethermind KeccakCache parity; F14 stack underflow + base-gas-charge ordering; F15 `offset+len` near `2^64` boundary; F16 empty memory len=0; F17/F18 gas-exact 30 / OOG at 29; F19 7702-delegation frame — no effect; F20 post-MCOPY; F21 post-RETURNDATACOPY; F22 well-known hash cross-check; F23 single-byte hash).
See [item68/README.md](item68/README.md).

### 69. EXP (0x0A) at Prague

**Status:** no-divergence-pending-fuzzing — audited 2026-04-21.
Nine-surface comparison of the EXP opcode across six clients: stack pop order `(base, exp)` with exp on top, base gas 10, per-byte gas 50 (post-Spurious-Dragon), `byteLen(0) == 0` zero-exp no-word-cost convention, byte-count formula equivalence across five syntactically different idioms (`(BitLen+7)/8` / `BitLenToByteLen` / `(bitLength+7)/8` / `CountLeadingZeros>>3 then 32-lz` / `log2floor/8+1` / `bits+7)/8`), base-vs-word gas ordering, exponentiation semantics `base^exp mod 2^256`, stack delta −1, and absence of memory/state/access-list/7702 interaction.
Hypothesis: EXP's byte-length primitive is implemented six different ways — any off-by-one would shift gas by 50. Include an algebraic equivalence proof to rule this out. Also: nethermind charges base 10 BEFORE popping, so if a frame has exactly 10 gas and EXP has stack underflow, nethermind consumes 10 first then halts; others halt leaving 10. Under halt-consumes-all-gas at the frame level this is identical at the transaction level.
**No new divergence found.** All six agree on `ExpGas = 10` and `ExpByte = 50` (named variously `ExpByteEIP158`, `ExpByteEIP160`, `ExpByteEip160`, `EXP_DYNAMIC_BASE`, `EXP_OPERATION_BYTE_GAS_COST`, `gas_params[exp_byte_gas]`). All five byte-count formulas are algebraically equivalent: for non-zero `e` with bit length `b`, all reduce to `⌈b/8⌉`; for `e == 0`, all yield 0 word cost (geth/besu/ethrex via `bitlen==0`, nethermind via `leadingZeros==32` early return, revm via `is_zero()` short-circuit). Nethermind's `0^0=1` path goes through the exponent-zero branch (pushes 1 immediately); others compute `0^0` via library semantics (`UInt256.Exp`, `BigInteger.modPow`, `U256::pow`, `overflowing_pow`) — all return 1. Nethermind's `1^x=1` is a further short-circuit. All short-circuits are consensus-neutral.
Eighteen fuzzing vectors recorded (E1 `0^0=1`; E2 `0^1=0`; E3 `1^large`; E4 `2^255`; E5 `2^256` wraps to 0; E6 max-max; E7/E8 bit-position boundary; E9 byte-boundary byteLen — bitlen 248 vs 249; E10/E11 stack underflow + base-gas-before-pop divergence surface (nethermind vs others); E12 EXP in STATICCALL; E13 EXP in CREATE; E14/E15 gas-exact boundary; E16 `2^128^2` wraps; E17 `2^256` wraps via 2-byte exp; E18 small-base modular reduction).
See [item69/README.md](item69/README.md).

### 70. SELFDESTRUCT (0xFF) at Prague (post-EIP-6780)

**Status:** no-divergence-pending-fuzzing — audited 2026-04-21.
Eleven-surface comparison of SELFDESTRUCT at Prague across six clients: static-context rejection, stack pop (1 beneficiary address, top 96 bits masked), static gas 5000, cold/warm access 2600/0, new-account gas 25000 (iff beneficiary empty AND contract has balance > 0), post-EIP-3529 refund suppression (0), EIP-6780 deletion gate (delete iff same-tx-created), 2×2 balance-transfer matrix `(sameTxCreate? × selfBeneficiary?)` with balance-burn on (Y,Y) and no-op on (N,Y), journal rollback on REVERT, deferred-deletion timing (code stays callable until end-of-tx), and EIP-7702 executing-address implications.
Hypothesis: SELFDESTRUCT has the largest spec-to-implementation gap of any Prague opcode — a simple 2×2 truth table implemented six structurally different ways. The Case B (self==beneficiary AND newContract → balance BURNED) and Case D (self==beneficiary AND !newContract → NO-OP) edge cases are where naive `SubBalance + AddBalance + mark-destroyed` orderings can diverge. Verify each client's structural choice preserves the canonical 2×2 state transition.
**No new divergence found.** All six clients implement EIP-6780 correctly. Structural choices: geth/besu use `universal Sub+Add + gate zeroing on destroyed`; erigon uses `explicit 2×2 branching skipping AddBalance in self-to-self newContract`; nethermind has an explicit Case-D early-return `goto Stop` before SubtractFromBalance; revm guards `if address != target` around the transfer inside the journal; ethrex relies on `transfer(to, to, bal)` being net-zero for self-to-self and then gates the balance-zero on `is_account_created(to)`. All produce identical state in all 4 cells. Gas: 5000 + 2600/0 + 25000/0. No refund. Besu's EIP-8037 state-gas hook and EIP-7708 transfer-log emitter are Prague-dormant; erigon's/ethrex's Amsterdam log emission branches are gated behind `IsAmsterdam`/`fork >= Amsterdam` (dormant at Prague). Refund (24000) is code-present but evaluates to zero at Prague.
Twenty-four fuzzing vectors recorded (S1-S4 the four 2×2 cells; S5 STATICCALL rejection; S6-S8 new-account-charge matrix; S9 precompile beneficiary; S10 SELFDESTRUCT-then-CALL-back-to-same-contract (code still executable); S11/S12 CREATE2-sibling SELFDESTRUCT, and CREATE2-after-SELFDESTRUCT with same salt; S13/S22 REVERT rollback; S14 multi-SELFDESTRUCT beneficiary warming; S15 SELFDESTRUCT to 7702-delegated EOA; **S16 SELFDESTRUCT by a 7702-delegated EOA — executing address is designator, always Case C/D since EOA never newContract**; S17 double-SELFDESTRUCT; S18-S20 gas-exact boundaries; S21 0xef-prefixed code (3541 inapplicable); S23 nested-frame warming; S24 CREATE-then-SELFDESTRUCT same tx).
See [item70/README.md](item70/README.md).

### 71. BLOCKHASH (0x40) at Prague

**Status:** no-divergence-pending-fuzzing — audited 2026-04-21.
Eleven-surface audit of BLOCKHASH across six clients: stack shape, static gas 20, underflow handling, gas check, requested-number decoding (five distinct u256→u64 strategies), 256-block lookback window, five zero-return triggers, hash retrieval via host `GetHash`, tracing hooks, EIP-2935 history-contract parallel access path, and frame continuation.
Hypothesis: BLOCKHASH is semantically simple but has the widest variety of u256-to-native decoding strategies: geth/erigon use `Uint64WithOverflow` flag, revm uses `checked_sub` on `U256`, ethrex uses `u64::try_from().ok().take_if(closure)`, nethermind clamps via `a > long.MaxValue ? long.MaxValue : (long)a`, besu uses `trimLeadingZeros + size > 8`-reject + signed `toLong()`. Each must produce identical zero-return decisions across the full u256 decision tree. Additionally: EIP-2935 at Prague is a parallel path (system contract at `0x...2935`), NOT an opcode modification — the 256-window is unchanged.
Finding: all six clients agree on the 256-block inclusive window `[C-256, C-1]`, agree on zero-return for future/self/overflow/too-old, and use five observationally-equivalent decoding paths. Besu's signed `toLong()` quirk on `n = 2^63` is caught by its `soughtBlock < 0` check. Low-C clamping (`C < 256`) is handled by geth/erigon's `upper < 257 ? 0` branch and by revm/ethrex's subtraction-only formulation that can't underflow.
Thirty fuzzing vectors recorded (H1-H4 happy-path window boundaries; Z1-Z9 zero-return triggers including block-0/1/255/256/257 edge cases; O1-O6 u64-overflow paths with the `2^63` besu-signed edge case; G1-G3 gas-exact and stack-underflow ordering; C1-C5 contextual probes including CREATE init-code, STATICCALL, pre-REVERT; X1-X3 EIP-2935 cross-path parity; P1-P3 priority probes). Priority vectors: **O3** (besu signed-long on 2^63), **P1** (u64::MAX near block u64::MAX), **X1-X3** (EIP-2935 cross-path parity at Prague).
See [item71/README.md](item71/README.md).

### 72. CALLDATACOPY / CODECOPY / RETURNDATACOPY / MCOPY at Prague

**Status:** no-divergence-pending-fuzzing — audited 2026-04-21.
Eleven-surface audit of the word-copy family across six clients at Prague. All four opcodes share the gas formula `3 + 3·ceil(len/32) + memory_expansion` but differ on source (calldata / code / return-data / memory), source-bounds policy (saturate+zero-pad for the first three; strict-bounds-halt for RETURNDATACOPY), and overlap semantics (MCOPY is memmove-equivalent).
Hypothesis: the word-copy family has four potential divergence surfaces — (a) RETURNDATACOPY's bounds-check vs gas-charge ordering (besu/revm check first; geth/erigon/nethermind/ethrex charge gas first); (b) u256→u64 saturation strategy for the source offset (five distinct encodings, same variety as BLOCKHASH #71); (c) MCOPY memory-expansion must use `max(dst, src) + len`, not separate dst/src expansions; (d) MCOPY must use memmove semantics (not memcpy) for overlap correctness.
Finding: all six clients agree on semantics across all four opcodes. The bounds-check ordering difference is observationally equivalent under frame-level all-gas-burn on halt. All six use memmove for MCOPY (via `Memory.Copy`/`memmove`/`MutableBytes.copy`/`copy_within`/`Span.CopyTo`-with-ordering). Subtle but confirmed: RETURNDATACOPY with `len=0` AND `srcOffset > |R|` halts in all six clients — the strict bounds check applies even at zero length. EIP-7702 delegation is NOT followed by CODECOPY (CODECOPY reads the 23-byte designator of a delegated EOA, distinct from EXTCODECOPY).
Twenty-eight fuzzing vectors recorded (C1-C8 CALLDATACOPY paths including DELEGATECALL calldata forwarding and u256::MAX saturation; K1-K5 CODECOPY paths including CREATE init-code and EIP-7702 designator; R1-R10 RETURNDATACOPY including the zero-len-bounds-check subtlety and REVERT-populated buffer; M1-M7 MCOPY with forward/backward overlap and source-dominant expansion; G1-G4 gas-exact boundaries; P1-P4 priority probes). Priority vectors: **P1** (RETURNDATACOPY bounds-before-gas surface), **P2** (MCOPY overlap memmove correctness), **P3** (source-offset saturation on u256::MAX), **P4** (EIP-7702 delegation non-follow for CODECOPY).
See [item72/README.md](item72/README.md).

### 73. MLOAD / MSTORE / MSTORE8 at Prague

**Status:** no-divergence-pending-fuzzing — audited 2026-04-21.
Eleven-surface audit of the three memory-primitive opcodes across six clients at Prague. All three share gas formula `3 + memory_expansion`; MLOAD/MSTORE access 32 bytes, MSTORE8 accesses 1 byte (the LSB of the 256-bit stack value). MSTORE8 expansion uses +1 byte but rounds up to 32-byte word boundaries.
Hypothesis: The narrowest audited opcode family so far — three opcodes, no host interaction, no state. Primary divergence surfaces: (a) u256→u64 offset decoding (same five-way variety as BLOCKHASH #71), (b) MSTORE8 LSB extraction (five different byte-access idioms), (c) memory-expansion ceiling-word rounding must be +1-byte width for MSTORE8, +32-byte width for MLOAD/MSTORE.
Finding: all six clients agree on semantics. Five MSTORE8 LSB-extraction encodings confirmed observationally equivalent: geth/erigon `byte(val.Uint64())`, besu `value.get(value.size()-1)` with size-guard, nethermind `PopByte()` via `Unsafe.Add(ref bytes, 31)`, revm/ethrex `value.byte(0)` (alloy LE convention). Memory-expansion ceiling-word table verified for MSTORE8 (offset 0→mem 32, offset 32→mem 64, offset 63→mem 64, offset 64→mem 96). Offset-overflow handling uniform (halt for u256 > u64::MAX via memory-expansion gas path).
Twenty-five fuzzing vectors recorded (L1-L8 MLOAD including straddled-word and post-MSTORE reads; S1-S7 MSTORE aligned/unaligned/overflow; B1-B10 MSTORE8 LSB edge cases including 2^256-1 and PUSH2 stack values; P1-P5 priority probes). Priority vectors: **P1** (MSTORE8 LSB on value with distinct high/low bytes), **P2** (MSTORE8 on zero-padded Bytes — besu size-guard path), **P4** (MLOAD after MSTORE at non-overlapping offset).
See [item73/README.md](item73/README.md).

### 74. JUMP / JUMPI / JUMPDEST / PC / GAS at Prague

**Status:** no-divergence-pending-fuzzing — audited 2026-04-21.
Eleven-surface audit of the control-flow primitive opcodes (0x56-0x5B band minus MSIZE) across six clients at Prague. All five opcodes share uniform gas costs (JUMP=8, JUMPI=10, PC=2, GAS=2, JUMPDEST=1). EOF control flow (JUMPF/RJUMP/RJUMPI) is Osaka+, out of scope. No Pectra EIP touches this opcode family.
Hypothesis: three primary divergence surfaces — (a) u256→code-index decoding (five distinct idioms, same variety as BLOCKHASH #71), (b) jumpdest analysis algorithm (six different data structures: geth/erigon bitvec, besu/nethermind long[], revm BitVec<u8>, ethrex sorted Vec<u32> with binary search), (c) interpreter-loop PC convention (pre-increment vs post-fetch) affecting where "-1" arithmetic lives in the handler.
Finding: all six clients agree on semantics. Five u256-decoding encodings verified observationally equivalent: geth/erigon `Uint64WithOverflow`, besu `trimLeadingZeros().toInt()` with try/catch, nethermind `> int.MaxValue` then cast, revm `as_usize_saturated!`, ethrex `try_into().unwrap_or(usize::MAX)`. ethrex has a gas-accounting fusion (charges JUMP+JUMPDEST together, skips past JUMPDEST byte); converges to the same 9-gas total and target+1 PC. PC opcode pushes the PC of the PC opcode byte itself in all six (two idioms: pre-increment pc, post-fetch pc-1). GAS opcode pushes remaining-after-2-gas-base in all six. Jumpdest analysis end-of-code padding handled differently (geth +4 byte bitvec pad, revm +1 STOP + push_overflow, nethermind SIMD with scalar tail, ethrex Vec<u32> with no pad needed) but produces same verdict.
Twenty-five fuzzing vectors recorded (J1-J6 JUMP including u256::MAX target and 0x5B-inside-PUSH-immediate; I1-I6 JUMPI including condition=u256::MAX; D1-D3 JUMPDEST analysis traps; P1-P4 PC at various offsets; G1-G5 GAS including back-to-back and post-memory-expansion; X1-X5 priority probes). Priority vectors: **X1** (PUSH-immediate masking), **X2** (u256::MAX target exercising five decoding idioms), **X3** (end-of-code padding), **X4** (JUMPI overflow target with non-zero condition), **X5** (GAS + memory expansion interleaving).
See [item74/README.md](item74/README.md).

### 75. RETURN / REVERT / STOP / INVALID at Prague

**Status:** no-divergence-pending-fuzzing — audited 2026-04-21.
Eleven-surface audit of the four frame-exit opcodes across six clients at Prague. All four are zero-base-cost; RETURN and REVERT add memory-expansion dynamic gas; INVALID burns all remaining gas. No Prague delta. EIP-140 REVERT gas-refund semantics uniform. EIP-170 (24576-byte code limit) and EIP-3541 (0xEF prefix rejection) uniform for CREATE + RETURN.
Hypothesis: four primary divergence surfaces — (a) u256→offset/length decoding with special-casing when length==0 (three different short-circuit conventions: geth's calcMemSize64 zero-length early-return, besu's calculateNewActiveWords zero-numBytes early-return, revm/ethrex's explicit `if len != 0 { ... }` guard); (b) five different interpreter-loop exit signals (errStopToken vs State.CODE_SUCCESS vs EvmExceptionType.Stop vs InstructionResult::Stop vs OpcodeResult::Halt); (c) CREATE + exit-path matrix (STOP→empty code, RETURN→bytes, REVERT→no deploy, INVALID→no deploy + burn gas); (d) undefined-opcode handling (0xFE vs unassigned bytes treated identically).
Finding: all six clients agree on semantics across all four opcodes. RETURN/REVERT with offset=u256::MAX and len=0 verified to produce empty output with no OOG in all six (geth/erigon short-circuit in calcMemSize64WithUint, besu in calculateNewActiveWords, nethermind in CalculateMemoryCost, revm via `if len != 0`, ethrex via size_offset_to_usize returning (0,0) when size is zero). REVERT's `interpreter.returnData = ret` in geth/erigon is redundant with the outer evm.Call return-data propagation but observationally equivalent. INVALID and all unassigned opcode bytes burn all gas uniformly across all six. STOP in static context is allowed (no write-protection check in any client).
Twenty-two fuzzing vectors recorded (R1-R7 RETURN including u256::MAX offset/length and CREATE interaction; V1-V6 REVERT including gas-refund and nested propagation; S1-S4 STOP including empty-code entry; I1-I5 INVALID including undefined-byte and static-context; P1-P5 priority probes). Priority vectors: **P1** (u256::MAX offset with len=0, exercises all five decoding idioms), **P2** (u256::MAX length OOG), **P3** (STOP gas accounting after memory use), **P4** (EIP-170 code-size enforcement), **P5** (EIP-3541 0xEF prefix rejection).
See [item75/README.md](item75/README.md).

### 76. SHL / SHR / SAR / BYTE / SIGNEXTEND at Prague

**Status:** no-divergence-pending-fuzzing — audited 2026-04-21.
Eleven-surface audit of the bitwise shift and byte-extraction opcode band (0x0B, 0x1A-0x1D) across six clients at Prague. All five opcodes have fixed base gas (SIGNEXTEND=5, BYTE=3, SHL=3, SHR=3, SAR=3), no memory or state touch, and no Pectra delta. CLZ (0x1E) is Osaka+ and out of scope.
Hypothesis: three primary divergence surfaces — (a) u256→shift-count decoding (five distinct idioms, same variety as BLOCKHASH #71 but narrower because each client must distinguish `< 256` from `>= 256`); (b) SAR boundary encoding at `shift == 256` exactly (geth uses `GtUint64(256)` → SRsh(v, 256); erigon uses `GtUint64(255)` → direct saturation); (c) ethrex's SIGNEXTEND at `b == 31` with bit 255 set relies on U256 `MAX << 256` returning 0 rather than panicking.
Finding: all six clients agree on semantics. SAR boundary divergence between geth and erigon verified observationally equivalent via holiman/uint256 v1.3.3 source: `SRsh(v, 256)` returns `SetAllOne()` for negative values and delegates to `Rsh(v, 256) = 0` for non-negative (Go unsigned shift-by-width yields 0), matching erigon's direct saturation output. Five distinct shift-decoding idioms confirmed observationally equivalent: geth/erigon `LtUint64/GtUint64`, besu `trimLeadingZeros + size > 4 + toInt() >= 256`, nethermind native `UInt256 >= 256`, revm `as_usize_saturated!`, ethrex `u8::try_from`. Five SAR implementations: geth/erigon `value.SRsh(n)`, besu `shiftRight + OR-fill with ALL_BITS.shiftLeft(256-n)`, nethermind `As<UInt256,Int256>().RightShift`, revm `arithmetic_shr`, ethrex `!(!value >> s)` (bit-flip trick).
Thirty-seven fuzzing vectors recorded (S1-S8 SHL boundaries including shift==256 and u64/u256-max; R1-R8 SHR symmetric to SHL; A1-A9 SAR boundary-critical including the geth-erigon boundary at shift==256; B1-B8 BYTE out-of-range and LSB/MSB extraction; X1-X7 SIGNEXTEND including the b==31 edge and bit-255 path; P1-P5 priority probes). Priority vectors: **A4** (SAR at shift==256 exactly — geth vs erigon boundary encoding), **P2** (SIGNEXTEND(31, 2^255) exercising ethrex's MAX<<256 edge), **P3** (besu size>4 post-trim short-circuit), **P5** (SAR(1, 2^255) sign-bit replication across five distinct internal formulations).
See [item76/README.md](item76/README.md).

### 77. ADD / SUB / MUL / DIV / SDIV / MOD / SMOD / ADDMOD / MULMOD at Prague

**Status:** no-divergence-pending-fuzzing — audited 2026-04-21.
Eleven-surface audit of the arithmetic opcode band (0x01-0x09; EXP 0x0A covered in #69, SIGNEXTEND 0x0B covered in #76) across six clients at Prague. Nine opcodes, fixed gas (ADD/SUB=3, MUL/DIV/SDIV/MOD/SMOD=5, ADDMOD/MULMOD=8), Frontier-stable, no Pectra delta, no memory/state/host interaction.
Hypothesis: four primary divergence surfaces — (a) SDIV(MIN_NEG, -1) yellow-paper overflow carve-out (five distinct encodings: geth/erigon holiman-internal, besu signed-BigInteger slice-then-pad, nethermind explicit `P255`+`MinusOne` check, revm explicit MIN+1-post-abs check, ethrex implicit-via-two's-complement); (b) ADDMOD precision (must use 257-bit intermediate, not mod 2^256 first); (c) MULMOD precision (must use 512-bit intermediate); (d) MOD/SMOD when N=1 short-circuit (nethermind's explicit `b.IsZeroOrOne` vs others' arithmetic zero).
Finding: all six clients agree on semantics across all nine opcodes. Five distinct U256 libraries used (holiman/uint256, Java BigInteger, Nethermind.Int256, alloy-primitives/ruint, ethereum-types/primitive-types+U512+external mulmod256), all of which correctly handle the SDIV MIN/-1 overflow, ADDMOD/MULMOD precision, and MOD-by-1 edge. besu's SubOperation 33-byte two's-complement BigInteger slice-and-sign-pad path is a distinct surface from the others' `wrapping_sub`. ethrex has a unique separately-maintained `vm.crypto.mulmod256` module for MULMOD (byte-array interface to external crypto crate), distinct from the other five clients' library-integrated approach. ethrex's ADDMOD explicitly short-circuits `mod == 1 → 0` in addition to `mod == 0 → 0`.
Forty-nine fuzzing vectors recorded (A1-A6 ADD including overflow and MAX+MAX; S1-S6 SUB including the besu-specific 0-MAX underflow; M1-M6 MUL including exact-overflow powers of two; D1-D6 DIV basics; SD1-SD7 SDIV including the MIN_NEG/-1 overflow carve-out; MD1-MD5 MOD including the divisor=1 short-circuit; SMD1-SMD6 SMOD sign-of-dividend matrix; AM1-AM6 ADDMOD precision-critical including 2^255+2^255 and MAX+1; MM1-MM6 MULMOD precision-critical including MAX*MAX; P1-P5 priority probes). Priority vectors: **P1** (SDIV MIN/-1 five-encoding exercise), **P2** (ADDMOD(MAX,MAX,MAX) 257-bit intermediate), **P3** (MULMOD(MAX,MAX,MAX) 512-bit intermediate — exercises ethrex's external crypto module), **P4** (SUB(0,MAX) besu 33-byte two's-complement path), **P5** (SMOD(MIN_NEG, -1) negative-modulus edge).
See [item77/README.md](item77/README.md).

### 78. LT / GT / SLT / SGT / EQ / ISZERO / AND / OR / XOR / NOT at Prague

**Status:** no-divergence-pending-fuzzing — audited 2026-04-21.
Eleven-surface audit of the comparison and bitwise-logic opcode band (0x10-0x19; BYTE/SHL/SHR/SAR/SIGNEXTEND covered in #76) across six clients at Prague. Ten opcodes, uniform base gas = 3 (VeryLow), Frontier-stable, no Pectra delta, no memory/state/host interaction.
Hypothesis: five primary divergence surfaces — (a) SLT/SGT sign-dispatch (five distinct encodings: holiman internal, besu signed-BigInteger constructor gated on `size == 32`, nethermind `As<UInt256,Int256>.CompareTo` reinterpret-cast, revm `i256_cmp` sign-then-value, ethrex explicit `bit(255)` pattern-match); (b) EQ leading-zero optimization (besu's `firstNonZeroIndex` + `Arrays.equals(suffix)` vs others' full 32-byte compare); (c) NOT pre-complement left-pad (besu's `Bytes32.leftPad(x).not()` vs others' in-place 256-bit complement); (d) nethermind's SIMD `Vector256` single-instruction path for AND/OR/XOR/NOT/ISZERO/EQ; (e) five distinct boolean-return encodings (SetOne / BYTES_ONE / Vector256 marker / `U256::from(bool)` / `(bool as u64).into()`).
Finding: all six clients agree on semantics across all ten opcodes. Five distinct SLT/SGT sign-dispatch encodings confirmed observationally equivalent: for same-sign values, unsigned u256 compare preserves signed order by two's-complement monotonicity, so only cross-sign pairs need an explicit sign-bit override. besu's SLT/SGT constructs `new BigInteger(bytes)` (signed) only when `size == 32`, falling back to unsigned `new BigInteger(1, bytes)` for pre-trimmed shorter values. besu's EQ firstNonZeroIndex + Arrays.equals suffix-compare is mathematically equivalent to full-length compare. besu's NOT left-pad is defensive and produces identical output to others' direct complement. nethermind's `Vector256.BitwiseAnd/BitwiseOr/Xor/OnesComplement` compiles to single AVX2 instruction on x86 or two NEON ops on ARM — bit-exact equivalent to scalar 256-bit ops. ethrex's SLT/SGT uses explicit `match (lhs.bit(255), rhs.bit(255))` with same-sign fallthrough to unsigned compare.
Forty-seven fuzzing vectors recorded (L1-L6 LT including sign-bit boundary; G1-G6 GT mirror; SL1-SL8 SLT boundary-critical including MIN_NEG/MAX_POS/same-sign-negative; SG1-SG6 SGT mirror; E1-E6 EQ including leading-zero-suffix path; Z1-Z5 ISZERO; A1-A5 AND; O1-O4 OR; X1-X4 XOR; N1-N4 NOT including besu-leftPad exerciser; P1-P5 priority probes). Priority vectors: **P1** (SLT(MIN_NEG, MAX_POS) — five-encoding signed-dispatch exercise), **P2** (SGT(-1, 0) — cross-sign-class, trivially wrong if any client uses unsigned), **P3** (EQ of leading-zero-heavy values — besu firstNonZeroIndex path), **P4** (ISZERO(0) — five-encoding bool-true exercise), **P5** (NOT(0) — besu `Bytes32.leftPad` pre-complement path).
See [item78/README.md](item78/README.md).

## Speculative Unexplored Areas (2026-04-21)

After #75-#78 confirmed the arithmetic / comparison / logic / shift / control-flow / frame-exit opcode bands are thoroughly agreed-upon across six clients, the remaining plausible divergence surface lives in under-specified **cross-feature interactions** — not base opcodes. The ideas below are speculative and un-audited; each is a candidate for a future numbered item. They are grouped by feature cluster. Priority-ordered within each group.

### S1. EIP-7702 cross-feature interactions

- **S1.1 — Delegation cycles.** A signs auth→B, B signs auth→A, both applied in one tx. Spec requires one-hop resolution. Implementation risk: a client caching or recursing through delegation markers could loop or early-cache incorrectly. Probe: `CALL(A, ...)` where A→B→A; compare return data / gas / state across clients.
- **S1.2 — EXTCODESIZE / EXTCODEHASH of a delegated account.** EIP-7702 requires these opcodes to return size/hash of the **23-byte delegation marker** (`0xef0100 ‖ target`), *not* the target's code. A client that transparently resolves through the delegation would produce a different EXTCODESIZE (e.g. target's length) and EXTCODEHASH. Probe: `EXTCODESIZE(delegated) == 23` and `EXTCODEHASH(delegated) == keccak(0xef0100 ‖ target)`.
- **S1.3 — DELEGATECALL into a delegated account.** Contract X executes `DELEGATECALL A`, where A's on-chain code is the 7702 marker pointing to B. Target code must be B, executed in X's storage/context. Layered resolution (X→A marker→B code) is subtle; which frame's context binds to which code is implementation-specific.
- **S1.4 — Auth tuple with `chain_id == 0` (universal).** Spec: accept on any chain. Implementation risk: a client treating 0 as equality-only (`if auth.chain_id != current_chain reject`) incorrectly rejects universal auths. Probe: auth signed with `chain_id=0` applied on mainnet + sepolia + holesky.
- **S1.5 — Auth where `authority == tx.origin` with `auth.nonce == account_nonce + 1` (self-delegation mid-tx).** Nonce-bump ordering matters: spec bumps *before* delegation-apply so auth.nonce must match pre-bump value. A client bumping after produces mismatch. Probe: signed self-delegation with various nonce offsets.
- **S1.6 — EIP-7623 floor-data-cost token counting for type-4 auth list.** Spec's "data_tokens" = tokens in `calldata` only; auth list is a separate field. A client naively counting all data bytes of the tx RLP would overcharge type-4 txs with many auth tuples + empty calldata. Probe: type-4 tx with empty calldata and N auth tuples (N = 10, 100, 1000).

### S2. EIP-6780 SELFDESTRUCT bookkeeping

- **S2.1 — `created_in_tx` set across nested reverts.** CREATE at depth 2, revert at depth 1, CREATE again at *same address* at depth 1 (different salt but collision; or by a different path). Does the "created-this-tx" flag properly replay via the journal? If stale, a subsequent SELFDESTRUCT at that address either does or doesn't delete. Probe: nested CREATE2/revert/CREATE2/SELFDESTRUCT sequences.
- **S2.2 — SELFDESTRUCT with `beneficiary == self` on same-tx-created contract.** Post-6780 on same-tx contract: full delete *and* balance transfer to self, which the spec interprets as *burn* (balance destroyed). On non-same-tx contract: no-op (balance preserved). Probe: `SELFDESTRUCT(self)` in both contexts.

### S3. EIP-1153 transient storage replay

- **S3.1 — TSTORE in nested reverted subframe re-entered via sibling CALL.** EIP-1153 says TSTORE writes revert with their frame. Journal/snapshot implementations (revm `JournaledState`, nethermind `TransientStorage` with per-frame dictionary, ethrex custom stack) have subtly different replay behavior when a sibling call at same depth re-reads a key written-and-reverted by an earlier sibling. Probe: `CALL(X, ...) -> TSTORE(k, 1); REVERT` then `CALL(X, ...) -> TLOAD(k)` expecting 0.
- **S3.2 — TSTORE in STATICCALL context.** Must fail with write-protection. But some clients' static-flag propagation through delegated (7702) accounts may miss the check. Probe: static-call → delegation-marker-account → TSTORE.

### S4. MCOPY overlap (EIP-5656)

- **S4.1 — MCOPY with overlapping src/dst.** Spec: behaves as if through a temporary buffer (memmove), not memcpy. A forward-copy implementation with positive overlap `dst > src` corrupts dst by repeatedly reading already-written bytes. Probe: write distinctive 32-byte pattern at offset 0, execute `MCOPY(dst=16, src=0, len=48)`, check final memory.
- **S4.2 — MCOPY with size = 0.** Should be no-op; must NOT trigger memory expansion even if src/dst are beyond current memory size. A client computing `max(src+0, dst+0)` as expansion would overcharge gas.

### S5. EIP-2935 / EIP-4788 history & beacon-root contracts

- **S5.1 — EIP-2935 at the fork-activation block.** The history contract is deployed at fork activation. `BLOCKHASH(N-1)` at block N (the fork block) transitions from in-memory chain lookup to contract-SLOAD. Exact semantics at block N vs N+1 during first 256 post-fork blocks is test-sparse.
- **S5.2 — EIP-4788 beacon root ring-buffer aliasing.** Contract uses `timestamp % HISTORY_BUFFER_LENGTH` (8191). A query at `t + HISTORY_BUFFER_LENGTH` seconds aliases to the same slot, returning the overwritten value. Any staleness / reset bug in ring-buffer management would fork. Probe: query beacon root for timestamp exactly 8191 * t_slot old.
- **S5.3 — EIP-4788 contract query for future timestamp.** Spec says return 0; but contract bytecode doesn't distinguish future from past — it just does the modular lookup. If one client pre-validates the timestamp and errors, others silently return 0.

### S6. Precompile hidden edges

- **S6.1 — ECRECOVER with input length = 127 bytes.** Spec: zero-pad to 128. The trailing byte of `s` becomes 0x00, changing the signature. Implementations differ in the padding path (besu `Bytes.of(trimmed)` vs revm fixed-slice vs geth `common.RightPadBytes`). An off-by-one pad-position bug changes the recovered address.
- **S6.2 — MODEXP with `mod_length == 0`.** Spec: return empty, charge only base gas. Gas formula `mult_complexity(max(bLen, mLen))` must not divide by zero / underflow. Nethermind's BitLen-underflow guard (item #3) is one fix; other clients' equivalent guards may not cover every branch.
- **S6.3 — BLS12-381 MSM with `k == 1` (single pair).** Should reduce to plain G1MUL semantics. gnark-crypto and blst have single-element fast paths at different k thresholds; ethrex's manual implementation has none. Gas table single-pair discount is ~1000 units — one off-row here forks gas.
- **S6.4 — BLS12-381 MSM with `k == 0` (empty pair list).** Spec undefined. Expected: return identity point, charge base gas. A client erroring instead diverges.
- **S6.5 — KZG `verifyKZGProof` with all-zero commitment / z / y / proof.** Library-specific; c-kzg-4844 vs constantine vs java implementations may differ on this edge. Verification should return `true` iff the math is consistent (0 ≡ 0), but libraries may short-circuit differently.

### S7. EIP-4844 blob edges

- **S7.1 — `BLOBHASH(index)` with index == 2^255 or near-u64-max.** Decodes via the same five u256→usize idioms audited in #71 / #74. One saturation-vs-wrap bug = fork on hostile index.
- **S7.2 — Versioned hash with version byte ≠ 0x01.** Tx-pool rejects, but a reorg-accepted tx could deliver one. `BLOBHASH` returns the hash verbatim, but `POINT_EVALUATION` precompile rejects. A validator that rejects at BLOBHASH-read instead of precompile-call would diverge.
- **S7.3 — `excess_blob_gas` fakeExponential approximation.** Fixed-point Taylor series; early-exit conditions (`numerator == 0` vs `< 1` vs loop-bound) differ across implementations. Only diverges at extreme excess values near u64 limits.

### S8. Wilder / less-plausible

- **S8.1 — Receipt bloom filter topic = 0xFF..FF.** Three 12-bit indices computed from keccak of the topic. A keccak byte-ordering bug in any client → different bloom → receipts-root mismatch. Extremely narrow target but receipts root is an L1 consensus field.
- **S8.2 — MPT account leaf with `codeHash == 0` (not `keccak("")`).** Shouldn't occur organically; could arise via witness-derived state in a snap-sync recovery. EIP-161 empty-account predicate tests `codeHash ∈ {keccak(""), 0}` — some clients test only `keccak("")`. Item #54 covered precompile-OOG case; this is a different codepath.
- **S8.3 — CREATE at `nonce == 2^64 - 1`.** Must fail (cannot bump). Geth: `nonce+1 > max`; besu: `nonce == max`; an off-by-one here diverges at the exact boundary.
- **S8.4 — Genesis pre-deploy collision.** L2-flavored ethrex preset may wire a stub at some address (e.g. P256VERIFY at 0x100 per item #5). If such a stub leaks into an L1 preset, CALLs to that address diverge.
- **S8.5 — Integer overflow in gas calc for huge MODEXP inputs.** `length_word * complexity` where both are close to u64::MAX/sqrt could overflow without checked arithmetic. Geth uses `bigint`; nethermind uses checked `UInt256`; revm/ethrex use `u64` with saturating arithmetic at different layers. Probe: MODEXP with baseLen = modLen = 1024 and huge exponent (near EIP-7823 cap, but Prague has no cap — item #7).
- **S8.6 — Withdrawal (EIP-4895) to an address that received a CREATE2 in the same block.** Order-of-operations: withdrawal processing happens post-tx-execution. If withdrawal credits an account that was just CREATE2'd with pending balance, does balance accumulate correctly? EIP-161 empty-account check on the recipient mid-block is another variant.
- **S8.7 — tx.to == SELFDESTRUCT'd contract in same block.** Post-6780: SELFDESTRUCT of a non-same-tx contract only transfers balance, leaves code in place. So tx.to still has executable code. But the balance-clearing semantics pre- vs post-tx may be visible.
- **S8.8 — LOG emitted from within an EIP-7702-delegated account's code.** Log's `address` field is the delegated account's address (not the target's). Any client that resolves through to target's address for LOG.address would fork receipts root. Similar consideration for `CALLER` and `ADDRESS` opcodes inside delegated code.

### Prioritization

If pursued in sequence, the highest-value targets (plausible divergence × consensus impact) are:

1. **S1.2 (EXTCODESIZE/HASH of delegated)** — narrow, testable, directly observable on-chain → item #79 (no-divergence-pending-fuzzing)
2. **S4.1 (MCOPY overlap)** — classic memmove-vs-memcpy trap; easy to differentially fuzz → item #80 (no-divergence-pending-fuzzing)
3. **S2.1 (SELFDESTRUCT created-in-tx journal replay)** — touches state root directly → item #81 (no-divergence; structural deviation flagged)
4. **S1.1 (7702 delegation cycles)** — novel attack surface → item #82 (no-divergence-pending-fuzzing)
5. **S8.8 (LOG.address under 7702 delegation)** — receipts root impact → item #83 (no-divergence-pending-fuzzing)
6. **S3.1 (TSTORE nested-revert replay)** — transient-storage semantics are young and under-tested → item #84 (no-divergence-pending-fuzzing)
7. **S6.1 (ECRECOVER 127-byte input)** — precompile padding, high-leverage → item #85 (no-divergence-on-padding; besu-native v-validation flagged for separate fuzz)
8. **S5.2 (EIP-4788 ring-buffer aliasing)** — long-timestamp edge, test-sparse → item #86 (no-divergence-pending-fuzzing; besu halt-handling flagged)
9. **S6.2 (MODEXP `mod_length == 0`)** — precompile, historically divergence-prone (#3, #7) → item #87 (no-divergence-pending-fuzzing; besu-native + revm-aurora-engine empty-modulus flagged)
10. **S2.2 (SELFDESTRUCT(self) burn semantics)** — direct state-root impact, post-EIP-6780 burn semantics → item #88 (no-divergence-pending-fuzzing)
11. **S7.3 (`excess_blob_gas` fakeExponential)** — closes loop on confirmed-fork #45b → item #89 (re-confirms #45b; second-overflow-regime flagged at ~1e9)
12. **S5.1 (EIP-2935 fork-activation block)** — transition semantics, structurally interesting, follows #86 → item #90 (no-divergence-pending-fuzzing; S5.1 hypothesis disconfirmed; syscall-revert dormant divergence flagged)
13. **S8.3 (CREATE at nonce 2^64-1)** — boundary check, narrow but high-impact, classic off-by-one bug class → item #91 (no-divergence-pending-fuzzing; besu `incrementNonce` defense-in-depth flagged)
14. **S3.2 (TSTORE under STATICCALL+7702)** — interaction surface, builds on items #82 and #84 → item #92 (no-divergence-pending-fuzzing; static-flag is frame-level, designator is code-level — orthogonal by design)
15. **S1.6 (EIP-7623 floor cost on type-4 auth list)** — gas miscount on type-4 txs → item #93 (no-divergence-pending-fuzzing; **hypothesis disconfirmed** — all six clients use calldata tokens only)
16. **S6.4 (BLS12-381 MSM with k=0)** — empty pair list, spec undefined → item #94 (no-divergence-pending-fuzzing; 5-of-5 verified convergence on error; besu native JNI behavior deferred to fuzz)
17. **S8.7 (tx.to == SELFDESTRUCT'd contract same-block)** — post-EIP-6780 cross-tx-same-block, builds on #88 → item #95 (no-divergence-pending-fuzzing; created-in-tx flag correctly reset at tx boundary in all six clients)
18. **S8.6 (Withdrawal to CREATE2 same-block)** — EIP-4895 + EIP-161 order-of-operations → item #96 (no-divergence on mainline; **zero-amount-withdrawal divergence flagged** — 3-way split between besu/ethrex/nethermind on empty-account handling)
19. **S7.1 (BLOBHASH huge-index conversion)** — usize conversion edges, prior #71/#74 lineage → item #97 (no-divergence-pending-fuzzing; **hypothesis disconfirmed** — five distinct conversion idioms all observationally equivalent)
20. **S6.3 (BLS12-381 MSM k=1 gas discount)** — single-pair discount table identity → item #98 (no-divergence-pending-fuzzing; **hypothesis disconfirmed** — all six agree on 12000 gas at k=1)
21. **S8.2 (codeHash==0 in EIP-161 empty check)** — empty-account predicate on synthetic state → item #99 (**dormant-divergence-on-malformed-state**; 3-vs-3 split between revm/erigon/besu vs geth/nethermind/ethrex)
22. **S1.4 (EIP-7702 auth chain_id == 0 universal)** — universal-chain semantics → item #100 (no-divergence-pending-fuzzing; **hypothesis disconfirmed** — 5 numeric + 1 string-based implementations all converge)
23. **S1.5 (EIP-7702 self-delegation nonce ordering)** — bump-before-auth ordering → item #101 (no-divergence-pending-fuzzing; **hypothesis disconfirmed** — all six bump caller nonce before auth list processing)
24. **S1.3 (DELEGATECALL into 7702-delegated account)** — layered code resolution + storage-context preservation → item #102 (no-divergence-pending-fuzzing; **hypothesis disconfirmed** — all six resolve designator at code-load and preserve caller storage at frame-create)
25. **S8.1 (Receipt bloom filter byte-ordering)** — receipts root + block header logs_bloom consensus → item #103 (no-divergence-pending-fuzzing; **hypothesis disconfirmed** — six idioms all canonical EIP-1186)
26. **S6.5 (KZG verifyKZGProof zero/edge inputs)** — POINT_EVALUATION precompile output → item #104 (no-divergence-pending-fuzzing; **hypothesis disconfirmed** — five-of-six clients use canonical c-kzg-4844, pre-validation gates library call)

These are candidates for items #79 onward, not findings.

### 79. EXTCODESIZE / EXTCODEHASH / EXTCODECOPY on EIP-7702-delegated account (speculative item S1.2)

**Status:** no-divergence-pending-fuzzing — audited 2026-04-21.
Eleven-surface audit of the three external-code-inspection opcodes (0x3B / 0x3C / 0x3F) against an account whose on-chain code is an EIP-7702 delegation designator `0xef0100 ‖ target` (23 bytes) across six clients at Prague. Spec: EXTCODE* MUST surface the raw 23-byte designator, NOT resolve through to the target's code. Only CALL / CALLCODE / DELEGATECALL / STATICCALL resolve for dispatch.
Hypothesis: five primary divergence surfaces — (a) raw-vs-resolving accessor separation (each client has two parallel code accessors — raw for EXTCODE*, resolving for CALL dispatch — any cross-wiring forks); (b) zero-address delegation special case (`auth.target == 0x0` → clear code, reset codeHash to `keccak256("")` — EIP-7702 §7); (c) nethermind `GetCachedCodeInfo(addr, followDelegation, spec)` flag at every EXTCODE* site (must be false); (d) nethermind EXTCODESIZE {ISZERO|GT|EQ-with-0} peephole using `IsContract()` (= `codeHash != keccak256("")`) instead of loading code; (e) EIP-1052 x EIP-7702 interaction for zero-delegated accounts where auth-nonce-bump makes authority non-empty → `EXTCODEHASH = keccak256("")` not 0.
Finding: all six clients agree on semantics. All use raw accessors (geth `StateDB.GetCode/GetCodeHash/GetCodeSize`, erigon `IntraBlockState.GetCode*`, besu `account.getCode/getCodeHash`, nethermind `GetCachedCodeInfo(…, followDelegation: false, …)`, revm `account.code/.code_hash`, ethrex `db.get_account_code/get_code_length/get_account.info.code_hash`). All six handle zero-address delegation by clearing code and setting codeHash = `keccak256("")` at auth-apply time. nethermind's peephole optimization is observationally equivalent because `codeHash != keccak256("")` agrees with `code.length != 0` in every valid post-auth state (including both non-zero and zero delegations). revm's dead-code `EIP7702_MAGIC_HASH` constant is declared but never referenced (periodic re-grep candidate). erigon's opExtCodeHash includes an explicit comment (7): "Caller tries to get the code hash of a delegated account, the result should be equal the result of calling extcodehash on the account directly." EIP-2929 charges authority address only, not delegation target — CALL dispatch is the only place target access is charged.
Approximately 30 fuzzing vectors recorded (D1-D9 non-zero delegation including mid-marker EXTCODECOPY straddle at srcOff=10; Z1-Z5 zero-address delegation including nonce-bump-makes-non-empty corner; T1-T6 target-type variants including precompile target, EOA target, self-delegation, and two-hop chain; G1-G4 EIP-2929 warm/cold including target-warming negative test; P1-P4 nethermind peephole exercise; M1-M4 EXTCODECOPY memory boundary). Priority vectors: **P1** (`EXTCODESIZE == 23` exactly — any resolving-accessor bug forks here), **P2** (`EXTCODEHASH == keccak256(0xef0100 ‖ target)` — independent check on the codeHash construction), **P3** (`EXTCODECOPY` first byte is `0xEF`), **P4** (zero-delegated-with-nonce-bump: `EXTCODEHASH == keccak256("")` not 0, EIP-1052 x EIP-7702 interaction), **G3** (EXTCODE*(authority) does NOT warm delegation target per spec).
See [item79/README.md](item79/README.md).

### 80. MCOPY overlap semantics at Prague (speculative item S4.1)

**Status:** no-divergence-pending-fuzzing — audited 2026-04-21.
Eleven-surface audit of the MCOPY opcode (0x5E, EIP-5656) under overlapping source-destination across six clients. EIP-5656 spec: MCOPY "behaves as if through a temporary buffer; i.e., the source and destination may overlap" — memmove semantics, not memcpy.
Hypothesis: five primary divergence surfaces — (a) overlap primitive (any hand-rolled `for i in 0..len: m[dst+i] = m[src+i]` forward-copy with `dst > src` overlap forks immediately); (b) zero-length short-circuit with huge src/dst offsets (must be no-op, no OOG); (c) memory-expansion basis `max(src, dst)` (client that uses `dst + len` alone under-expands when src > dst); (d) gas formula structure (base `3` + `3 * ceil(len/32)` per-word + quadratic expansion); (e) stack ordering `[dst, src, len]` top-first.
Finding: all six clients agree on semantics. Each delegates the actual copy to a standard-library primitive that documents overlap correctness — geth/erigon `copy(m.store[dst:], m.store[src:src+len])` (Go spec: "source and destination may overlap"), besu `System.arraycopy(memBytes, src, memBytes, dst, length)` (JDK: "as if through a temporary array"), nethermind `Span<byte>.CopyTo(Span<byte>)` (.NET: `Buffer.Memmove` internally), revm `[T]::copy_within(src..src+len, dst)` (Rust std: "analogous to memmove"), ethrex same `copy_within` via slice Deref with comment `"Like a memmove"`. All six short-circuit len=0 before memory expansion, so `MCOPY(u256::MAX, u256::MAX, 0)` costs exactly 3 gas with no OOG. All six use `max(src, dst)` as expansion basis. revm registers static 3-gas base via instruction-table slot (`Instruction::new(memory::mcopy, 3)`) with `mcopy_cost(len) = 3 * num_words(len)` dynamic portion. Subtle tracer observable in nethermind: `TryLoadSpan` returns a view into the buffer and that view is passed to `TrySave`; under overlap the tracer's `ReportMemoryChange(src, bytes)` and `ReportMemoryChange(dst, bytes)` both alias the buffer — produces correct final memory but potentially different trace output from other clients. Not a state-root issue.
Approximately 30 fuzzing vectors recorded (F1-F3 forward-safe overlap src>dst; B1-B3 **backward-trap overlap dst>src** including the canonical B1=`MCOPY(16,0,32)` and B2=`MCOPY(1,0,32)` maximal-overlap single-byte shift; C1-C2 self-copy identity; Z1-Z5 zero-length with huge offsets including the three ethereum/tests u256::MAX variants; M1-M6 memory-expansion edges including u64::MAX overflow; P1-P7 priority probes). Priority vectors: **P1/B1** (canonical memmove trap — `MCOPY(16, 0, 32)`), **P2/B2** (maximal-overlap single-byte shift — `MCOPY(1, 0, 32)` exercises every memmove implementation at its tightest), **P3/Z1** (zero-length with u256::MAX offsets — ethereum/tests corner), **P7** (large backward overlap `MCOPY(512, 0, 1024)` — scale-test for memmove correctness), **M4** (memory-expansion u64::MAX overflow boundary).
See [item80/README.md](item80/README.md).

### 81. SELFDESTRUCT created-in-tx journal replay across nested reverts (speculative item S2.1)

**Status:** no-divergence-found-but-structural-deviation-flagged — audited 2026-04-21.
Eleven-surface audit of the `created_in_tx` set / flag used by EIP-6780's SELFDESTRUCT full-delete gate across six clients at Prague. Spec: SELFDESTRUCT triggers full deletion (storage clear + code clear + balance transfer) only if the self-destructing address was created within the current transaction; otherwise it performs balance-transfer only. Each client must journal the `createdContracts` set so that a reverted CREATE frame removes the entry; otherwise a ghost entry could, in principle, induce a later SELFDESTRUCT to full-delete an address that was never actually created in the tx.
Hypothesis: five primary divergence surfaces — (a) journal coverage of the created-set (snapshotted on frame entry, restored on frame revert); (b) flag granularity (revm's `CreatedLocal`/`Created` pair — cross-wiring between local and global in the 6780 check would fork); (c) end-of-tx cleanup between txs in a block; (d) interaction with the end-of-tx destroy pass (two sources of truth must agree); (e) collision-check side-effect ordering (if a CREATE2 that immediately fails via EIP-684 / EIP-7610 were to seed the set before the collision check bailed, a ghost would persist).
Finding: five of six clients journal the flag via their own mechanism — revm `AccountCreated` journal entry replay (clears `CreatedLocal`, conditionally clears `Created`); geth `createContractChange.revert` flips `obj.newContract=false`; erigon `createObjectChange`/`resetObjectChange`/`selfdestructChange` reverts restore `newlyCreated` / `createdContract`; besu per-tx `UndoSet<Address>` on `TxValues` rolled back by `MessageFrame.rollback → txValues.undoChanges(undoMark)` at the per-frame mark; ethrex LEVM `Substate` `push_backup`/`revert_backup` chain discards the child substate's `created_accounts` on revert. **Nethermind's `StackAccessTracker.CreateList` is a plain `HashSet<AddressAsKey>` (not `JournalSet` like its sister sets `AccessedAddresses`/`DestroyList`/`LargeContractList`) and is NOT included in `TakeSnapshot`/`Restore` at `StackAccessTracker.cs:68-84`.** The set is populated at `VmState.cs:121-124` (`_accessTracker.WasCreated(env.ExecutingAccount)` on any CREATE frame entry) and read at `EvmInstructions.ControlFlow.cs:229` (`bool createInSameTx = vmState.AccessTracker.CreateList.Contains(executingAccount)` in SELFDESTRUCT). Tx-boundary clearing is handled by `TransactionProcessor.cs:215` `using StackAccessTracker accessTracker = new()` which triggers `TrackingState.ResetAndReturn` → `Clear()`. Invariant analysis: for A to enter CreateList, a CREATE frame must run, which requires A to pass the EIP-684 / EIP-7610 collision check. So for a later SELFDESTRUCT at A to execute, A must have runnable code — either legitimately (another committed CREATE at A → set is correct) or via pre-existing code (blocked by collision, so A was never in the set). All six clients produce the same state root; nethermind derives the invariant structurally while the others journal directly.
Approximately 14 fuzzing vectors recorded (J1 baseline sanity; J2 nested-creation + outer-revert; J3 creation-reverted-but-CreateList-ghosted scenarios; J4 probes aiming at nethermind's ghost path via delegation and empty-A CALL; J5 collision-check-ordering probe; J6 cross-tx isolation). Priority vectors: **J5.1** (verifies that CREATE2 fails the collision check BEFORE `WasCreated(A)` fires — the ordering that makes nethermind safe), **J5.2** (EIP-7610 storage-root variant of J5.1 at Prague), **J3.2** (CREATE2 → revert → second CREATE2 at same address; all clients must agree despite different set mechanics), **J6.1** (two-tx-same-block regression on nethermind's `using`-block-based CreateList cleanup).
Verdict: no divergence observable at Prague. Nethermind's design is latently fragile — any future EIP that permits code to appear at an address without passing the collision check, or any refactor that seeds `CreateList` outside a successful CREATE frame, would silently induce state-root divergence. Filed as watch-list item rather than present finding.
See [item81/README.md](item81/README.md).

### 82. EIP-7702 delegation cycles — one-hop resolution (speculative item S1.1)

**Status:** no-divergence-pending-fuzzing — audited 2026-04-22.
Eleven-surface audit of EIP-7702 delegation resolution under cyclic (A→B→A), self-loop (A→A), and chained (A→B→C) designators across six clients at Prague. EIP-7702 spec: "In case a delegation designator points to another designator (a 'chain of designators'), creating a potential for infinite recursion, clients must retrieve only the first code and then stop following the designator chain." Requirement is strict one-hop.
Hypothesis: five primary divergence surfaces — (a) resolution depth (any `while`/loop/recursion through `ParseDelegation`/`TryGetDelegatedAddress`/`code_has_delegation` forks immediately); (b) cross-call-path consistency (CALL/CALLCODE/DELEGATECALL/STATICCALL plus tx-entry all must use the same resolver); (c) self-delegation A→A (degenerate 1-cycle — load A's designator, target is A, A's code is its own designator → INVALID `0xef` halt per EIP-3541); (d) zero-address target A→0x0 (EIP-7702 §7 clears code to empty, NOT a literal `0xef0100 ‖ 0x0..0` marker); (e) gas accounting (one-hop warms exactly the outer address + one delegation target per EIP-2929 — not a chain).
Finding: all six clients agree — strict one-hop non-recursive structure in every resolver. revm `call_helpers.rs:166-183` single `if let Some(address) = account.code.as_ref().and_then(Bytecode::eip7702_address)`; geth `EVM.resolveCode` at `core/vm/evm.go:562-574` has explicit comment `// Note we only follow one level of delegation.` and is used uniformly at CALL (line 230), CALLCODE (296), DELEGATECALL (340), STATICCALL (391); erigon `IntraBlockState.ResolveCode` at `intra_block_state.go:802-816` single `ParseDelegation` + single `getCode(delegation, false)`; besu `CodeDelegationHelper.getTarget` at lines 83-127 with `processTargetCode` returning target's raw code without re-checking delegation; nethermind `CodeInfoRepository.GetCachedCodeInfo(codeSource, followDelegation, vmSpec, out delegationAddress)` at lines 45-68 single `if followDelegation { codeInfo = InternalGetCodeInfo(delegationAddress); }`, with `followDelegation=true` for CALL family and `=false` for EXTCODE* (per item #79); ethrex LEVM `eip7702_get_code` at `utils.rs:249-278` single `code_has_delegation` check + one `get_account_code(auth_address)`. Under cycle A→B→A: resolver returns B's 23-byte marker bytes as bytecode; interpreter begins at PC=0, reads `0xef`, EIP-3541 INVALID halt, frame consumes all gas, caller sees status=0. Under chain A→B→C where C has distinguishable executable code: one-hop stops at B's marker → INVALID → C is never reached. Tx-entry path (revm `handler.rs::first_frame_input`, geth `Call`/`Create` entry) uses the same one-hop primitive. Zero-address delegation clears code to empty (not a designator) so no resolver activation. Gas: one-hop warms the delegation target exactly once; EXTCODE*(authority) does NOT warm the target (per item #79).
Approximately 12 fuzzing vectors recorded (C1 two-address cycle A→B→A; C2 self-delegation A→A; C3 **three-hop chain prevention — priority vector with distinguishable C code**; C4 EXTCODE* in cycle context; C5 DELEGATECALL through cycle; C6 STATICCALL gas-measurement probe; C7 zero-address cycle variant; C8 tx-entry one-hop). Priority vectors: **C3.1** (auths A→B and B→C with C containing `PUSH1 0x2A ... RETURN`; expected INVALID halt, not `0x2a` returned — sharpest positive-control for one-hop enforcement), **C1.1** (canonical two-cycle A→B→A), **C5.1** (DELEGATECALL through cycle exercises distinct code path from CALL), **C8.1** (tx-entry resolver on type-4 tx with tx.to=A where A delegates into a cycle).
See [item82/README.md](item82/README.md).

### 83. EIP-7702 executing-account identity preservation (speculative item S8.8)

**Status:** no-divergence-found-pending-fuzzing — audited 2026-04-22.
Cross-client audit of the separation between *where code comes from* (the 7702 delegation target B) and *who is executing* (the delegating EOA A) for every opcode that reads frame identity: `LOG.address`, `ADDRESS`, `CALLER`, `SLOAD`/`SSTORE`/`TLOAD`/`TSTORE` (storage namespace), `SELFBALANCE`. A client that routed any identity opcode through the bytecode-source field would produce the wrong log address, wrong ADDRESS push, or wrong storage namespace — a deep semantic divergence invisible to simple delegation-chain tests.
Hypothesis: six surfaces must align — (a) each frame struct must carry two distinct fields for executing-account vs. bytecode-source; (b) every CALL-family handler must set them correctly; (c) LOG must emit against executing-account; (d) ADDRESS pushes executing-account; (e) SLOAD/SSTORE/TLOAD/TSTORE namespace on executing-account; (f) separation must hold identically across CALL/CALLCODE/DELEGATECALL/STATICCALL, and must compose with DELEGATECALL's own identity-preservation semantics across stacked 7702+DELEGATECALL+7702 chains.
Finding: all six clients separate the two concerns at the type level and every identity opcode is sourced from the executing-account field. revm `CallInputs.target_address` vs `bytecode_address` (`call_inputs.rs:71-106`); geth `Contract.address` preserved vs `resolveCode` returns only bytes (`core/vm/evm.go:230,296,340,391,562-574`); erigon identical pattern at `execution/vm/evm.go:382-407` and `intra_block_state.go:802-816`; besu `MessageFrame.builder().address(address(frame)).contract(to)` split (`AbstractCallOperation.java:275-288`) with CALL subclass `address = to`, CALLCODE/DELEGATECALL `address = getRecipientAddress()`; nethermind explicit `ExecutionEnvironment.ExecutingAccount` vs `CodeSource` (`ExecutionEnvironment.cs:24-43`) with dispatch at `EvmInstructions.Call.cs:147-285`; ethrex LEVM `CallFrame { to, code_address }` separate constructor parameters (`call_frame.rs:245-388`) with CALL at `system.rs:153-166`. Identity-opcode sourcing verified by exhaustive grep: revm `target_address()` throughout, geth/erigon `scope.Contract.Address()` throughout, besu `frame.getRecipientAddress()` throughout, nethermind `Env.ExecutingAccount` across all 9 sites, ethrex LEVM `current_call_frame.to` throughout. Not a single client routes any identity opcode through the bytecode-source field.
Approximately 15 fuzzing vectors recorded (L1.1-1.3 LOG.address under CALL/DELEGATECALL/CALLCODE; A1.1-1.2 ADDRESS; R1.1-1.2 CALLER; S1.1-1.2 SSTORE/SLOAD namespace; T1.1 TSTORE/TLOAD namespace; SB1.1 SELFBALANCE; L2.1 LOG.address under stacked 7702+DELEGATECALL+7702; L2.2 pseudo-designator; A2.1 SELFDESTRUCT compose; S2.1 SSTORE+CREATE nesting). Priority adversarial vector: **L2.1 — 7702→DELEGATECALL→7702→LOG** — outermost executing account C must propagate through four layers of indirection; most likely site for a client to "collapse" identity back to the code-source at one of the two 7702 hops.
See [item83/README.md](item83/README.md).

### 84. EIP-1153 transient storage nested-revert replay (speculative item S3.1)

**Status:** no-divergence-found-pending-fuzzing — audited 2026-04-22.
Cross-client audit of TSTORE revert semantics: a value written by a sub-call that subsequently REVERTs or exceptionally-halts must be invisible to any later sibling CALL at the same depth. Probe: `CALL(X,→{TSTORE(k,1); REVERT;}); CALL(X,→{TLOAD(k);})` must return 0. Five architecturally distinct revert mechanisms are in play across the six clients; any structural defect at the cross-frame boundary forks only on TLOAD (storage roots are unaffected, making the bug invisible in standard consensus tests).
Hypotheses H1–H8: (1) every TSTORE journals/undo-tracks, (2) CALL entry captures a checkpoint covering transient state, (3) snapshot covers per-key not per-account granularity, (4) TLOAD reads current map, (5) committed-child writes survive, (6) reverted-child writes vanish, (7) parent-revert undoes committed grandchildren, (8) TSTORE(k,0) still journals so prior non-zero value is restorable.
Finding: all six clients satisfy H1–H8 by source inspection. Mechanisms: revm `JournalEntry::TransientStorageChange{address,key,had_value}` with flat `HashMap<(Address,StorageKey),StorageValue>` (`journal/inner.rs:65,1046-1073`; `entry.rs:413-429`); geth `transientStorageChange` with flat `map[{addr,key}]Hash` (`core/state/statedb.go:543-553`; `transient_storage.go:42-49`); erigon same pattern with nested `map[Address]Storage` (`execution/state/transient_storage.go:36-51`); besu `UndoTable<Address,Bytes32,Bytes32>` with per-frame `undoMark` captured in `MessageFrame` constructor and `undoChanges(undoMark)` replay from `frame.rollback()` via `AbstractMessageProcessor.handleStateGasSpill` (`UndoTable.java:76-88,139-143`; `MessageFrame.java:294,1390-1419`); nethermind `TransientStorageProvider : PartialStorageProviderBase` sharing the exact SSTORE `_changes`/`_intraBlockCache` position-unwind machinery (`TransientStorageProvider.cs:14-27`; `PartialStorageProviderBase.cs:59-142`; `WorldState.cs:345-360`); ethrex LEVM `Substate { parent: Option<Box<Self>> }` with `push_backup`/`commit_backup`/`revert_backup` and parent-chain `get_transient` fallback (`vm/levm/src/vm.rs:70-145,344-359`). All six wire REVERT and exceptional-halt to the rollback hook. Two minor structural deviations, both observationally invisible: erigon writes zero instead of deleting on `TSTORE(k,0)`; besu unconditionally journals every put (no `prev == value` dedupe).
~13 fuzzing vectors recorded (T1.1–T5.1 mainline positive controls incl. canonical sibling-revert, parent-write-survives, committed-child-reaches-parent, reverted-parent-cascade, zero-write-displaces, cross-contract-namespace; T6.1–T6.5 adversarial incl. deep-nested 5-layer stack, interleaved commit/revert, STATICCALL-under-7702, SELFDESTRUCT-interaction, OOG-triggered rollback; N1–N3 negative controls). Priority adversarial vectors: **T6.1** (A→B→A→B→A five-layer write-then-revert — stresses besu undo-mark nesting, nethermind `_intraBlockCache` stack integrity, ethrex parent-chain unwinding) and **T6.2** (interleaved commit/revert in same parent — exercises per-key journal granularity). Two clients (revm implicit, nethermind explicit) share SSTORE's revert machinery for TSTORE, making divergence visible in the far-more-tested SSTORE consensus suite; the other four run transient-only journal entries that could slip through. Fuzzing is cheap (two sub-calls, ~30 bytes/frame) and catches a strictly larger bug class than SSTORE suites cover.
See [item84/README.md](item84/README.md).

### 85. ECRECOVER 127-byte input padding (speculative item S6.1)

**Status:** no-divergence-on-padding; potential-divergence flagged on besu-native v-validation — audited 2026-04-22.
Cross-client audit of ECRECOVER's zero-padding path for sub-128-byte inputs. Spec: right-pad to 128 bytes. For a 127-byte input the last byte of `s` becomes `0x00`, silently changing the recovered address; every client must arrive at the same padded byte sequence or fork. Six distinct padding primitives are in play: revm `right_pad::<128>` (stack array + `copy_from_slice`), geth `common.RightPadBytes` (`make([]byte, 128)` + `copy`), erigon same helper, besu `Bytes.wrap(input, MutableBytes.create(128 - size))` (`Bytes`-concat with zero-filled `MutableBytes`), nethermind `stackalloc byte[128]` + `CopyTo`, ethrex LEVM `fill_with_zeros` (`Vec::resize(128, 0)`). All six zero-initialize the padding target first, then copy the input into positions `0..len`, leaving positions `len..128` as zero. No left-pad, no wrong-length pad, no non-zero pad in any client.
Hypotheses H1–H6 (right-pad, pad to exactly 128, fill with `0x00`, ignore trailing bytes past 128, empty-input produces 128 zeros, padding happens before validity checks): all satisfied.
Finding: no padding divergence. All six clients produce identical 128-byte buffers for any input shape. **Separate side-observation:** besu has two ECRECOVER execution paths — the default Bouncy-Castle path (`computeDefault`) rejects `recId ∉ {0,1}` via `SECPSignature.create`'s explicit `checkInBounds` + recId check (`SECPSignature.java:81-84`, caught and returned empty); **the native libsecp256k1 path (`computeK1Native`) has NO explicit `recId ∈ {0,1}` guard** before calling `LibSecp256k1JNI.ecrecover(hash, sig, recId)` (`ECRECPrecompiledContract.java:148-168`). If the underlying JNI wrapper accepts `recId=2` or `recId=3` (mathematically valid — y-coord-high variants — but EIP-reserved), besu's native path would return a non-empty recovered address on `input[63] ∈ {29, 30}` while revm (`matches!(input[63], 27|28)`), geth (`v == 0 || v == 1` after `input[63]-27`), erigon (same as geth), nethermind (`if v != 27 && v != 28 return Empty`), and ethrex (`match u8::try_from → 27 | 28`) all return empty. The `besu-native` JNI wrapper was not audited in this pass; the exact behavior is deferred to fuzzing.
~15 fuzzing vectors recorded. Mainline padding probes E1.1–E1.10: canonical 127-byte-truncation probe E1.1 (different recovered address from padded-s signature); E1.7 (127-byte truncation where original byte 127 was `0xFF` — drastically different recovered address, highest-sensitivity vector); E1.3 (126-byte, multi-byte padding); E1.9 (129-byte, extra-byte-ignored). Priority adversarial: **E2.1 (priority) — v=29 / recId=2 with 128-byte input** — if besu's native path returns a non-empty address while the other five return empty, it's a hard consensus fork on any transaction using such a crafted input. E2.2 probes v=30. Negative controls N1–N4 document left-pad / wrong-length-pad / no-pad / non-zero-pad failure modes.
Shared-code risk surface: geth and erigon share `common.RightPadBytes` (logically forked but byte-identical). The other four have independent padding primitives. No code changes warranted.
See [item85/README.md](item85/README.md).

### 86. EIP-4788 beacon root ring-buffer aliasing (speculative item S5.2)

**Status:** no-divergence-pending-fuzzing + potential-divergence flagged on besu halt-handling — audited 2026-04-22.
Cross-client audit of the EIP-4788 beacon-root system contract at `0x000F3df6D732807Ef1319fB7B8bB8522d0Beac02`. Spec: every post-Cancun block invokes a system call from `SYSTEM_ADDRESS = 0xff...fe` with `gas_limit = 30_000_000`, `value = 0`, `gas_price = 0`, `calldata = header.parent_beacon_block_root` (32 bytes). The contract maintains a dual-slot ring buffer indexed by `timestamp % HISTORY_BUFFER_LENGTH` with `HISTORY_BUFFER_LENGTH = 8191`, storing `timestamp` at slot `t % 8191` and `parent_beacon_block_root` at slot `t % 8191 + 8191`. A contract-read query at `t + 8191 × k` aliases to the same slot and returns the overwritten value — any staleness / reset / arithmetic bug in ring-buffer management would fork.
Hypotheses H1–H8 (bytecode identity, address identity, sender identity, gas-limit identity, data identity, gate identity, error-handling identity, ring-buffer-constant identity).
Finding: H1–H6 and H8 satisfied. All six clients deploy byte-identical runtime bytecode (`3373fffffffffffffffffffffffffffffffffffffffe14604d57602036146024575f5ffd5b5f35801560495762001fff810690815414603c575f5ffd5b62001fff01545f5260205ff35b5f5ffd5b62001fff42064281555f359062001fff015500` — two `PUSH3 0x001fff` opcodes encode 8191 directly into opcodes; ring-buffer aliasing is therefore an artifact of shared bytecode, not of divergent client code). All six use the canonical address (revm `crates/handler/src/system_call.rs:12` doc; geth `params/protocol_params.go:211`; erigon `execution/protocol/params/protocol.go`; besu `CancunPreExecutionProcessor.java:34`; nethermind `Eip4788Constants.cs:9-16`; ethrex `vm/system_contracts.rs:20-27`). All six set sender = SYSTEM_ADDRESS, gas = 30M, value = 0, gas_price = 0, data = 32-byte beacon root. All six gate on `Cancun && !genesis && parent_beacon_block_root != nil`. Only client-side constant carrier is nethermind `BeaconBlockRootHandler.BeaconRootsAccessList` which replicates the ring-buffer slot math (`timestamp % 8191` + `timestamp % 8191 + 8191`) in its access-list builder; the constant is correct. **H7 exposes potential divergence:** besu `SystemCallProcessor.process` throws `RuntimeException` on any halt/revert (`SystemCallProcessor.java:40-126`); `CancunPreExecutionProcessor` only catches `InvalidSystemCallAddressException` — any other exception propagates and fails the block. Geth silently ignores the return value (`core/state_processor.go:244-269`; contrast with `ProcessParentBlockHash` which `panic`s — EIP-4788 is explicitly tolerant). Erigon logs warning and continues (`execution/protocol/misc/eip4788.go:27-40`). Nethermind does not inspect the `Execute` return (`BeaconBlockRootHandler.cs:StoreBeaconRoot`). Ethrex LEVM tolerates revert for 4788 specifically (`backends/levm/mod.rs:1934-1960`), contrast with strict 7002/7251 handling (`:2007-2013` — `match report.result` returns `SystemContractCallFailed` on `Revert`). The divergence is dormant because the deployed bytecode cannot halt/revert on valid SYSTEM_ADDRESS input with 32-byte calldata at 30M gas (two SSTOREs max), but becomes a hard fork on any testnet that modifies the contract or a future EVM bug that surfaces an exception inside the bytecode executor. Structural aside: erigon handles EIP-2935 (history storage) via direct state write (`StoreBlockHashesEip2935` at `rules/merge/merge.go:431-434`) rather than via system call; all other clients use the system-call pattern for 2935 too. Tangential to S5.2; recorded as a navigation hint.
~12 fuzzing vectors recorded. T1.1–T1.4 mainline ring-buffer aliasing (canonical `t + 8191×k` aliasing probe; boundary-straddling `t ∈ {8190, 8191, 8192, 16381-16383}`; uninitialized-slot probe at genesis+1; exact-boundary query for `t == block.timestamp`). **Priority adversarial T2.1**: synthetic genesis deploying a buggy / reverting 4788 contract — besu fails the block (uncaught `RuntimeException`), the other five tolerate; pure fork for any testnet that modifies the contract. T2.2 empty-contract probe (observable operator-level difference: besu logs `InvalidSystemCallAddressException` warning, others silent). T2.3 OOG probe (same divergence class as T2.1). T3.1 / T3.2 access-list-warming probes (`EXTCODESIZE 0x000F...ac02` cold vs warm gas; slot-level warming at timestamp boundaries). N1–N4 negative controls (zero beacon root, pre-Cancun no-call, genesis skip, malformed header). No code changes warranted.
See [item86/README.md](item86/README.md).

### 87. MODEXP with `mod_length == 0` (speculative item S6.2)

**Status:** no-divergence-pending-fuzzing + potential-divergence flagged on besu-native + revm-aurora-engine empty-modulus handling — audited 2026-04-30.
Cross-client audit of the MODEXP precompile (address `0x05`) when the modulus length is zero. Spec (EIP-198 / EIP-2565 / EIP-7883): output is empty bytes, gas charged per the standard formula `multiplication_complexity(max(base_len, mod_len)) * adjusted_exp_length / divisor` with per-fork minimum (Byzantium=1, Berlin=200, Osaka=500). The interesting edge is `mod_len = 0, base_len > 0`: short-circuit must agree across implementations and any underlying BigInt library must handle zero-length modulus without erroring. MODEXP has been a divergence hotspot historically (items #3 nethermind BitLen-underflow, #7 EIP-7823 cap, #71 precompile usize conversions).
Hypotheses H1–H8 (output identity, gas identity using max(base,mod), short-circuit gating, empty-modulus BigInt safety, gas-charged-before-short-circuit, min-gas floor, EIP-7823 input-size cap, length-overflow saturation).
Finding: H1, H2, H5, H6, H7, H8 satisfied. H3 confirmed with a structural distinction — erigon (`execution/vm/contracts.go:599-602`) short-circuits on `mod_len == 0` alone, while revm (`crates/precompile/src/modexp.rs:236-238`), geth (`core/vm/contracts.go:634-637`), besu-default (`BigIntegerModularExponentiationPrecompiledContract.java:147-149`), nethermind (`Nethermind.Evm.Precompiles/ModExpPrecompile.cs:327-330`), and ethrex (`crates/vm/levm/src/precompiles.rs:632-634`) require both `base_len == 0 && mod_len == 0`. Output is observationally identical (empty bytes), but erigon is immune to the H4 surface by construction. **H4 exposes potential divergence**: when `mod_len == 0, base_len > 0`, five of six clients fall through to a BigInt call with empty modulus. Geth (`mod.BitLen() == 0` arm at line 646), nethermind (explicit `if (modulusDataSpan.Length > 0)` guard at line 35; `mpz_sgn == 0` short-circuit at line 41-42), besu-default (BouncyCastle `BigInteger.ZERO` from `extractParameter` line 226-227), and ethrex (malachite `Natural::ZERO` from `from_power_of_2_digits_desc` on empty iterator) handle empty modulus correctly by source inspection. Two paths cannot be verified without running the libraries: (a) **revm** at `crates/precompile/src/modexp.rs:248` calls `crypto().modexp(base, exp, &[])` which delegates to `aurora_engine_modexp::modexp` (or GMP under feature flag). The output truncation via `left_pad_vec_be(_, 0)` at `utilities.rs:82-91` would mask any non-empty Vec return, but an `Err` return halts the precompile call. (b) **besu native path** (`computeNative` at line 278-292) calls `LibArithmetic.modexp_precompiled(input, size, new byte[0], o_len_ptr=0)` via JNI into `besu-native` (C source not vendored locally); if `errorNo != 0` is returned, besu halts the precompile while all other clients return success-empty — hard consensus fork on any tx with `mod_len == 0`. Native path is gated on `LibArithmetic.ENABLED && (base_last_byte & 1) != 1` (line 121-128) OR the global `useNative` flag (line 130-132) — first branch is reachable from any tx with even base LSB; production besu typically has native enabled. Gas calculation uniform across all six (`max(base_len, mod_len)` mult-complexity input; geth `core/vm/contracts.go:498-564`; erigon `execution/vm/contracts.go:480-565`; besu `BerlinGasCalculator.java:245-281`; nethermind `MultComplexity` line 130-152; ethrex `gas_cost.rs:831-914`).
~14 fuzzing vectors recorded. T1.1–T1.6 mainline mod_len=0 probes (canonical b=0,m=0 / canonical b=1,e=1,m=0 / b=32,e=32,m=0 with even-LSB base / b=1024 EIP-7823 boundary / b=1025 Osaka cap-exceeded / b overflowing uint64). **Priority adversarial T2.1**: besu-native + mod_len=0 at Osaka with native enabled — if the JNI rejects zero-length modulus, besu halts while five other clients return success; reachability A (any tx). **Priority T2.2**: revm + aurora-engine empty-modulus probe — same reachability, similar concern. T2.3: ethrex malachite empty-modulus (lower likelihood, cheap to verify). T2.4: mod_len=0 with non-zero bytes in modulus calldata region (verifies declared-length governance over content). T3.1 mod_len=0 + exp_len=2^64-1 (gas saturation). T3.2 base_len ∈ {32,33,64,65} (Osaka mult_complexity discontinuity boundary). T3.3 sweep of adjusted_exp_length values. N1–N4 negative controls (mod_len>0 with mod_value=0 returning mod_len zero bytes; mod_len=1 mod_value=1 standard arithmetic; truncated input <96 bytes). No code changes warranted in this audit.
See [item87/README.md](item87/README.md).

### 88. SELFDESTRUCT with `beneficiary == self` (speculative item S2.2)

**Status:** no-divergence-pending-fuzzing — audited 2026-04-30.
Cross-client audit of EIP-6780 SELFDESTRUCT semantics when the beneficiary equals the executing contract. Spec: same-tx-created + self-target burns the balance and deletes the contract; non-same-tx + self-target is a no-op (balance preserved, no deletion). The divergence surface lies in the conditional structure each client uses — five distinct patterns are in play. (1) Geth `core/vm/instructions.go:912-948` and erigon `execution/vm/instructions.go:1328-1372` use "skip-self-Add + always-Sub when newContract": `if newContract { if this != bene { Add }, Sub, Selfdestruct } else if this != bene { Sub, Add }`. (2) revm `crates/context/src/journal/inner.rs:628-717` uses a three-arm conditional on `created_locally`: outer transfer iff `address != target`, then `if created_locally { mark_selfdestructed, balance=0, journal account_destroyed }` else if `address != target { balance=0, journal balance_transfer }` else `journal_entry = None` (state unchanged). (3) Besu `evm/src/main/java/org/hyperledger/besu/evm/operation/SelfDestructOperation.java:120-150` uses "always-decrement + always-increment + conditional-zero": unconditional `decrementBalance(self, balance) + incrementBalance(beneficiary, balance)`, then `if willBeDestroyed { addSelfDestruct + setBalance(ZERO) }`. (4) Nethermind `Nethermind.Evm/Instructions/EvmInstructions.ControlFlow.cs:196-282` is the only client with an explicit early-out: `if (selfdestructOnlyOnSameTx && !createInSameTx && inheritor == executing) goto Stop` before any balance manipulation. (5) Ethrex `crates/vm/levm/src/opcode_handlers/system.rs:597-624` uses "transfer-then-conditional-zero": unconditional `vm.transfer(to, beneficiary, balance)` (which decrements then increments) then `if is_account_created(to) { balance = 0 + add_selfdestruct }`.
Hypotheses H1–H8 (created-in-tx flag identity, same-tx + self → burn, non-same-tx + self → no-op, revert restores, gas identity, post-3529 zero-refund, EIP-7708 log emission, zero-balance same-tx + self still destroys).
Finding: H1–H8 satisfied by source inspection across all six clients. All five distinct conditional structures arrive at the same final state for both scenarios. Algebraic identities (besu's decrement+increment net to zero on the same account; ethrex's transfer self-to-self net to zero) hold by construction of besu's WorldUpdater pattern (single MutableAccount instance per address per frame) and ethrex's substate journaling. Revert correctness: revm `account_destroyed` journal entry stores `balance` and undoes the destruction + balance-zero on parent revert; geth/erigon `StateDB.SelfDestruct` is journaled; besu uses frame snapshot; nethermind uses worldstate snapshot; ethrex `add_selfdestruct` is in the substate journal. EIP-7708 (Amsterdam) burn-log emission is gated on `to == beneficiary && is_account_created(to)` in ethrex (line 618-622), explicit `eip7708_selfdestruct_to_self_log` in revm (line 681), `EthBurnLog` in erigon (line 1361), `transferLogEmitter.emitSelfDestructLog` in besu (line 134), `AddSelfDestructLog` in nethermind (line 268) — all skip emission on the non-same-tx + self path. Static-context check: all six clients reject SELFDESTRUCT under STATICCALL (revm `require_non_staticcall!`, geth/erigon `evm.readOnly`, besu `frame.isStatic()`, nethermind `vmState.IsStatic`, ethrex `is_static`). The most-divergent-by-design pattern is besu's "always-decrement + always-increment + conditional-zero" which produces three balance mutations vs geth's one — observationally identical but with the largest journal trail.
~13 fuzzing vectors recorded. T1.1–T1.4 mainline (canonical same-tx + self burn / canonical non-same-tx + self no-op / zero-balance same-tx still destroys / revert restores balance after same-tx + self). **Priority adversarial T2.1**: CREATE → SELFDESTRUCT(self) → CREATE same address — interaction between S2.2 and S2.1 journal-replay (item #81); same-tx-created flag must replay correctly across the cycle. **Priority T2.2**: SELFDESTRUCT(self) inside DELEGATECALL — verifies `executingAccount` / `address(this)` resolution; five clients use distinct field names so any resolution bug surfaces here. **Priority T2.3**: SELFDESTRUCT(self) inside EIP-7702-delegated EOA code — interaction with items #82/#83; EOA is not same-tx-created so result must be NO-OP, a bug marking delegator as "created" would burn EOA balance (hard consensus fork at reachability A on Prague+). T2.4 constructor + child-frame SELFDESTRUCT + parent-revert (account_destroyed journal-entry rollback). T3.1 cold-access cost waiver for self-target beneficiary. T3.2 post-3529 zero-refund verification. T3.3 EIP-7708 burn-log byte identity across clients. N1–N4 negative controls (non-self target, pre-Cancun, same-tx + non-self, STATICCALL → SELFDESTRUCT). No code changes warranted.
See [item88/README.md](item88/README.md).

### 89. `fake_exponential` early-exit / loop-bound / numerator-zero (speculative item S7.3)

**Status:** re-confirms-#45b + structural-divergences-flagged + second-overflow-regime-flagged — audited 2026-04-30. **Re-confirms:** item #45b (revm u128 overflow at `excess_blob_gas = 284,284,039`).
Cross-client audit of EIP-4844 `fake_exponential` Taylor-series early-exit conditions, loop-bound semantics, and `numerator == 0` handling. Beyond #45b's u128-wrap fork, the audit reveals (a) one structural early-exit unique to ethrex, (b) one factor==1 optimization unique to nethermind, (c) six distinct denominator==0 behaviors (unreachable in production), and (d) a **second divergence regime** at `excess_blob_gas ≈ 1e9` where U256-arithmetic clients (erigon, ethrex, nethermind) diverge from BigInt clients (geth, besu).
Hypotheses H1–H9 (Taylor structure identity, loop exit on accum→0, BigInt-equivalent math, ethrex numerator==0 early-exit, nethermind factor==1 optimization, denominator==0 handling, overflow-handling at extremes, ≤2.84e8 agreement, second divergence regime ≥1e9).
Finding: H1, H2, H3 satisfied. H4 confirmed at ethrex `crates/common/types/block.rs:485` — unique `if numerator.is_zero() { return Ok(factor); }` early-exit; mathematically equivalent to running the loop. H5 confirmed at nethermind `Nethermind.Evm/BlobGasCalculator.cs:54-58` — unique `if (factor == UInt256.One) { accumulator = denominator; }` skip of initial multiplication when factor=1 (always true at Prague where MIN_BLOB_GASPRICE=1). H6 confirmed: six distinct denominator==0 behaviors (revm assert! panic, geth big.Int.Div panic, erigon silent zero via `output.Div(_, 0)` returning 0, besu BigInteger.divide(ZERO) ArithmeticException, nethermind `denominator.IsZero ? default : ...` silent zero, ethrex `Err(DenominatorIsZero)` immediately) — all unreachable in production but six different code paths. H7 confirmed: revm raw u128 silently wraps (the #45b fork at 284,284,039), geth/besu BigInt never overflow, erigon `MulOverflow`/`AddOverflow`/`MulDivOverflow` returns error, nethermind `MultiplyOverflow`/`AddOverflow` saturates to UInt256.MaxValue, ethrex `checked_mul`/`checked_add` returns error. H8 confirmed: at excess_blob_gas ≤ 2.84e8 all six produce identical values. **H9 confirmed**: at `excess_blob_gas ≈ 1e9` (the U256 Taylor-peak overflow boundary) the split changes — geth/besu produce correct BigInt values that may exceed U256, erigon and ethrex return overflow errors causing block invalidity, nethermind saturates to MaxValue (blob fee = MaxValue → any tx with `max_fee_per_blob_gas < MaxValue` is rejected, effectively making the block blob-empty), revm continues to produce wrapped u128 values. Loop body math is BigInt-equivalent across all clients via the floor-division identity `⌊a/(bc)⌋ = ⌊⌊a/b⌋/c⌋` — geth uses two-step division (`accum.Div(accum, denom); accum.Div(accum, big.NewInt(int64(i)))`), erigon uses `MulDivOverflow(accum, num, divisor)` with `divisor = denom * i`, besu uses combined `(accum * num) / (denom * i)`, nethermind uses `accum * num / (i * denom)` with overflow guards on both operands, ethrex uses `(accum * num) / denominator_by_i` with cumulative-addition update (`denominator_by_i += denominator_u256`). Ethrex's cumulative-addition is unchecked but practically safe given Prague iteration bounds. Erigon's `output.Div(output, 0)` silent-zero on denominator==0 is a uint256 library convention, distinct from geth's big.Int panic.
~14 fuzzing vectors recorded. T1.1 re-confirm #45b at current revm head (`crates/context/interface/src/block/blob.rs:83-100` unchanged; CHANGELOG note "remove unreachable zero-denominator check" unrelated to overflow). T1.2 Prague-canonical low excess sanity. T2.1–T2.2 ethrex numerator==0 early-exit probe (excess_blob_gas=0; hypothetical factor!=1). **Priority adversarial T3.1**: four-way fork at `excess_blob_gas = 900,000,000` — revm wraps, geth/besu correct BigInt, erigon errors, nethermind MaxValue, ethrex errors. **Priority T3.2**: BigInt > U256 stack-push behavior — at ~1.5e9 excess, geth/besu BigInt internal value exceeds U256; how does BLOBBASEFEE opcode coerce to 32-byte stack value? Potentially a fresh geth-vs-besu divergence on truncation convention (low 32 bytes vs high 32 bytes vs error). T4.1 synthetic genesis `BLOB_BASE_FEE_UPDATE_FRACTION = 0` — six distinct error/silent-zero/saturate behaviors. T5.1 Cancun→Prague transition block (denominator change at fork boundary). T6.1 ~8.7e8 excess to force many iterations before any client overflows. T7.1 nethermind MaxValue saturation boundary identification. N1–N4 negative controls (excess=0, 1, 5_007_716, 80_000_000 mainnet-realistic). No code changes warranted; recommendations to revm (adopt checked U256 or BigInt) and to EIP-4844 spec (mandate BigInt-style arithmetic or define overflow semantics) flagged out-of-scope.
See [item89/README.md](item89/README.md).

### 90. EIP-2935 fork-activation block (speculative item S5.1)

**Status:** no-divergence-pending-fuzzing + structural-deviations-flagged + dormant-divergence-on-syscall-revert — audited 2026-04-30. **Hypothesis correction**: S5.1 wording "BLOCKHASH transitions from in-memory chain lookup to contract-SLOAD" is **false at Prague**. The BLOCKHASH-source switch is gated behind EIP-7709, which is **not active at any current fork** (besu `Eip7709PreExecutionProcessor.java:22-25` explicitly: "the fork that this EIP should go in has not been decided yet"; nethermind `IsBlockHashInStateAvailable = IsEip7709Enabled` and `Forks/18_Prague.cs` does NOT set IsEip7709Enabled). At Prague, all six clients use in-memory chain lookup for BLOCKHASH (256 window). The EIP-2935 contract is populated but not consulted by the opcode.
Re-targeted audit: cross-client comparison of the system-contract population pattern at the fork-activation block. Spec: at every post-Prague block N, write `parent_hash` to slot `(N-1) % 8191` of the contract at `0x0000F90827F1C53a10cb7A02335B175320002935`. Smart contracts can STATICCALL the contract for the 8191-block window (separate from BLOCKHASH).
Hypotheses H1–H9 (address identity, storage layout, system-call params, gate identity, genesis skip, BLOCKHASH unchanged at Prague, system-call vs direct-write equivalence, error-handling at fork-activation, Eip7709 OFF at Prague).
Finding: H1, H2, H3, H4, H5, H6, H9 satisfied. H7 satisfied in production (canonical bytecode + correct deployment). **H8 exposes potential divergence** (same pattern as item #86 for EIP-4788). Two distinct population patterns: (a) **system-call** at geth (`core/state_processor.go:271-299` `ProcessParentBlockHash`), besu (`PraguePreExecutionProcessor.java:60-76`), ethrex (`backends/levm/mod.rs:1962-1984` `process_block_hash_history` via `generic_system_contract_levm`), and revm (harness-driven primitive); (b) **direct state write** at erigon (`execution/protocol/misc/eip2935.go` `StoreBlockHashesEip2935`) and nethermind (`Nethermind.Blockchain/Blocks/BlockhashStore.cs` `ApplyBlockhashStateChanges`). Direct-write clients explicitly skip when `codeSize == 0` (erigon) or `!worldState.IsContract` (nethermind). System-call clients have differing error-handling: **geth panics** on `evm.Call` error (`if err != nil { panic(err) }` at line 292) — strict twin of EIP-4788 which silently ignores; **besu fails the block** on any non-`InvalidSystemCallAddressException` (RuntimeException from `SystemCallProcessor.process` propagates); **ethrex tolerant** (empty-code precheck applies only to `PRAGUE_SYSTEM_CONTRACTS = [WITHDRAWAL_REQUEST, CONSOLIDATION_REQUEST]` — NOT 2935 — so empty-code call no-ops, revert returns Ok); revm harness-dependent. Erigon/nethermind direct-write cannot fail on bytecode logic. The divergence is dormant in production because canonical EIP-2935 bytecode never reverts on valid SYSTEM_ADDRESS calls and all chains pre-deploy the contract. Becomes active on synthetic chainspecs (custom genesis without contract, or with reverting bytecode). Bytecode is byte-identical across all six clients (`3373fffffffffffffffffffffffffffffffffffffffe14604657602036036042575f35600143038111604257611fff81430311604257611fff9006545f5260205ff35b5f5ffd5b5f35611fff60014303065500`); HISTORY_BUFFER_LENGTH=8191 encoded as `PUSH3 0x001fff` opcodes. Subtle nethermind storage observation: `parentBlockHash.Bytes.WithoutLeadingZeros()` strips leading zeros before storage write — but Ethereum trie's RLP encoding canonically trims leading zeros anyway, so no trie-root divergence.
~14 fuzzing vectors recorded. T1.1–T1.4 mainline (canonical fork-activation block / one-block-pre-fork query reverts / mid-window query at N+500 / boundary at N+8191 ring wrap). **Priority adversarial T2.1**: synthetic genesis with reverting 2935 bytecode at fork activation — geth panics, besu fails block, erigon/nethermind direct-write bypasses bytecode and continues, ethrex tolerant continues — **3-vs-3 divergence**. **Priority T2.2**: empty 2935 contract at fork activation — observable difference (besu logs warn, others silent) but no state divergence. T2.3 OOG bytecode at fork activation (same 3-vs-3 as T2.1). T3.1 future-fork EIP-7709 activation transition (deferred to when EIP-7709 fork-block is set). T4.1 Prague-from-genesis chain (genesis-skip logic). N1–N4 negative controls (pre-Prague no-op / genesis skip / BLOCKHASH unchanged / smart contract STATICCALL works at Prague-from-genesis). Recommendations flagged out-of-scope: spec ambiguity on system-call error handling (4 distinct interpretations across clients); erigon/nethermind direct-write defense-in-depth tradeoff (robustness gain vs spec-deviation on `caller == SYSTEM_ADDRESS` check bypass); future EIP-7709 activation re-audit needed. No code changes warranted.
See [item90/README.md](item90/README.md).

### 91. CREATE at `nonce == 2^64 - 1` (speculative item S8.3)

**Status:** no-divergence-pending-fuzzing — audited 2026-04-30.
Cross-client audit of CREATE / CREATE2 at the u64 nonce boundary. Spec: when sender's pre-bump nonce is `2^64 - 1`, CREATE/CREATE2 must fail without bumping the nonce, push 0 on stack, no contract deployment. The audit specifically targets the prioritization-prompt hypothesis that "Geth: `nonce+1 > max`; besu: `nonce == max`; an off-by-one here diverges at the exact boundary."
Hypotheses H1–H6 (fail at 2^64-1, succeed at 2^64-2, push-zero failure mode, CREATE2 + CREATE-tx parity, EIP-7702 auth nonce parity, no double-bump).
Finding: All six clients correctly fail CREATE at `nonce == 2^64 - 1` via **three distinct check patterns**, all mathematically equivalent for u64 nonces. (1) **Wrap-detection** (geth `core/vm/evm.go:490-491`, erigon `execution/vm/evm.go:523-525`): `if nonce+1 < nonce` — relies on u64 wraparound. At nonce=2^64-1, nonce+1 wraps to 0, 0 < 2^64-1 is true → ErrNonceUintOverflow. (2) **Equality check** (besu `AbstractCreateOperation.java:115`, ethrex `opcode_handlers/system.rs:752`): besu `account.getNonce() == -1` (Java signed long, -1L two's-complement = u64 max, via `Account.MAX_NONCE = -1L`); ethrex `deployer_nonce == u64::MAX`. (3) **Checked-add / Greater-equal** (revm `journaled_state/account.rs:393-401`, nethermind `EvmInstructions.Create.cs:175`): revm `bump_nonce` returns `false` when `checked_add(1)` returns `None`; nethermind reads nonce as `UInt256` and checks `accountNonce >= ulong.MaxValue` (defensive against state-test fixtures that might somehow load a UInt256 nonce > u64 max). All three patterns produce identical observable behavior at the boundary: stack-push 0, no nonce mutation, no contract deployment, gas refund per "soft failure" semantics. The CREATE error is consumed at the opCreate boundary in geth (`instructions.go:679-684` translates `ErrNonceUintOverflow` to push-zero, no propagation up call stack); revm `InstructionResult::Return` is the equivalent soft-failure indicator; besu `INVALID_STATE` SoftFailureReason; nethermind `goto None` (success label). One **defense-in-depth concern flagged**: besu's `MutableAccount.incrementNonce()` (`MutableAccount.java:32-36`) does NOT have an internal overflow check — relies on caller pre-checks. `final long current = getNonce(); setNonce(current + 1);` — Java long wraps, so if any callsite calls `incrementNonce()` on an account at nonce -1L without pre-checking, nonce silently sets to 0. All current callsites within besu's CREATE path are pre-checked, but this is fragile to future regressions. Ethrex has explicit defense-in-depth: pre-check at opcode level + `checked_add(1)` inside `increment_account_nonce` (`db/gen_db.rs:653-660`) returns `InternalError::Overflow`. Reachability of the natural boundary is E (cryptographically infeasible — would require ~2^64 transactions); reachability via state-test fixture is D.
~12 fuzzing vectors recorded. T1.1 canonical CREATE at nonce 2^64-1 (push 0, no bump). T1.2 CREATE at 2^64-2 (bumps to 2^64-1, success). T1.3 sequential CREATEs across boundary. T1.4 CREATE2 at boundary (CREATE2 address derivation independent of nonce, but nonce-bump rule still applies). T1.5 CREATE-tx at boundary (distinct tx-validation path). **Priority adversarial T2.2**: besu `incrementNonce` callsite audit — verify all 4 callsites in besu codebase are pre-checked (currently confirmed for AbstractCreateOperation:127). T2.1 UInt256 nonce in state-test fixture — exposes nethermind's defensive `>=` pattern vs other clients' u64 truncation; reachability D. T2.3 CREATE under DELEGATECALL — verifies `caller` resolution. T2.4 CREATE under EIP-7702 delegated EOA — interaction with item #82. T3.1–T3.2 pattern-specific boundary verifications. N1–N4 negative controls (nonce 0 / nonce 1 / insufficient balance + max nonce / STATICCALL → CREATE). No code changes warranted; recommendation to besu (add overflow check to `incrementNonce`) flagged out-of-scope. **Disconfirms** the prioritization-prompt suggestion that "an off-by-one here diverges at the exact boundary" — all three patterns are semantically equivalent.
See [item91/README.md](item91/README.md).

### 92. TSTORE under STATICCALL through EIP-7702 delegation (speculative item S3.2)

**Status:** no-divergence-pending-fuzzing — audited 2026-04-30. **Builds on:** items #82 (7702 delegation cycles), #84 (TSTORE nested-revert), #79 (EXTCODE* on delegated).
Cross-client audit of EIP-1153 TSTORE static-context check composition with EIP-7702 designator resolution. The structural question: when STATICCALL invokes a 7702-delegated EOA, does the static flag propagate correctly through the designator resolution to the executing target's code? A bug pattern would be: 7702 resolution spawns a fresh sub-frame WITHOUT inheriting the parent's static flag, allowing TSTORE in the resolved target's code to silently succeed.
Hypotheses H1–H8 (TSTORE op-level static check, STATICCALL frame-creation hardcodes is_static=true, regular CALL inherits parent static, DELEGATECALL inherits, precompile target via 7702 trivial, zero-target 7702 treated as no-code, single-level-only designator follow, host trusts opcode-level gating).
Finding: All six clients correctly enforce static-context for TSTORE under STATICCALL + 7702 chain. The structural property is **orthogonality by design**: the static flag is a property of the call FRAME (set at frame creation time), while the 7702 designator is a property of the ACCOUNT'S CODE field (resolved at code-load time). The two never interact in any client. Op-level static check at every client: revm `crates/interpreter/src/instructions/host.rs:292-300` `require_non_staticcall!` macro; geth/erigon `core/vm/eips.go:213-221` `if evm.readOnly { return ErrWriteProtection }`; besu `evm/src/main/java/.../operation/TStoreOperation.java:44` `if (frame.isStatic())`; nethermind `Nethermind.Evm/Instructions/EvmInstructions.Storage.cs:94` `if (vmState.IsStatic) goto StaticCallViolation`; ethrex `crates/vm/levm/src/opcode_handlers/stack_memory_storage_flow.rs:208-210` `if vm.current_call_frame.is_static`. STATICCALL frame-creation hardcodes static at every client: revm `instructions/contract.rs:296` `is_static: true`; geth `core/vm/evm.go:458` `evm.Run(contract, input, true)` then `interpreter.go:102-105` propagates via `if readOnly && !evm.readOnly { evm.readOnly = true }` (only-set-if-not-already pattern preserves nested static); erigon mirrors geth; besu/nethermind/ethrex set is_static=true at frame/VmState construction. 7702 designator resolution at every client is a code-load operation that does NOT touch the static flag: revm `journal/inner.rs:761-781` `load_account_delegated`; geth `core/vm/evm.go:632-643` `resolveCode` (with explicit comment "we only follow one level of delegation"); erigon mirrors geth; besu via account.getCode chain; nethermind via worldstate; ethrex via account info. Regular CALL inherits parent's static flag: revm `instructions/contract.rs:164` `is_static: context.interpreter.runtime_flag.is_static()`; geth/erigon `evm.readOnly` preservation via the only-set guard; ethrex `is_static: vm.current_call_frame.is_static`. DELEGATECALL same. The single-level-only 7702 rule means STATICCALL → 7702-EOA-pointing-to-another-7702-EOA results in the second 7702's `0xef0100 || target` bytes being treated as raw bytecode (first byte `0xef` is INVALID opcode → halt) in all six clients, no infinite-loop risk.
~13 fuzzing vectors recorded. T1.1 canonical STATICCALL→7702→TSTORE (basic verification). T1.2 STATICCALL→7702→CALL→TSTORE (CALL inheriting static). T1.3 STATICCALL→7702→DELEGATECALL→TSTORE (DELEGATECALL inheriting). **Priority adversarial T2.1**: deep CALL chain with mid-stream 7702 hop (most likely to surface a static-flag-loss bug; reachability A). T2.2 STATICCALL→7702→CREATE attempt (parity verification). T2.3 STATICCALL→7702-EOA-pointing-to-precompile (trivial — precompile has no TSTORE). T2.4 STATICCALL→7702-EOA-with-zero-target (cleared delegation → no-code). **Priority T2.5**: STATICCALL→7702-EOA-pointing-to-self (self-delegation, second-level NOT followed, `0xef` raw bytecode → InvalidOpcode halt). **Priority T2.6**: STATICCALL→7702-EOA1→7702-EOA2→target (chained designators; only one level followed). T3.1 STATICCALL→7702→TLOAD (read opcode, no static check). T3.2 STATICCALL→7702→SSTORE (parity with TSTORE). T3.3 STATICCALL→7702→LOG0 (parity with TSTORE; builds on item #83). N1–N4 negative controls (CALL→7702→TSTORE non-static success / DELEGATECALL→7702→TSTORE writes to delegator's transient storage / direct CALL with both SSTORE+TSTORE / STATICCALL→non-7702→TSTORE baseline). No code changes warranted. Recommendations flagged out-of-scope: EIP-7702 spec could explicitly state static-flag preservation across designator resolution; EF state-test coverage of STATICCALL+7702+state-modifying-opcode compositions is sparse.
See [item92/README.md](item92/README.md).

### 93. EIP-7623 floor cost on type-4 (EIP-7702) auth list (speculative item S1.6)

**Status:** no-divergence-pending-fuzzing — audited 2026-04-30. **Hypothesis disconfirmed.** **Builds on:** items #82 (7702 delegation cycles), #79 (EXTCODE* on delegated).
Cross-client audit of EIP-7623 `floor_cost = TX_BASE_COST + tokens_in_calldata * TOTAL_COST_FLOOR_PER_TOKEN` calculation specifically for type-4 (EIP-7702) transactions. The S1.6 hypothesis was: "data_tokens = tokens in calldata only; auth list is a separate field. A client naively counting all data bytes of the tx RLP would overcharge type-4 txs with many auth tuples + empty calldata."
Hypotheses H1–H6 (calldata-only token count, auth list separate intrinsic-gas component, floor=21000+tokens*10 formula, tokens=z+4*nz formula, CREATE-tx uses init code, Amsterdam EIP-7976 fork-gated 64/64).
Finding: H1, H2, H3, H4, H5 satisfied across all six clients. H6 deferred to fuzz at Amsterdam activation. **Hypothesis disconfirmed**: all six clients read calldata via the structured field (not by RLP-byte-counting). geth `core/state_transition.go:119-146` `FloorDataGas(rules, data []byte)` takes only the data slice, called with `msg.Data` (calldata) at line 477. erigon `execution/protocol/mdgas/intrinsic_gas.go:127-137` uses `dataLen` and `nz` computed from calldata only. besu `evm/src/main/java/.../gascalculator/PragueGasCalculator.java:99-109` `transactionFloorCost(payload, payloadZeroBytes)` where `transaction.getPayload()` returns calldata only (`Transaction.java:413` returns `payload.getPayloadBytes()`). nethermind `IGasPolicy.cs:388-393` `CalculateTokensInCallData` reads `transaction.Data.Span` only. revm `crates/context/interface/src/cfg/gas_params.rs:678-684` `tx_floor_cost(tokens_in_calldata)` and caller separates `authorization_list_num * tx_eip7702_per_empty_account_cost()` into `initial_gas`. ethrex `crates/vm/levm/src/utils.rs:540-561` reads `current_call_frame.calldata` (or `bytecode.bytecode` for create) only. All six use the formula `tokens = z + 4*nz` (or equivalent rearrangement `dataLen + 3*nz`), and `TOTAL_COST_FLOOR_PER_TOKEN = 10` at Prague. **Auth list cost is a SEPARATE intrinsic-gas component**: nethermind `AuthorizationListCost(tx, spec)` returns `(authCount * PerAuthBaseRegular, authCount * (NewAccountState + PerAuthBaseState))` separately; revm adds `authorization_list_num * tx_eip7702_per_empty_account_cost()` to `initial_gas` not to `floor_gas`; geth/erigon/besu/ethrex similarly separate. The composition is `final_intrinsic = max(intrinsic_gas + auth_cost + access_cost, floor_cost_calldata_only)` — auth list contributes to `intrinsic_gas` only, never to `floor_cost`. The natural API decomposition (Transaction has separate `data`, `auth_list`, `access_list` fields as struct members) makes the proposed bug class structurally hard to introduce — no client takes a serialized RLP and counts its bytes; all read the structured fields directly.
~12 fuzzing vectors recorded. T1.1 canonical type-4 with empty calldata + N∈{0,1,10,100,1000} auth tuples (intrinsic dominates floor). T1.2 type-4 with 1KB calldata + 1 auth tuple (floor binds). T1.3 mixed zero/non-zero calldata (token formula verification). T1.4 minimal 1-byte calldata. **Priority adversarial T2.1**: hypothetical RLP-counting bug probe with 100 auths × ~100 bytes each — empty calldata → expected floor=21000 regardless of auth_list size. Reachability A. T2.2 CREATE-tx vs type-4 with same payload (type-discrimination doesn't affect floor). T2.3 zero-length calldata with 1 auth (intrinsic 33500 > floor 21000). T2.4 all-zero calldata 1KB (zero-byte branch). T3.1 Amsterdam EIP-7976 fork-gated transition (deferred). N1–N4 negative controls (legacy type-0 / EIP-1559 type-2 / access-list type-1 / blob type-3). No code changes warranted. Recommendations flagged out-of-scope: EIP-7623 spec could explicitly document that auth_list contributes only to intrinsic (not floor); EIP-7976 (Amsterdam) fork-gating to be re-audited at activation.
See [item93/README.md](item93/README.md).

### 94. BLS12-381 MSM with `k == 0` (speculative item S6.4)

**Status:** no-divergence-pending-fuzzing + besu-native-JNI-deferred — audited 2026-04-30. **Hypothesis-partially-confirmed**: spec is silent, all five verifiable clients converge on the SAME behavior (error), but the choice is not specified by EIP-2537.
Cross-client audit of EIP-2537 BLS12-381 MultiExp precompiles (G1MSM at 0x0c, G2MSM at 0x0e, Pairing at 0x0f) when called with empty input (k=0). Spec says input is "interpreted as byte concatenation of k slices" but doesn't define k=0 behavior. Two reasonable interpretations: (a) identity-convention (return identity element, charge base gas) — math-natural; (b) invalid-input convention (error, consume all gas) — strict.
Hypotheses H1–H5 (input-length validation pattern, RequiredGas(empty)=0, G2MSM same pattern, Pairing same pattern, length validation = `% 160 == 0`).
Finding: **5-of-5 verified clients converge on (b) error convention**. revm `crates/precompile/src/bls12_381/g1_msm.rs:27-31` `if input_len == 0 || !input_len.is_multiple_of(G1_MSM_INPUT_LENGTH) { Err(Bls12381G1MsmInputLength) }`. geth `core/vm/contracts.go:993-995` `if len(input) == 0 || len(input)%160 != 0 { return errBLS12381InvalidInputLength }`. erigon `execution/vm/contracts.go:962-964` identical pattern. nethermind `Nethermind.Evm.Precompiles/Bls12381G1MsmPrecompile.cs:35-36` `ValidateInputLength` returns `inputData.Length != 0 && inputData.Length % ItemSize == 0` then `if (!ValidateInputLength) return Errors.InvalidInputLength`. ethrex `crates/vm/levm/src/precompiles.rs:1115-1117` `if calldata.is_empty() || !calldata.len().is_multiple_of(BLS12_381_G1_MSM_PAIR_LENGTH) { Err(ParsingInputError) }`. RequiredGas returns 0 in geth, erigon, besu, nethermind for k=0 (no OOG path); the wrapper-level error then triggers "consume all input gas, push 0" semantics in the precompile call. **Besu deferred to fuzz**: besu's wrapper at `evm/src/main/java/.../precompile/BLS12G1MultiExpPrecompiledContract.java` and parent `AbstractBLS12PrecompiledContract.java:114-180` does NOT validate empty input before calling `LibGnarkEIP2537.eip2537_perform_operation` JNI with `inputSize = 0`. The JNI library's C source is not vendored locally; behavior on empty input is library-dependent. If JNI returns `errorNo != 0` → besu errors, matches 5 others. If JNI returns success with empty/zero bytes → besu **succeeds** with that output, diverges. Probable behavior: gnark-crypto convention is to reject; matches the verified 5 clients. But unverified. Reachability A (any tx can call 0x0c with empty calldata). Same pattern verified for G2MSM (0x0e, `% 288`) and Pairing (0x0f, `% 384`) by inspection of parallel files. The "errors on empty input" property is enforced at the wrapper level (input length validation) BEFORE any underlying library call in 5 of 5 verified clients; besu's wrapper omits this validation, making it dependent on JNI behavior.
~12 fuzzing vectors recorded. T1.1–T1.3 mainline empty-input probes (G1MSM / G2MSM / Pairing). **Priority adversarial T2.1**: besu native JNI behavior on empty G1MSM input — only unverified surface, reachability A, highest-priority. T2.2 besu cache poisoning probe (16MB result cache could lock in JNI-empty-input behavior). T2.3 1-pair G1MSM with all-zero scalar (algebraic identity result). T2.4 G1MSM with k=1, point=identity. T2.5 k=2 with cancelling scalars. T3.1–T3.3 boundary probes (159, 161, 320 bytes). N1–N3 negative controls (G1ADD empty, MapG1 empty, valid k=1 input). No code changes warranted in 5 verified clients. **Recommend besu adds explicit empty-input validation in `AbstractBLS12PrecompiledContract`** to match the other 5 clients' wrapper-level behavior (defense-in-depth, even if JNI also errors). Recommendations flagged out-of-scope: EIP-2537 spec clarification on k=0 behavior; EF state-test coverage of k=0 vectors.
See [item94/README.md](item94/README.md).

### 95. `tx.to` == SELFDESTRUCT'd contract in same block (speculative item S8.7)

**Status:** no-divergence-pending-fuzzing — audited 2026-04-30. **Builds on:** items #88 (S2.2 SELFDESTRUCT(self) burn semantics), #81 (S2.1 created_in_tx journal replay).
Cross-client audit of post-EIP-6780 cross-tx-same-block composition: contract X exists from a prior block, tx 1 in block N calls SELFDESTRUCT on X (non-same-tx-created), tx 2 in block N calls X (`tx.to = X`). Per spec: tx 1 transfers X's balance to beneficiary leaving code/storage/nonce intact; tx 2's CALL succeeds normally with balance = 0. The audit verifies the cross-tx state isolation composes correctly with EIP-6780's conditional-deletion semantics.
Hypotheses H1–H6 (deletion-mark conditional on same-tx-created, balance transfer correctness, Finalise/commit between txs preserves X, tx 2 CALL succeeds, created-in-tx flag reset between txs, no carryover across blocks).
Finding: H1–H6 satisfied across all six clients via independent per-tx flag-reset mechanisms. Per item #88, deletion mark is conditional on same-tx-created in all six (revm `is_created_locally()`, geth `if newContract`, erigon `if newContract`, besu `willBeDestroyed`, nethermind `createInSameTx`, ethrex `is_account_created(&to)`). For non-same-tx SELFDESTRUCT, the deletion queue is NOT populated. **Critical finding: created-in-tx flag is reset between txs in all six clients via different mechanisms**. geth `state_object.go:286` `s.newContract = false` in `obj.finalise()` (with explicit comment "Revoke the flag at the end of the transaction. It finalizes the status of the newly-created object as it's no longer eligible for self-destruct by EIP-6780"). revm `journal/inner.rs:913` `account.unmark_created_locally()` on cold-load (transaction_id mismatch). nethermind `StackAccessTracker.cs:111-119` `Clear()` clears `CreateList` between txs. erigon mirrors geth's pattern. besu via `MessageFrame`/per-frame queue cleanup. ethrex via substate `created_accounts` set reset. **Finalise/commit semantics**: geth `core/state/statedb.go:799-840` `Finalise` only deletes objects with `obj.selfDestructed = true` OR (`deleteEmptyObjects && obj.empty()`). For non-same-tx SELFDESTRUCT, `selfDestructed = false` and `obj.empty() = false` (X has code → `codeHash != keccak("")`). Object survives. revm cold-load wipe path (`journal/inner.rs:905-908`) only triggers if `is_selfdestructed_locally()`, which was never set for non-same-tx case. Other clients similar. Tx 2 sees X with: code intact, balance = 0, nonce unchanged, storage intact. Subtle observation: at block N+1's start, all flag-resets happen automatically as state objects are loaded fresh from underlying storage; per-block isolation is robust by construction.
~13 fuzzing vectors recorded. T1.1 canonical tx 1 SELFDESTRUCT + tx 2 CALL with simple bytecode. T1.2 same with non-trivial returndata. T1.3 SELFDESTRUCT-self on X non-same-tx (no-op per #88). **Priority adversarial T2.2**: tx 1 deploys X via CREATE2, tx 2 SELFDESTRUCT(X) — X is same-tx-created for tx 1 only; tx 2 must see X as non-same-tx (verifies flag reset). Highest priority because flag-persistence bug would cause incorrect deletion. Reachability A. T2.3 same-tx CREATE+SELFDESTRUCT then cross-tx CALL (verifies fully-deleted contract semantics). T2.4 tx 1 SELFDESTRUCT(X) + tx 2 CREATE2 at X address (collision detection per #62/#81). T2.5/T2.6 storage and nonce preservation across non-same-tx SELFDESTRUCT. T3.1–T3.3 cascading-call edges. **N4 cross-cut**: SELFDESTRUCT on 7702-delegated EOA + cross-tx CALL — interaction with items #82, #88, #92 worth a dedicated audit. No code changes warranted. Recommendations flagged out-of-scope: EF state-test coverage of cross-tx-same-block SELFDESTRUCT compositions is sparse.
See [item95/README.md](item95/README.md).

### 96. Withdrawal to CREATE2'd address in same block (speculative item S8.6)

**Status:** no-divergence-on-mainline + **potential-divergence-flagged** on zero-amount withdrawals — audited 2026-04-30. **Builds on:** items #88 (S2.2 SELFDESTRUCT), #95 (S8.7 cross-tx state).
Cross-client audit of EIP-4895 beacon-withdrawal credits applied to addresses that were CREATE2'd in the same block. Spec: withdrawals processed AFTER all transactions, before block-state-root computation. Each withdrawal: `state.AddBalance(address, amount_gwei * 1e9 wei)`. Subtle interactions with EIP-161 (empty-account clearing) when withdrawal amount is zero or address is fresh.
Hypotheses H1–H7 (order of operations post-tx, gwei→wei conversion correctness, CREATE2 + W → balance accumulates, fresh-address auto-creation, EIP-161 not applied for W>0, zero-amount handling, atomicity).
Finding: H1, H2, H3, H4, H5, H7 satisfied across all six clients. **H6 exposes potential divergence on zero-amount withdrawals to fresh addresses**. All six clients process withdrawals after all txs commit (geth `consensus/beacon/consensus.go:345-358` `Finalize`; erigon `execution/protocol/rules/merge/merge.go:180-191`; besu `WithdrawalsProcessor.java:28-46`; nethermind `Nethermind.Consensus/Withdrawals/WithdrawalProcessor.cs:25-46`; ethrex `crates/vm/backends/levm/mod.rs:1906-1931`). Gwei→wei conversion uniform: u256 (geth/erigon/revm), BigInteger (besu), UInt256 (nethermind), u128 (ethrex). Fresh-address auto-creation explicit in besu (`getOrCreate`), nethermind (`AddToBalanceAndCreateIfNotExists`), implicit via lazy-load in geth/erigon (`getOrNewStateObject`) and ethrex (`load_account` in `get_account_mut`). For non-zero withdrawals to existing CREATE2'd contracts: all six accumulate balance correctly (`pre_balance + W*1e9`). **Three distinct empty-account strategies for zero-amount withdrawals**: (1) **besu** explicitly clears via `withdrawalsUpdater.clearAccountsThatAreEmpty()` (line 39) AFTER the withdrawal loop — empty accounts created by zero-amount writes are removed. (2) **ethrex** uses `filter(|withdrawal| withdrawal.amount > 0)` (line 1913) — skips zero-amount entirely; account never touched or created. (3) **nethermind** has no post-withdrawal clearing — empty accounts created by zero-amount withdrawals persist. (4) **geth/erigon** call `state.AddBalance(A, 0)` which touches the account; persistence depends on whether block-end Finalise has `deleteEmptyObjects = true` (likely yes per Spurious Dragon+, so empty accounts cleared). Result: a zero-amount withdrawal to a fresh address produces nethermind state-trie containing an empty account at that address while besu/ethrex have no account, producing a state-root divergence. Reachability D (state test) — validators do not issue zero-amount withdrawals on mainnet, but the consensus spec doesn't forbid them; a state-test fixture or adversarial-CL synthetic block triggers this.
~12 fuzzing vectors recorded. T1.1 canonical CREATE2 + withdrawal to same address. T1.2 CREATE2 with balance + withdrawal credits same. T1.3 multiple txs CREATE2 with revert + withdrawal. **Priority adversarial T2.1**: zero-amount withdrawal to fresh address — exposes 3-way H6 divergence (besu/ethrex no account; nethermind empty account; geth/erigon depend on Finalise timing). Reachability D. Highest priority. T2.2 zero-amount withdrawal to CREATE2-existing address (no clearing — C has code, not empty per EIP-161). T2.3 cross-cut with item #88: CREATE2 + same-tx SELFDESTRUCT + withdrawal to deleted address. T2.4 multiple withdrawals to same address (loop accumulation). T2.5 max-u64 amount overflow probe (u64::MAX gwei × 1e9 ≈ 1.8e28, fits in u128). T3.1 CREATE2 in tx 2 after revert in tx 1 + withdrawal. T3.2 transfer + withdrawal to same address. **N4 cross-cut**: withdrawal to 7702-delegated EOA — designator intact, balance += W (cross-cuts items #82, #92). N1–N3 negative controls. No code changes warranted in mainline path. Recommendations flagged out-of-scope: spec clarification on zero-amount withdrawals; nethermind defensive clearing to match besu pattern; EF state-test coverage of zero-amount vectors.
See [item96/README.md](item96/README.md).

### 97. BLOBHASH huge-index conversion (speculative item S7.1)

**Status:** no-divergence-pending-fuzzing — audited 2026-04-30. **Hypothesis disconfirmed.** **Builds on:** items #71/#74 (precompile usize-conversion lineage).
Cross-client audit of BLOBHASH (opcode 0x49) when stack-top index is huge (2^255, u64::MAX, u256::MAX). The index is consumed as u256 and must be converted to a small integer for `blob_hashes` array lookup. The S7.1 hypothesis was that one client's saturation-vs-wrap bug could fork on a hostile index, drawing from the lineage of items #71/#74 where precompile conversions had wrap-bugs.
Hypotheses H1–H8 (huge index → 0, valid index → hash, gas = 3, no wrap-bug, boundary index=len, u64::MAX, u256::MAX, 2^32 on 32-bit).
Finding: **Hypothesis disconfirmed**. All six clients use **five structurally distinct conversion idioms**, all observationally equivalent. (1) **revm** `crates/interpreter/src/instructions/tx_info.rs:30-37` — `as_usize_saturated!(*index)` saturates U256 to usize::MAX; subsequent `host.blob_hash(usize::MAX)` returns None; `unwrap_or_default` produces zero hash. (2) **geth** `core/vm/eips.go:281-290` — `index.LtUint64(uint64(len(BlobHashes)))` performs full 256-bit comparison; returns false for any value with non-zero high bits regardless of low bits. (3) **erigon** `execution/vm/eips.go:267-277` — identical `LtUint64` pattern (shared lineage). (4) **besu** `evm/src/main/java/.../operation/BlobHashOperation.java:48-70` — multi-stage rejection: `trimLeadingZeros()` + `if (trimmedIndex.size() > 4) push EMPTY` + `toInt()` + `if (versionedHashIndex >= 0 && < size) lookup else push EMPTY`. The size>4 check rejects values exceeding 32 bits; the signed-int check catches negative results from values in [2^31, 2^32-1]. (5) **nethermind** `Nethermind.Evm/Instructions/EvmInstructions.Environment.cs:727-755` — UInt256 `<` int comparison (well-defined for huge UInt256: any value with non-zero high limbs > any int) + `.u0` lower-limb extraction. (6) **ethrex** `crates/vm/levm/src/opcode_handlers/block.rs:200-225` — `usize::try_from(U256).ok().and_then(|index| vec.get(index))`; TryFrom returns Err on overflow → None → push zero. Every idiom either performs comparison at full 256-bit precision (geth/erigon/nethermind), saturates/errors on overflow before lookup (revm/ethrex), or multi-stage rejects (besu). **None of the five idioms has a wrap-without-high-bit-check pattern.** Gas cost uniformly 3 across all six (revm `Instruction::new(_, 3)`, geth `GasCostOf.BlobHash`, besu `OperationResult(3, null)`, nethermind `GasCostOf.BlobHash`, ethrex `gas_cost::BLOBHASH`). Subtle besu observation: the `int versionedHashIndex = trimmedIndex.toInt()` cast theoretically limits valid lookups to 2^31-1 entries; for [2^31, 2^32-1] besu interprets as negative and rejects via `>= 0` check. In practice blob_hashes is bounded to ~9 per tx, so this is unreachable.
~12 fuzzing vectors recorded. T1.1 canonical valid index (0, 1, 2 sequential lookup). T1.2 index=len (strict-less-than). T1.3 index=len+1. **Priority adversarial T2.1–T2.3**: huge-index probes (u256::MAX, 2^255, u64::MAX) — verifies all five conversion idioms produce 0. Cheapest fuzz vector across the audit, reachability A. T2.4 index=2^32 (32-bit revm/ethrex platform edge). T2.5 besu int boundary (2^31, 2^31-1) — only besu has the signed-int-cast surface; other 5 verify by uniform agreement. T2.6 valid max (index = blob_hashes.len() - 1 with 9 blobs). T3.1 index=0 with no blobs in tx (null-blobs path). T3.2 BLOBHASH on legacy tx (no blob field). N1–N3 negative controls. No code changes warranted. The natural API decomposition (uint256 stack value as input, bounded blob_hashes Vec/array as output) makes the wrap-bug class structurally unlikely. Lessons from #71/#74 lineage **do not transfer to BLOBHASH** — different code-path class. Recommendations flagged out-of-scope: EF state-test coverage of huge-index BLOBHASH vectors is absent.
See [item97/README.md](item97/README.md).

### 98. BLS12-381 MSM with `k == 1` (speculative item S6.3)

**Status:** no-divergence-pending-fuzzing — audited 2026-04-30. **Hypothesis disconfirmed.** **Builds on:** item #94 (S6.4 BLS12-381 MSM k=0).
Cross-client audit of EIP-2537 G1MSM precompile gas cost for k=1 (single pair). The S6.3 hypothesis: "Should reduce to plain G1MUL semantics. gnark-crypto and blst have single-element fast paths at different k thresholds; ethrex's manual implementation has none. Gas table single-pair discount is ~1000 units — one off-row here forks gas." Concrete probe: 160-byte input, expected `required_gas = (1 * 12000 * discount[1]) / 1000 = 12000`.
Hypotheses H1–H7 (discount[1]=1000, MUL_COST=12000, MULTIPLIER=1000, gas formula identity, k=1→12000 gas, mathematical equivalence, table indexing correctness).
Finding: **Hypothesis disconfirmed.** All six clients agree on 12000 gas at k=1 with byte-identical discount table values across all 128 entries. **Three distinct indexing conventions, all observationally equivalent**: (1) **0-indexed** (revm `crates/precompile/src/bls12_381_const.rs:77`, geth `params/protocol_params.go:191`, erigon `execution/protocol/params/protocol.go:243`, ethrex `crates/vm/levm/src/gas_cost.rs:229`) — table starts at k=1 value at position 0; access via `discount[k-1]`. (2) **1-indexed with -1 sentinel** (besu `evm/src/main/java/.../precompile/AbstractBLS12PrecompiledContract.java:47-57`) — table starts at -1 placeholder; access via `discount[k]`. The -1 sentinel is harmless because `gasRequirement` formula `12 * k * discount` returns 0 when k=0 regardless of discount sign. (3) **1-indexed with (0,0) placeholder** (nethermind `Nethermind.Evm.Precompiles/Eip2537.cs`) — combined G1/G2 tuple table starting at (0, 0); access via `discount[k]`. Discount values byte-identical: position k=1 → 1000, k=2 → 949, k=3 → 848, ..., k=128 → 519. Gas formula `(k * MUL_COST * discount[k]) / MULTIPLIER` uniform across clients with MUL_COST=12000 and MULTIPLIER=1000 (besu folds these into `12L = 12000/1000`; others use them explicitly). **Algorithm fast-path observation**: nethermind explicitly dispatches `nItems == 1 ? Mul(inputData) : Msm(inputData, nItems)` at `Nethermind.Evm.Precompiles/std/Bls12381G1MsmPrecompile.cs:26` — uses single-scalar multiplication for k=1 instead of full MSM Pippenger. Other clients rely on library-internal fast-path detection: gnark-crypto (geth, erigon, besu via JNI), blst (nethermind), `bls12_381` Rust crate (revm, ethrex). Library-choice divergence is observationally invisible if all produce mathematically correct results (verified by EIP-2537 test vectors). At k=1: gas = (1 × 12000 × 1000) / 1000 = 12000 in all six clients. Per-pair G1 cost (revm `G1_MSM_BASE_GAS_FEE`, geth/erigon `Bls12381G1MulGas`, ethrex `G1_MUL_COST` all = 12000) and MULTIPLIER (= 1000) uniform.
~12 fuzzing vectors recorded. T1.1 canonical k=1 valid pair. T1.2 k=1 with identity point (result identity). T1.3 k=1 with scalar=0 (result identity). T1.4 k=1 with scalar=1 (result=P). T1.5 k=1 with scalar=order-1 (result=-P). T2.1 k=2 transition (gas = 22776). T2.2 k=128 cap (gas = 797184). T2.3 k=129+ off-table cap. T3.1 G2MSM k=1 parity. T4.1–T4.3 overflow / besu sentinel probes. **Priority adversarial T5.1**: nethermind Mul vs Msm self-equivalence — verify both code paths produce identical output for the same k=1 input. T5.2 cross-library scalar-mul at curve-edge cases (identity, order-2 generator, subgroup-membership). N1–N3 negative controls. No code changes warranted. Recommendations flagged out-of-scope: spec could note table-indexing convention divergence; nethermind regression test for Mul/Msm equivalence; besu cosmetic sentinel cleanup.
See [item98/README.md](item98/README.md).

### 99. `codeHash == 0` in EIP-161 empty-account predicate (speculative item S8.2)

**Status:** **dormant-divergence-on-malformed-state** + 3-vs-3 split — audited 2026-04-30. **Builds on:** item #54 (precompile-OOG empty-account case).
Cross-client audit of EIP-161 empty-account predicate when `codeHash = 0` (zero hash) instead of canonical `keccak("")`. Spec ambiguity: EIP-161 says "no code" but doesn't specify whether this is the codeHash field or the actual code bytes. Implementations have diverged on whether codeHash=0 is "no code". This codepath is unreachable from natural Ethereum execution (no transaction produces codeHash=0; preimage resistance) but reachable via synthetic state: custom genesis, EF state-test fixtures, snap-sync attack-leaves.
Hypotheses H1–H5 (predicate exists in all clients, codeHash=0 → empty?, impact on Finalise, impact on CALL gas, besu's code-bytes vs codeHash-field approach).
Finding: **3-vs-3 split confirmed.** Three clients treat `codeHash == 0` as empty, three don't. **Treat-as-empty group**: (1) **revm** `crates/state/src/account_info.rs:241-244` — explicit `is_empty_code_hash() || self.code_hash.is_zero()`. Doc comment line 237: "code hash is **zero or** set to the Keccak256 hash of the empty string". (2) **erigon** `execution/types/accounts/key_types.go:179-181` — `CodeHash.IsEmpty()` tests `EmptyCodeHash || ZeroCodeHash || NilCodeHash` (all three). (3) **besu** `evm/src/main/java/.../account/AccountState.java:142-144` — `isEmpty()` uses `!hasCode()` which checks actual code bytes via `getCode().isEmpty()`, not codeHash field. Indirectly handles codeHash=0 because the KV-store lookup at key 0x000...000 returns empty bytes (no entry exists in practice). **Don't-treat-as-empty group**: (1) **geth** `core/state/state_object.go:91-93` — `bytes.Equal(s.data.CodeHash, types.EmptyCodeHash.Bytes())` strict equality against keccak(""). (2) **nethermind** `Nethermind.Core/Account.cs:85, 140` — Class version checks `_codeHash is null` (nullable-reference null, not value-zero); Struct version explicit `CodeHash == Keccak.OfAnEmptyString.ValueHash256`. Used in `IsDeadAccount` at `StateProvider.cs:91-95` which feeds EIP-161 paths. (3) **ethrex** `crates/common/types/account.rs:378-379` — strict `code_hash == EMPTY_KECCACK_HASH`. **Reachability**: codeHash=0 cannot occur naturally (Yellow Paper σ[a]_c is keccak of bytecode), but: (D) state-test fixtures can set codeHash=0 explicitly; (D, attack-driven) snap-sync recovery from malicious peer serving malformed leaf — typically rejected via root-hash verification before in-memory state load; (D) custom genesis pre-allocation. **Divergence scenarios**: (1) State-trie clearance: account A with `(nonce=0, balance=0, codeHash=0)` is touched in tx 1; revm/erigon/besu clear A at end-of-tx Finalise (state-root excludes A); geth/nethermind/ethrex retain A (state-root includes A). Pure consensus fork. (2) Gas-cost on CALL: external CALL to A with value > 0 — revm/erigon/besu charge 25000 NEW_ACCOUNT gas (A is dead); geth/nethermind/ethrex don't (A is alive). Different gas-used → different receipt root. **Notable**: this is a divergence INSIDE the typically-aligned geth/erigon pair — geth strict, erigon defensive.
~10 fuzzing vectors recorded. **Priority adversarial T2.1**: gas-cost divergence on CALL to codeHash=0 address with value > 0. Reachability D (state test). T1.1 state-trie clearance divergence on touched codeHash=0 account. T1.2/T1.3 codeHash=0 with non-zero balance/nonce (all six agree: NOT empty). T2.2 CREATE2 collision with codeHash=0 account (cross-cut with items #62, #81). T2.3 SELFDESTRUCT to codeHash=0 beneficiary. T3.1 synthetic snap-sync leaf with codeHash=0 (root validation should reject). N1–N4 negative controls. **No client is spec-incorrect** — EIP-161 is ambiguous on codeHash=0 vs keccak("") interpretation. Recommendations flagged out-of-scope: spec clarification on codeHash=0 handling; geth/nethermind/ethrex defensive update to add `|| codeHash.is_zero()`; besu KV-store consistency check; EF state-test coverage of codeHash=0 vectors.
See [item99/README.md](item99/README.md).

### 100. EIP-7702 auth tuple `chain_id == 0` universal (speculative item S1.4)

**Status:** no-divergence-pending-fuzzing — audited 2026-04-30. **Hypothesis disconfirmed.** **Builds on:** items #82 (S1.1), #79 (S1.2), #93 (S1.6).
Cross-client audit of EIP-7702 authorization tuple validation when `chain_id == 0`. Spec: auth tuples with `chain_id = 0` are valid on any chain ("universal" auth). The S1.4 hypothesis: a buggy client treating 0 as equality-only would silently reject all universal auths, breaking cross-chain delegation use cases.
Hypotheses H1–H6 (universal-chain pattern, chain_id=0 accepted on any chain, chain_id != 0 && != current rejected, chain_id == current accepted, u256-range chain IDs handled, skip-not-fail).
Finding: **Hypothesis disconfirmed.** All six clients correctly implement the universal-chain semantics: skip iff `auth.chain_id != 0 && auth.chain_id != current_chain`. revm `crates/handler/src/pre_execution.rs:230-233` `if !auth_chain_id.is_zero() && auth_chain_id != U256::from(chain_id) { continue; }`. geth `core/state_transition.go:614-617` with explicit comment "Verify chain ID is null or equal to current chain ID" — `if !auth.ChainID.IsZero() && auth.ChainID.CmpBig(chainID) != 0 { return ErrAuthorizationWrongChainID }`. erigon `execution/protocol/txn_executor.go:736-740` — uses **string comparison** `chainID != auth.ChainID.String()` instead of numeric (canonical decimal-string representation, semantically equivalent). besu `ethereum/core/.../mainnet/CodeDelegationProcessor.java:94-102` — three-clause check with extra `maybeChainId.isPresent()` defensive guard, then `!chainId.equals(BigInteger.ZERO) && !maybeChainId.get().equals(chainId)`. nethermind `Nethermind.Evm/TransactionProcessing/TransactionProcessor.cs:361-365` — direct `authorizationTuple.ChainId != 0 && SpecProvider.ChainId != authorizationTuple.ChainId`. ethrex `crates/vm/levm/src/utils.rs:285-294` — most readable form with explicitly named booleans (`chain_id_not_equals_this_chain_id`, `chain_id_not_zero`). All produce identical observable behavior across boundaries: chain_id ∈ {0, current, mismatch, > u64::MAX, u256::MAX}. Five distinct integer types (revm/ethrex U256, geth big.Int, erigon uint256→string, besu BigInteger, nethermind UInt256) and five distinct comparison styles (5 numeric + 1 string-based) all converge. The proposed bug ("treating 0 as equality-only") would require a copy-paste error in any single client's logic; none found.
~12 fuzzing vectors recorded. T1.1 universal auth on mainnet. T1.2 universal auth on Sepolia. T1.3 universal auth on synthetic chain. T1.4 chain-specific auth matching current. T2.1 chain-specific auth not matching. **Priority adversarial T2.2**: chain_id == 0 on a chain configured with chain_id == 0 itself (universal-vs-equality logic produces same result). T2.3 chain_id > u64::MAX (u256-range). T2.4 chain_id = u256::MAX. T2.5 mixed universal + chain-specific auth list. **Priority T3.1**: erigon string-cmp robustness — verify canonical-decimal-string representation across various chain IDs. T4.1 chain_id mismatch + nonce mismatch (order of checks). T4.2 universal auth nonce reuse across chains. N1–N4 negative controls. No code changes warranted. Recommendations flagged out-of-scope: EIP-7702 spec could explicitly document `chain_id = 0` as "universal sentinel"; erigon defensive switch to numeric comparison (cosmetic); EF state-test coverage of universal-auth vectors.
See [item100/README.md](item100/README.md).

### 101. EIP-7702 self-delegation nonce ordering (speculative item S1.5)

**Status:** no-divergence-pending-fuzzing — audited 2026-04-30. **Hypothesis disconfirmed.** **Builds on:** items #82 (S1.1), #79 (S1.2), #93 (S1.6), #100 (S1.4), #91 (S8.3).
Cross-client audit of EIP-7702 auth tuple nonce checking when authority == tx.origin (self-delegation). Spec ordering: (1) caller's nonce is bumped by 1 at tx start, (2) auth list is processed with each auth's nonce checked against authority's current nonce, (3) authority's nonce bumped after successful auth. For self-delegation, auth.nonce must equal post-tx-bump value (N+1). The S1.5 hypothesis: a buggy client processing auths BEFORE the tx-level nonce bump would require auth.nonce = N (pre-bump value), violating spec.
Hypotheses H1–H6 (caller nonce bumped before auth list, self-delegation auth.nonce = N+1, post-success authority bump, multi-auth-same-authority sequential N+i, wrong-nonce skip, auth in pre-execution).
Finding: **Hypothesis disconfirmed.** All six clients correctly bump caller's nonce BEFORE auth list processing. revm `crates/handler/src/handler.rs:185-191` `pre_execution` calls `validate_against_state_and_deduct_caller` (which contains `caller.bump_nonce()` at `pre_execution.rs:181`) BEFORE `apply_eip7702_auth_list`. geth `core/state_transition.go:519-531` — line 523 `st.state.SetNonce(msg.From, GetNonce(msg.From)+1)` immediately followed by lines 526-531 `applyAuthorization` loop. erigon `execution/protocol/txn_executor.go:521-527` — `SetNonce(msg.From(), nonce+1)` then auth processing at line 727+. besu `MainnetTransactionProcessor.java:240` `sender.incrementNonce()` then `MainnetTransactionProcessor.java:272-287` `CodeDelegationProcessor.process`. nethermind `TransactionProcessor.cs:217` `ProcessDelegations` after sender nonce bump in standard flow. ethrex `default_hook.rs:80` `vm.increment_account_nonce(sender_address)` then `utils.rs:282-396` `eip7702_set_access_code`. Auth nonce check is direct equality in all six: revm `if authorization.nonce() != authority_acc_info.nonce { continue; }`; geth `if have := st.state.GetNonce(authority); have != auth.Nonce { return ErrAuthorizationNonceMismatch }`; ethrex `if authority_info.nonce != auth_tuple.nonce { continue; }`. Multi-auth-same-authority cascades correctly via fresh `get_account` reads per loop iteration (verified in ethrex `utils.rs:309`; same pattern in others). Post-success authority nonce bump uniform: revm `authority_acc.delegate(...)`, geth `SetNonce(authority, auth.Nonce+1)`, erigon `SetNonce(authority, authorityNonce+1)`, ethrex `increment_account_nonce(authority_address)`. The order-of-operations property (bump caller before auth processing) is enforced by 6 independent flows. A bug in any single client's ordering would surface as divergence on the T1.1 vs T1.2 fuzz pair.
~12 fuzzing vectors recorded. **Priority T1.1**: canonical self-delegation with auth.nonce=N+1 (post-bump value) — accepted. **Priority T1.2**: self-delegation with auth.nonce=N (pre-bump) — REJECTED. T1.3 self-delegation with auth.nonce=N+2 (future) — REJECTED. **Priority T2.1**: three sequential self-auths with nonces N+1, N+2, N+3 — all accepted, code = last designator, final E.nonce = N+4. T2.2 skip middle (wrong-nonce auth in middle of list) — first and third accepted, middle skipped. **Priority T3.1**: wrong-order client probe (T1.1 vs T1.2 directly exposes a bug-pattern client). T3.2 auth.nonce = u64::MAX (cross-cut with item #91). T3.3 self-delegation to zero address (delegation-clear path). T3.4 E has existing delegation, self-delegates to clear. T4.1 self-delegation + nonce overflow. T4.2 self-delegation + chain_id=0 (universal, cross-cut with item #100). N1–N3 negative controls. No code changes warranted. Recommendations flagged out-of-scope: EIP-7702 spec text could explicitly note the bump-before-auth ordering; EF state-test coverage of self-delegation vectors with nonce values {N, N+1, N+2}; deeper nethermind audit to confirm exact ordering in `TransactionProcessor.cs`.
See [item101/README.md](item101/README.md).

### 102. DELEGATECALL into 7702-delegated account (speculative item S1.3)

**Status:** no-divergence-pending-fuzzing — audited 2026-04-30. **Hypothesis disconfirmed.** **Builds on:** items #82 (S1.1), #79 (S1.2), #92 (S3.2).
Cross-client audit of DELEGATECALL composition with EIP-7702 delegation: contract X executes `DELEGATECALL A`, where A is a 7702-delegated EOA pointing to contract B's code. Spec composition: (1) DELEGATECALL evaluates target = A; (2) code resolution returns B's code (resolving A's 7702 designator); (3) new frame: storage/context = X (DELEGATECALL preserves caller), bytecode = B's code. Possible bugs: (a) treat A's marker as raw bytecode → InvalidOpcode halt on `0xef`; (b) resolve to B but use B's storage instead of X's; (c) ADDRESS opcode returns A or B instead of X.
Hypotheses H1–H7 (designator resolved at code-load, storage = X, ADDRESS = X, CALLER = X's caller, value preserved, static inherited, no raw-marker execution).
Finding: **Hypothesis disconfirmed.** All six clients correctly compose DELEGATECALL + 7702 via "resolve at code-load + preserve context at frame-create". revm `crates/interpreter/src/instructions/contract.rs:217-256` — `load_acc_and_calc_gas(to)` calls `load_account_delegated` which resolves 7702; CallInputs builds with `target_address = caller's target_address` (preserved = X), `caller = caller's caller_address` (preserved), `bytecode_address = to` (= A, for tracing), `known_bytecode = Some((bytecode_hash, bytecode))` (= B's code), `value = Apparent` (preserved), `is_static` inherited. geth `core/vm/evm.go:379-416` — `evm.resolveCode(addr)` resolves 7702 designator returning B's code; `NewContract(originCaller, caller, ...)` creates frame with `caller` field = originCaller (X's caller for CALLER opcode), `address` field = caller (= X for ADDRESS and storage). erigon `execution/vm/evm.go:448-450` delegates to shared `evm.call(DELEGATECALL, ...)` which uses `intraBlockState.ResolveCode(addr)` (line 282). besu `evm/src/main/java/.../operation/AbstractCallOperation.java:362+` `getCode` resolves through account's code cache; DelegateCallOperation extends AbstractCallOperation; MessageFrame propagates `address(this) = X`. nethermind `Nethermind.Evm/Instructions/EvmInstructions.Call.cs:194` `vm.CodeInfoRepository.GetCachedCodeInfo(codeSource, spec)` resolves designators (per item #79); new VmState carries `ExecutingAccount = X`. ethrex `crates/vm/levm/src/opcode_handlers/system.rs:340-349` — `vm.generic_call(gas_limit, msg_value, msg_sender, to, code_address, ..., bytecode, is_delegation_7702)` with explicit `is_delegation_7702: bool` parameter; `to = vm.current_call_frame.to` (preserved = X), `msg_sender` preserved, bytecode resolved separately and passed in. Three structural patterns observed: (1) `target_address` field preserved (revm, ethrex), (2) `address` field set to caller's address (geth, erigon), (3) `executingAccount` carried in frame state (besu, nethermind). All produce identical observable: storage operations in sub-frame target X's storage; ADDRESS=X; CALLER=X's caller; CALLVALUE preserved. The "code resolution is independent of frame construction" property makes the bug class structurally hard to introduce.
~14 fuzzing vectors recorded. T1.1 canonical SSTORE through DELEGATECALL+7702 (writes go to X). T1.2 ADDRESS opcode (returns X). T1.3 CALLER opcode (returns X's caller). T1.4 CALLVALUE preserved. **Priority adversarial T2.1**: deep chain X→A(→B)→C(→D) — multi-level DELEGATECALL+7702 composition; storage stays at X across levels. **Priority T2.2**: DELEGATECALL into 7702-EOA pointing to another 7702-EOA — single-hop rule (cross-cut with item #92 T2.6); A2's designator bytes treated as raw bytecode → InvalidOpcode halt on `0xef`. T2.3 zero-target designator (cleared, empty code). **Priority T2.4**: DELEGATECALL into 7702-EOA pointing to precompile — unusual but legal, all six handle uniformly. T2.5 non-existent target (empty bytecode). T3.1 STATICCALL→DELEGATECALL→7702→TSTORE (cross-cut with item #92). T3.2 SSTORE target verification. T3.3 SELFDESTRUCT through DELEGATECALL+7702 (self = X, cross-cut with #88/#95). T3.4 LOG0 address field (cross-cut with item #83). N1–N3 negative controls. No code changes warranted. Recommendations flagged out-of-scope: EIP-7702 spec composition note that DELEGATECALL preserves caller storage and 7702 affects only bytecode source; EF state-test coverage of DELEGATECALL+7702+SSTORE; multi-level chain probe (T2.1).
See [item102/README.md](item102/README.md).

### 103. Receipt bloom filter byte-ordering (speculative item S8.1)

**Status:** no-divergence-pending-fuzzing — audited 2026-04-30. **Hypothesis disconfirmed.**
Cross-client audit of EIP-1186 / Yellow Paper bloom filter algorithm: extract three 11-bit indices from first 6 bytes of keccak256, set those bits in 2048-bit array. **Bloom is consensus-relevant** via two paths: (1) receipts trie root (each receipt's RLP encodes the 256-byte bloom field; trie root committed to header.receiptsRoot); (2) block header `logs_bloom` field (OR of all receipt blooms; computed independently by each client; part of header hash).
Hypotheses H1–H3 (11-bit indices from first 6 keccak bytes, byte_pos = 255 - (idx >> 3), consensus relevance).
Finding: **Hypothesis disconfirmed.** All six clients use the canonical EIP-1186 algorithm via different idioms but produce identical bit positions. Three distinct integer-extraction patterns observed: (1) **uniform u16-be** — geth `core/types/bloom9.go:142-158` `binary.BigEndian.Uint16(hashbuf[0:]) & 0x7ff`, erigon `execution/types/bloom9.go:142-158` byte-identical (shared lineage). (2) **explicit byte arithmetic** — besu `datatypes/.../LogsBloomFilter.java:253-266` `((h[k] & 0x07) << 8) | h[k+1]`, then `byteIndex = BYTE_SIZE - 1 - index/8` and `bitIndex = index % 8`. (3) **u64 high-bits with inversion** — nethermind `Nethermind.Core/Bloom.cs:230-247` reads first 8 bytes as big-endian u64, extracts via `(u >> 48) & 0x07FF`, `(u >> 32) & 0x07FF`, `(u >> 16) & 0x07FF`, then `Index = 2047 - x` to match geth's byte-array convention. (4) **third-party crate** — ethrex `crates/common/types/receipt.rs:67-76` uses `ethereum_types::Bloom::accrue` with canonical EIP-1186; revm/reth uses `alloy-primitives::Bloom` similarly. Mathematical equivalence verified by concrete examples: u16=0x0000 → all set bit at byte 255 bit 0 (= bit 2047 in MSB-first numbering); u16=0x07FF → all set bit at byte 0 bit 7 (= bit 0 in MSB-first numbering); u16=0x07FF on nethermind → Index1 = 2047 - 2047 = 0 → bit position 0 → byte 255 bit 0 same as geth. The natural diversity of implementations (3 distinct integer-extraction patterns, 4 distinct integer types, 6 different test suites) provides strong defense against this class of bug.
~7 fuzzing vectors recorded. **Priority T1.1**: canonical S8.1 probe — topic = 0xFF...FF — verify all six produce byte-identical bloom output. T1.2 topic = 0x00...00. T1.3 single-byte topic. T1.4 standard address. T2.1 keccak input producing aliased indices (only 2 unique bits flipped). T2.2 1024-topic bloom saturation. T3.1 block-level aggregate logs_bloom. No code changes warranted.
See [item103/README.md](item103/README.md).

### 104. KZG `verifyKZGProof` with all-zero / edge-case inputs (speculative item S6.5)

**Status:** no-divergence-pending-fuzzing — audited 2026-04-30. **Hypothesis disconfirmed.**
Cross-client audit of POINT_EVALUATION precompile (`0x0a`, EIP-4844). Consensus-relevant: precompile output (or halt) is observable via SSTORE → state root. The S6.5 hypothesis: KZG library variations on all-zero / edge-case inputs.
Hypotheses H1–H6 (input length=192, version+sha256-match pre-check, c-kzg-4844 by default, alternative-library agreement, all-zero versioned_hash rejection, infinity-trivial-true).
Finding: **Hypothesis disconfirmed.** Two layers of defense make library-divergence unreachable in production. (1) **Pre-validation rejects malformed inputs before any KZG library call**: revm `crates/precompile/src/kzg_point_evaluation.rs:50-55` `if kzg_to_versioned_hash(commitment) != versioned_hash { Err(BlobMismatchedVersion) }`; besu `KZGPointEvalPrecompiledContract.java:172-181` explicit `versionedHash.get(0) != 0x01` then `sha256(commitment)` match; ethrex `precompiles.rs:971-973` `kzg_commitment_to_versioned_hash != versioned_hash → Err(ParsingInputError)`; geth/erigon/nethermind same pattern. (2) **Five-of-six clients use canonical c-kzg-4844 C library** via different language bindings: revm `c_kzg::ethereum_kzg_settings(8)`; geth/erigon Go bindings `c-kzg-4844`; besu `CKZG4844JNI` (line 31, 184-186); nethermind P/Invoke; ethrex `c_kzg::ethereum_kzg_settings(KZG_PRECOMPUTE)`. Identical C library = identical edge-case behavior. **Alternative library paths exist as feature-gated alternates**: revm has `arkworks` and `blst` features (`kzg_point_evaluation/arkworks.rs`, `kzg_point_evaluation/blst.rs`); ethrex has custom `crate::kzg::verify_kzg_proof` for no_std targets. These are NOT default; production builds use c-kzg. Test suites verify alternates agree with c-kzg on canonical EIP-4844 vectors. **Concrete edge cases**: (a) all-zero input — versioned_hash[0]=0x00 ≠ 0x01 → rejected pre-library in all six. (b) all-zero commitment with matching versioned_hash — c-kzg validates BLS12-381 G1 compressed encoding (no 0xc0 prefix), rejects with error → all clients halt. (c) infinity commitment (`0xc0 || [0;47]`) + matching versioned_hash + z=0, y=0, infinity proof — pairing identity `e(O, G2) * e(O, ...) = 1` → trivial-true → all clients return success with RETURN_VALUE (revm test `test_valid_input` at `kzg_point_evaluation.rs:137-145` confirms). The "single canonical library" property is the audit's defense: the consensus-relevant path goes through one C implementation across five clients, with revm/ethrex defensive alternates that must agree by construction.
~9 fuzzing vectors recorded. T1.1 all-zero input (halt at pre-check). **Priority T1.2**: infinity commitment + matching versioned hash → trivial-true via pairing identity. T1.3 all-zero commitment with matching versioned hash (invalid G1 encoding → halt). **Priority T2.1**: pairing edge case at curve subgroup boundary. **Priority T2.2 / T2.3**: revm self-equivalence (c-kzg vs arkworks vs blst features); ethrex c-kzg vs custom kzg fallback. T3.1 versioned_hash byte 0 ≠ 0x01 (cross-cut with S7.2). T3.2 commitment+hash bit-flip mismatch. N1 canonical valid input. N2 wrong input length. No code changes warranted. Recommendations flagged out-of-scope: regular fuzz of revm's arkworks/blst features against c-kzg on EIP-4844 test corpus; spec note documenting c-kzg as canonical reference; testnet operator caution on trusted-setup mismatch.
See [item104/README.md](item104/README.md).

## Erigon v3.0.0-beta1-3506-gc17602c771 full source re-audit (2026-04-20)

Re-ran the complete items #1–#54 audit against the updated erigon tree at commit `c17602c77175ad4c2ac0143761f74d86448be03d` by reading the current source (not by diffing against prior revisions). All prior erigon findings are reconfirmed; no regressions found.

### Items #1–#10 (precompile correctness, EIP-7702 baseline)

(all items migrated to per-item READMEs)

### Items #11–#20 (EIP-7623 floor, BLS MSM, scalar/subgroup, EVM audit)

(all items migrated to per-item READMEs)

### Items #21–#30 (KZG, ModExp, EIP-7702 gas, EF state tests, reviews)

(all items migrated to per-item READMEs)

### Items #31–#40 (Besu arithmetic, arithmetic edges, EIP-7702 delegation, SELFDESTRUCT)

(all items migrated to per-item READMEs)

### Items #41–#50 (BLAKE2f, EIP-7702 auth tuples, 0xef01 bytecode, admission, blob fee, SELFDESTRUCT)

(all items migrated to per-item READMEs)

### Items #51–#54 (EXP gas, empty account, access list, precompile OOG)

(all items migrated to per-item READMEs)

### Summary

The new erigon commit does not change any prior conclusions in this worklog. In particular:
- The D5 (`fake_exponential` u128 overflow) majority side still includes erigon.
- The D7 (EIP-161 empty-account removal) majority side still includes erigon.
- All Prague precompile implementations (BLS12-381, BN254, KZG, ModExp, ECRECOVER, P256VERIFY-not-present, BLAKE2f) are source-consistent with the previously-audited erigon version.
- No new divergence vectors surfaced during the re-audit.
