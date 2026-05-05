# evm-breaker — LLM-driven EVM cross-client audit

An autonomous audit of the Ethereum execution layer across six production clients at the Prague (Pectra) hard fork, driven entirely by a large language model.

**Clients audited:** geth · erigon · besu · nethermind · ethrex · revm/reth  
**Scope:** 152 items covering EVM opcodes, precompiles, transaction validation, block header fields, system calls, and EIP-161/4788/2935/4844/7610/7685/7702 semantics at Prague.

---

## Methodology

The audit is structured as a sequence of hypothesis-driven items. Each item picks a candidate divergence surface, audits six client source trees in parallel, records the finding, and where a divergence is confirmed, produces a reproducing fixture (EF state test, EF blockchain test, Kurtosis devnet demo, or code-level reproducer).

Full methodology, prompt templates, and repository conventions: [METHODOLOGY.md](METHODOLOGY.md)

---

## Findings

13 confirmed divergences found. Reachability codes: **Active** = exploitable by anyone with 32 ETH and a validator slot (or by natural blob activity); **D** = dormant, requires synthetic state or a custom chain.

| # | Finding | Split | Permissive client(s) | Mainnet reach | Fixture |
|---|---|---|---|---|---|
| [#122](item122/) | `parentBeaconBlockRoot` absent from header: besu lacks fork-gating check; silently skips EIP-4788, state diverges on subsequent blocks | 5-vs-1 | besu | D — code-level only; engine API hash check blocks live exploitation (see note) | [blockchain test](item122/fixture/test_parentBeaconBlockRoot_missing.json) |
| [#121](item121/) | `withdrawalsRoot` absent from header: ethrex lacks fork-gating check | 5-vs-1 | ethrex | D — code-level only; engine API hash check blocks live exploitation (see note) | [blockchain test](item121/fixture/test_withdrawalsRoot_fork_gating.json) |
| [#127](item127/) | ethrex accepts blob versioned hash with 0x02 prefix | 5-vs-1 | ethrex | **Active** — 32 ETH validator proposes the block; ethrex accepts, all others reject | [Kurtosis demo](item127/kurtosis/) |
| [#45b](item45b/) | revm/reth `fake_exponential` u128 overflow → wrong BLOBBASEFEE | 5-vs-1 | revm/reth | D — threshold (`excess_blob_gas ≥ 284,284,039`) unreachable organically; blob fee grows as e^(excess/3.3M), exceeding 10,000 gwei/blob-gas at excess ≈ 100M; effectively unlimited capital required on mainnet (see `estimate_cost.py`) | [Kurtosis demo](item45b/kurtosis/) · [state test](item45b/blobbasefee_divergence.json) |
| [#89](item89/) | Second overflow at ~900M excess_blob_gas → 4-way BLOBBASEFEE split | 4-way | revm wraps; erigon/ethrex error; nethermind MaxValue | **Active** — extreme blob spam | [state test](item89/fixture/test_second_overflow.json) |
| [#52](item52/) | ethrex `!was_empty` guard: pre-existing empty accounts not deleted by EIP-161 | 5-vs-1 | ethrex | D — synthetic state | [state tests](item52/) |
| [#62](item62/) | revm/reth missing EIP-7610 storage-root collision check in CREATE | 4-vs-2 | revm/reth + geth (allowlist) | D — custom genesis | [Kurtosis demo](item62/kurtosis_demo/) · [state test](item62/fixture/) |
| [#99](item99/) | `codeHash=0` in EIP-161 predicate: 3-vs-3 split | 3-vs-3 | revm, erigon, besu | D — synthetic state | [code-level](item99/fixture/) |
| [#96](item96/) | ethrex skips zero-amount withdrawal; pre-existing empty account not deleted | 5-vs-1 | ethrex | D — validators don't issue zero-amount | [blockchain test](item96/fixture/test_preexisting_empty_account_withdrawal.json) |
| [#107](item107/) | geth has no empty-code pre-check for EIP-7002/7251 system calls | 1-vs-4 | geth | D — custom chain | [code-level](item107/fixture/empty_code_check.go) |
| [#86](item86/) | EIP-4788 halt-on-revert: geth/erigon/ethrex tolerate; besu/reth strict | 3-vs-2 | geth, erigon, ethrex | D — non-canonical bytecode | [blockchain test](item86/fixture/test_4788_revert.json) |
| [#90](item90/) | EIP-2935 syscall-revert: erigon/nethermind bypass EVM; geth panics; besu crashes | EVM-bypass vs EVM-call | erigon, nethermind | D — non-canonical bytecode | [blockchain test](item90/fixture/test_2935_revert.json) |
| [#106](item106/) | EIP-6110 deposit log ABI offset validation: geth blind-extracts, others validate | 1-vs-3+ | geth | D — custom chain | [code-level](item106/fixture/) |

### Cross-cutting observations

**Header-field fork-gating class** ([#121](item121/), [#122](item122/)): every new-at-fork header field has at least one permissive client, but the permissive set differs per field — no shared abstraction forces consistency. Only **erigon** and **reth** are strict on all three audited fields. (Note: [#108](item108/) — `requestsHash` — was also part of this class but is closed: T2.1 patched in geth, T2.2 impossible on post-Pectra chains.)

| Field | Fork | Permissive |
|---|---|---|
| `withdrawalsRoot` | Shanghai | **ethrex** |
| `parentBeaconBlockRoot` | Cancun | **besu** |
| `requestsHash` | Prague | ~~geth, besu~~ — closed, see [#108](item108/) |

**Note on #121/#122 exploitability**: the permissive clients lack the H2 fork-gating check in their *protocol-level header validators*, and the divergence is confirmed by EF blockchain tests (which use the RLP block-import path). However, it cannot be exploited on a live network through the standard consensus mechanism. `engine_newPayloadV3` takes `parentBeaconBlockRoot` as a **separate third parameter**; the EL includes it in the block header before computing the `blockHash`. A modified EL that omits the field from the header would produce a `blockHash` inconsistent with what receiving ELs compute (they include the third-param value), and all clients — strict and permissive alike — would reject the payload on the hash check before the fork-gating check is ever reached. The divergence lives in the code and is verified at the RLP-import level; it does not propagate through the engine API.

**ethrex EIP-161 class** ([#52](item52/), [#96](item96/)): two independent code paths (`!was_empty` guard and `filter(amount>0)` in withdrawals) share the same root cause — EIP-161 never fires on accounts ethrex doesn't touch.

**geth system-call asymmetry** ([#86](item86/), [#90](item90/)): `ProcessBeaconBlockRoot` silently discards errors; `ProcessParentBlockHash` panics. Opposite error semantics in the same file.

### Selected non-findings

| # | Claim | Verdict |
|---|---|---|
| [#131](item131/) | ethrex `FP2_ZERO_MAPPED_TO_G2` constant possibly wrong | Correct — byte-for-byte match with geth |
| [#112](item112/) | erigon AA type 0x05 active on mainnet | Non-finding — gated by `AllowAA=false` |
| [#115](item115/)–[#128](item128/) | Encoding divergence across typed tx sigHash/RLP | No divergence — all six byte-identical |
| [#144](item144/) | CREATE2 collision bypasses EIP-7702 designator overwrite | Blocked — EIP-684 fires uniformly |
| [#108](item108/) | `requestsHash` fork-gating gap in geth/besu | Closed — T2.1 patched in geth; T2.2 impossible on post-Pectra (no pre-Prague slots remain) |

---

## Repository layout

```
itemNN/          per-item audit and fixtures
  README.md      finding, hypotheses, client code references
  fixture/       reproducing test (EF state/blockchain test, Go/Rust/Python)
WORKLOG.md       full sequential audit log (152 items)
METHODOLOGY.md   prompt templates and process documentation
AGENTS.md        agent instructions
item45b/kurtosis/   live devnet demo (blob-fee fork, revm/reth fake_exponential overflow)
```
