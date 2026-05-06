---
status: final
impact: none
last_update: 2026-05-04
builds_on: []
eips: [EIP-152, EIP-8141]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 24: Recent security fixes review (ethrex)

## Summary

The original audit identified security fixes in ethrex related to EIP-8141
frame transaction opcodes (`APPROVE`, 0xAA). Those opcodes are an ethrex
L2-specific feature not part of any standard EL fork (including Osaka) and
cannot be triggered via standard transactions. The finding remains: not
applicable to mainnet.

The current recheck adds a notable new item: the Blake2b x86_64 assembly
finalization-flag sanitization fix (commit `037c034052`, April 2026) that
corrects a potential wrong-output vulnerability in ethrex's BLAKE2F precompile
on x86_64. This fix is present in the current codebase. No cross-client
divergence is active.

## Question

Have recent ethrex security fixes introduced or resolved any divergences?
Specifically: (1) Are EIP-8141 frame transaction fixes applicable to Osaka?
(2) Has the Blake2b x86_64 assembly bug been fixed, and could it have caused
cross-client divergence before the fix? (3) Are recent safety improvements
EVM-visible?

## Hypotheses

- **H1.** EIP-8141 APPROVE opcode (0xAA) is not in the standard EVM dispatch
  for any mainnet fork including Osaka and cannot be triggered by standard
  transactions.
- **H2.** The Blake2b finalization-flag sanitization fix (commit `037c034052`)
  is present and correct — `movzx r8d, r8b` prevents garbage upper bits from
  producing a wrong IV offset in the BLAKE2F x86_64 assembly path.
- **H3.** Recent safety commits (overflow-safe conversions, panic removal) do
  not change EVM-observable outputs.

## Findings

### geth

No EIP-8141 opcodes. BLAKE2F uses Go's standard library; no x86_64 assembly
finalization-flag issue. H1 ✓ H3 ✓.

### besu

No EIP-8141 opcodes. BLAKE2F via JVM or native binding. H1 ✓ H3 ✓.

### erigon

No EIP-8141 opcodes. BLAKE2F uses Go standard library. H1 ✓ H3 ✓.

### revm

No EIP-8141 opcodes. BLAKE2F is a pure-Rust implementation. H1 ✓ H3 ✓.

### ethrex

**H1 — EIP-8141 not in mainnet dispatch:**

`crates/vm/levm/src/opcode_handlers/frame.rs` implements `APPROVE` (0xAA) and
related frame opcodes for EIP-8141. These are L2-specific and are NOT
registered in the standard opcode dispatch used by L1 execution. No standard
EL fork (Prague, Osaka) maps 0xAA as a defined opcode. H1 ✓.

**H2 — Blake2b finalization-flag fix (`crates/common/crypto/blake2f/x86_64.s`):**

The BLAKE2F precompile uses x86_64 assembly. The finalization flag `f` is
passed in register `r8`. Under the System V AMD64 ABI, upper bits of `r8` may
contain garbage. The bug: `(f + 1) * 32` used as an offset into the IV table
— garbage upper bits produce a large wrong offset, reading from unintended
memory and producing an incorrect BLAKE2F output.

Fix at `x86_64.s:62`:

```asm
movzx   r8d,    r8b     # Sanitize f: zero-extend to clear garbage upper bits
```

`movzx r8d, r8b` zero-extends the low byte of `r8` into `r8d`, clearing the
upper 32 bits before the arithmetic. The fix is present in the current code.

Divergence implication: if triggered (when `r8` had garbage upper bits at call
time), ethrex would produce a wrong BLAKE2F output while all other clients
produced the correct result — a potential 5-vs-1 divergence. The fix closes
this window. H2 ✓.

**H3 — Safety commits:**

`57544cac13` (replace panicking `U256::as_u64()`) and `93fd4f377b` (remove
unreachable panics) convert unreachable-code panics to proper error propagation.
From the external caller's view, a panic and an exceptional halt both result in
an error return — the EVM-visible behaviour is identical. H3 ✓.

### nethermind

No EIP-8141 opcodes. BLAKE2F uses managed C# implementation. H1 ✓ H3 ✓.

## Cross-reference table

| Client | H1: EIP-8141 not in mainnet | H2: Blake2b fix present | H3: safety commits EVM-invisible |
|---|---|---|---|
| geth | ✓ (feature absent) | n/a (Go stdlib) | ✓ |
| besu | ✓ | n/a (JVM) | ✓ |
| erigon | ✓ | n/a (Go stdlib) | ✓ |
| revm | ✓ | n/a (pure Rust) | ✓ |
| ethrex | ✓ 0xAA not in L1 dispatch | ✓ `movzx r8d, r8b` at `x86_64.s:62` | ✓ panic→error equiv |
| nethermind | ✓ | n/a (C# managed) | ✓ |

## Empirical tests

BLAKE2F is covered by the EF state-test corpus (EIP-152). After the fix, all
BLAKE2F test vectors pass through ethrex's x86_64 assembly path. The bug was
latent (depends on upper-register state at call time) rather than
systematically test-detected, but the fix is confirmed correct by verifying
the assembly change against the EIP-152 specification and the test corpus.

## Conclusion

No active cross-client divergence. H1 confirmed: EIP-8141 APPROVE is L2-only
and not applicable to any mainnet fork including Osaka. H2 confirmed: the
Blake2b x86_64 sanitization fix (`x86_64.s:62`) is present in the current
ethrex and closes a potential BLAKE2F wrong-output divergence. H3 confirmed:
safety commits are EVM-invisible. No further action required.
