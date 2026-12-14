# evm-breaker — LLM-driven EVM cross-client audit

An autonomous audit of the Ethereum execution layer across six production clients at the Fusaka (Osaka + Fulu) hard fork, driven entirely by a large language model.

**Clients audited:** geth · erigon · besu · nethermind · ethrex · evm2/reth (formerly revm/reth)

---

## Methodology

The audit is structured as a sequence of hypothesis-driven items. Each item picks a candidate divergence surface, audits six client source trees in parallel, records the finding, and where a divergence is confirmed, produces a reproducing fixture (EF state test, EF blockchain test, Kurtosis devnet demo, or code-level reproducer).

Full methodology, prompt templates, and repository conventions: [METHODOLOGY.md](METHODOLOGY.md)

Every item in the audit (whether or not it produced a divergence): [ITEM_TOC.md](ITEM_TOC.md)

---

## Active findings (as of 2026-12-14)

| # | Finding | Split | Mainnet reach |
|---|---|---|---|
| [#161](items/161/) | EIP-8037 reinterprets EIP-7825's 2^24 tx.gas_limit cap as a regular-gas-only cap. ethrex (validation.rs:150) disables the cap entirely on Amsterdam — accepts unbounded tx.gas_limit. geth (state_transition.go:392) skips the pre-execution check on Amsterdam and relies on buyGas() pool-deduction at line 362 — soft cap only. besu/erigon/reth enforce intrinsic regular-gas cap; only besu adds an explicit runtime regular-gas check. nethermind unclear. Multi-way; splits [geth, ethrex] as the clearest outliers. | geth, ethrex (2-vs-4) | Active — Glamsterdam |
| [#164](items/164/) | revm's post-hoc state-delta BAL recorder correctly handles accessed-but-unchanged ACCOUNTS via empty BalWrites entries (initial account-level hypothesis refuted), but does NOT capture SLOAD-only STORAGE reads — update_reads() exists at bal/account.rs:353 but is never invoked during commit(). Storage reads only enter via external try_from_alloy(). 1-vs-5 split on every block with any pure SLOAD. | reth (1-vs-5) | Active — Glamsterdam |
| [#165](items/165/) | EIP-7928 SELFDESTRUCT-in-tx requires no nonce/code changes for the destroyed account, balance entry only if pre-tx > 0, and intra-tx storage writes demoted to storage_reads. nethermind and reth/revm both record nonce_changes and code_changes for SELFDESTRUCT'd accounts (rule 2/3 violations); ethrex's track_selfdestruct() and geth's selfDestructed-skip-finalise are spec-aligned. besu/erigon agree on rules 2-3. | nethermind, reth (2-vs-4) | Active — Glamsterdam |
| [#166](items/166/) | EIP-7928 says zero block reward MUST NOT cause coinbase inclusion. geth (state_transition.go:720 — explicit GetBalance with TODO), besu (MainnetTransactionProcessor.java:569 — getOrCreate+addTouchedAccount unconditional), reth (load_account_mut+incr_balance(0) creates EvmState entry → coinbase in BAL via #164's empty-BalWrites mechanism) all violate. erigon spec-aligned (skips AddBalance when tipAmount=0). ethrex spec-aligned via gas_price≠0 heuristic. nethermind unclear. | geth, besu, reth (3-vs-3) | Active — Glamsterdam |
| [#167](items/167/) | EIP-7928 says authority MUST be in BAL only if loaded into accessed_addresses; auth-fail-before-load MUST NOT be included. besu records preemptively at CodeDelegationProcessor.java:128 — confirmed 1-vs-5 spec violation. geth, erigon, nethermind, ethrex, reth/revm all record only after ecrecover succeeds. | besu (1-vs-5) | Active — Glamsterdam |
| [#170](items/170/) | EIP-7928 mandates EIP-7002 / EIP-7251 dequeue's slot-4+ reads in storage_reads. nethermind suppresses them via predicate exemption at BlockAccessList.cs:626 (IsFreeStorageReadAccount, hardcoded against the two predeploy addresses); reth omits them via the broader item-#164 storage_reads bug. geth/besu/erigon/ethrex emit them. 4-vs-2 split on every block with active withdrawal/consolidation queues. | nethermind, reth (2-vs-4) | Active — Glamsterdam |
| [#171](items/171/) | reth omits the post-exec BAL-index bump after apply_post_execution_changes() at execute.rs:618 and at the eth_blockAccessList RPC helper bal.rs:58 — confirmed source-level; post-exec EIP-7002/7251 entries get block_access_index = n instead of n+1, diverging from the canonical 5 on every Glamsterdam block with non-empty post-exec queues. | reth (1-vs-5) | Active — Glamsterdam |
| [#173](items/173/) | EIP-7928 demands no-op SSTORE (post=pre) be demoted to storage_reads, not storage_changes. nethermind keeps the slot in storage_changes (per-index dedup ignores pre-tx baseline); reth/revm omits the slot entirely (journal diff sees no mutation, then never calls update_reads()). geth, besu, erigon, ethrex all demote correctly. 4-vs-2 split. | nethermind, reth (2-vs-4) | Active — Glamsterdam |
| [#176](items/176/) | EIP-7928 BAL recording for the two pre-execution system contracts (EIP-2935 history storage, EIP-4788 beacon root). Symmetric to item #170 (post-exec EIP-7002/7251) but at block_access_index=0. Source-level audit (2026-05-10): geth/besu/erigon/ethrex/nethermind spec-aligned (pre-exec system calls flow through the standard recorder; nethermind's IsFreeStorageReadAccount predicate at BlockAccessList.cs:624-629 hardcodes only EIP-7002/7251, so EIP-2935/4788 reads land normally). reth/revm omits storage_reads via the broader item #164 bug (update_reads() at bal/account.rs:353 never invoked by commit()). 5-vs-1 split on every Glamsterdam block. | reth (1-vs-5) | Active — Glamsterdam |
| [#44](items/044/) | revm/reth bytecode-decoder rejects malformed `0xef01...` prefixes as bad EIP-7702 designators; 5 strict clients accept as legacy bytecode | reth (1-vs-5) | D — custom chain |
| [#45](items/045/) | tx-level consequence of #44: revm/reth refuse state with malformed `0xef01...` sender bytecode; 5 strict clients reject the tx instead | reth (1-vs-5) | D — custom chain |
| [#45b](items/045b/) | revm/reth `fake_exponential` u128 overflow → wrong BLOBBASEFEE | reth (1-vs-5) | D — custom chain |
| [#52](items/052/) | ethrex `!was_empty` guard: pre-existing empty accounts not deleted by EIP-161 | ethrex (1-vs-5) | D — custom chain |
| [#60](items/060/) | ethrex `amount > 0` filter in process_withdrawals composes with #52 EIP-161 bug; forks on zero-amount withdrawal to pre-existing empty account | ethrex (1-vs-5) | D — custom chain |
| [#61](items/061/) | revm/reth `fake_exponential` u128 overflow surface (#45b carryover) under Prague EIP-7691/7918 schedule | reth (1-vs-5) | D — custom chain |
| [#62](items/062/) | EIP-7610 retirement flip: ethrex still rejects storage-only CREATE, while geth inherits and evm2/reth leaks pre-existing storage at commit | ethrex, geth, reth (3-vs-3) | D — custom chain |
| [#86](items/086/) | EIP-4788 system-call halt-on-revert: only reth strict-rejects per spec; geth/erigon/ethrex/nethermind tolerate; besu crashes | besu, erigon, ethrex, geth, nethermind (5-vs-1) | D — custom chain |
| [#90](items/090/) | EIP-2935 syscall-revert: erigon/nethermind bypass EVM and extend the bad-block chain; geth/besu/reth/ethrex halt | erigon, nethermind (2-vs-4) | D — custom chain |
| [#112](items/112/) | erigon parses tx type 0x05 (gated by `--aa`, off on mainnet); ethrex parses 0x7d/0x7e for L2 — by-design custom-chain extensions | erigon, ethrex (2-vs-4) | D — custom chain |
| [#189](items/189/) | evm2 v1.0.0 pinned by reth hardcodes WARM_STORAGE_READ_COST (100) on EIP-2780 top-level delegation (custom-chain split); four other post-v1.0.0 evm2/BAL bugs are contained in stock reth. | reth (1-vs-5) | D — custom chain |
| [#190](items/190/) | evm2-jit (v1.0.0, opt-in via reth --jit, default-off) has two consensus-soundness defects (GasTracker lacks #[repr(C)] despite offset-0 JIT loads; can_run_compiled omits EIP-8037 state_gas_spilled, overflowing the signed i64 gas counter into spurious OOG when remaining+spilled > i64::MAX on custom-chain gas limits/GasParams) plus compile-time DoS/crash surfaces (StackSection u16/i16 saturation panics in 10.67 KiB code, caught via catch_unwind in reth; LLVM MachineBlockPlacement 2 MiB worker stack overflow SIGSEGV/SIGABRT, isolated to helper by reth's Unix OutOfProcess mode unless EVM2_JIT_MODE=in-process; four uncapped quadratic analysis passes). The other 5 clients ship no EVM-to-native bytecode JIT. | reth (1-vs-5) | D — custom chain |
| [#195](items/195/) | Multi-way numeric/validation splits across all 6 clients: evm2/reth saturating_add upfront balance check (S1); besu/erigon EIP-1559 baseFee wrap vs reth/ethrex u64 cap vs geth raw-RLP >2^256 (S2); besu 2^63 crash & erigon/nethermind/ethrex/reth/geth EIP-7918 & FakeExponential splits (S3); ethrex/besu signed 64-bit gas/blobGas bugs (S5-S6); nethermind legacy v>64b, besu Type-1 8B chain_id, ethrex u64 max_fee_per_gas (S7); besu BPO3-activates-Amsterdam & reth ForkId ordering (S8) | geth, besu, erigon, reth, ethrex, nethermind (6-vs-0) | D — custom chain |
| [#196](items/196/) | Across seven state/fork-gating surfaces at the 2026-12-13 pins: (S5) ethrex omits `fork >= Prague` on EIP-3607 sender exemption, CALL-family, and top-level `tx.to` 0xef0100 resolution (1-vs-5 custom-chain split); (S1) besu Bonsai `getStorageValueByStorageSlotKey` omits `storageToClear` after `CREATE` clears tombstones (stale read + SLOAD resurrection + EIP-2200 gas corruption), geth MPT errors on EIP-161 empty-with-storage, reth sync/sparse-trie/cache drop storage wipes, ethrex skips pre-existing empty deletions, nethermind `BuildUp` defers EIP-161 commit; (S3) all 6 agree on precompile EXTCODE*, but split on synthetic 0xef0100 at/to precompiles (`ethrex`/`nethermind`/`besu`); (S4) RIPEMD-160 `0x03` nested/edge reverts split besu (2-level), erigon (0-then-1 revert), reth/evm2 (value=1 revert), nethermind (zero-bal SELFDESTRUCT), and ethrex (all); (S2/S6/S7) clean on canonical MPT Prague/Osaka/Amsterdam (with reth ungated `engine_getInclusionListV1` RPC bleed and besu non-finally reset note). | geth, besu, erigon, reth, ethrex, nethermind (6-vs-0) | D — custom chain |
| [#200](items/200/) | Reth wipe-marker-free trie leaks parent storage on pre-Cancun/synthetic DestroyedChanged & payload-builder, and evm2 df9d3445 + geth finaliseAmsterdam retain pre-existing storage on EIP-8246 survivors; Reth prewarm-reuse, Besu EVM v2, and Besu pow2 UInt256 are sound. | reth, geth, ethrex (3-vs-3) | D — custom chain |
| [#201](items/201/) | All four H2-2026 prime-inversion fast paths (ethrex safegcd/CIOS, erigon gnark/big.Int, nethermind divstep, evm2 inv_mod) and Osaka EIP-7823/7883 bounds are sound; pre-Osaka custom-chain gas saturation splits 4-vs-2 at exp_len=2^32 (erigon, nethermind u32 cap), wraps Long.MAX_VALUE*3 in besu at exp_len=2^60, and splits 3-way at exp_len=2^64+1 (geth truncates to 0x03, reth returns 0x00, others OOG). | erigon, nethermind, besu, geth, reth (5-vs-1) | D — custom chain |
| [#89](items/089/) | Second `fake_exponential` overflow at ~900M excess_blob_gas → 4-way BLOBBASEFEE split | erigon, ethrex, nethermind, reth (4-vs-2) | D — synthetic state |
| [#96](items/096/) | ethrex skips zero-amount withdrawal; pre-existing empty account not deleted | ethrex (1-vs-5) | D — synthetic state |
| [#99](items/099/) | `codeHash=0` in EIP-161 predicate: 3-vs-3 split | besu, erigon, reth (3-vs-3) | D — synthetic state |
| [#106](items/106/) | EIP-6110 deposit log ABI offset validation: geth blind-extracts, others validate | geth (1-vs-5) | D — synthetic state |
| [#107](items/107/) | reth/evm2 omits empty-code pre-check on EIP-7002/7251/8282 request system calls (geth fixed; 1-vs-5 flip) | reth (1-vs-5) | D — synthetic state |
| [#108](items/108/) | T2.2 pre-Prague-disallow of `requestsHash` header missing in geth/besu (T2.1 closed; unreachable on post-Pectra) | besu, geth (2-vs-4) | D — synthetic state |
| [#121](items/121/) | `withdrawalsRoot` absent from header: ethrex lacks fork-gating check | ethrex (1-vs-5) | D — synthetic state |
| [#122](items/122/) | `parentBeaconBlockRoot` absent from header: besu lacks fork-gating check; silently skips EIP-4788, state diverges on subsequent blocks | besu (1-vs-5) | D — synthetic state |
| [#169](items/169/) | EIP-7928 says withdrawal recipients MUST be in BAL regardless of amount. All 6 clients record them — BAL hashes match. Ethrex composes with #60: BAL recorder records the recipient (extend_touched_addresses bypasses the amount filter), but the state-transition pipeline filters amount > 0 in process_withdrawals — recipient address is NOT actually touched in state, so EIP-161 cleanup of pre-existing empty accounts doesn't fire. The divergence shows up as a state-root mismatch, NOT a BAL hash mismatch. | ethrex (1-vs-5) | D — synthetic state |
| [#188](items/188/) | Multi-way U256 balance overflow split: geth/erigon/nethermind wrap mod 2^256, reth/evm2 saturates on CALL/SELFDESTRUCT/withdrawals (wraps on CREATE/fees), besu throws ArithmeticException, ethrex errors (and panics on withdrawals) | besu, ethrex, reth (3-vs-3) | D — synthetic state |
| [#194](items/194/) | System-call isolation splits across four crafted-state surfaces: nethermind parallel-BAL transient-storage leak, geth/erigon/ethrex/reth delegated-syscall warming and Amsterdam target-access gas, and ethrex zero BLOBBASEFEE/BASEFEE and SYSTEM_ADDRESS BAL suppression | geth, erigon, reth, ethrex, nethermind (5-vs-1) | D — synthetic state |
| [#204](items/204/) | Erigon's default-on precompile cache serves hits on a keyless 128-bit maphash (key, check) without raw-key equality check (synthetic-state split); all six clients' SIMD JUMPDEST/noPushBefore analyzers (including EIP-8024) and custom EXP/u256_div fast paths converge. | erigon (1-vs-5) | D — synthetic state |
| [#175](items/175/) | EIP-7928 Engine API: all 6 clients use camelCase `blockAccessList` JSON field (alloy `serde(rename_all = "camelCase")` applies to reth despite snake_case Rust field names). Hex-encoded RLP everywhere. Empty-BAL serialization differs: erigon `omitempty`, ethrex `skip_serializing_if`, besu conditional, nethermind `JsonRequired` always-include. Validation strictness varies (erigon/reth explicit, besu/ethrex implicit RLP failure). All differences are operational, not consensus-level. | reth (1-vs-5) | D — contained upstream |
| [#185](items/185/) | EIP-7594 mandates a 6-blob-per-tx limit enforced at THREE checkpoints (submission, network, block). All 6 clients use the constant `6` correctly; geth/besu/erigon/nethermind/reth enforce at all three checkpoints. ethrex enforces ONLY at block-execution time (default_hook.rs:636); its mempool `validate_transaction` at blockchain.rs:2411 has no per-tx blob count check. Spec-text violation but consensus-preserving — block-validation catches it. Relay-interop / mempool-DoS surface only. | ethrex (1-vs-5) | D — contained upstream |
| [#187](items/187/) | EIP-7594 §"Networking" requires blob-tx senders to compute cell KZG proofs and include them in the EIP-4844 tx-pool wrapper. All 6 clients implement cell-proof support; geth/besu/reth/ethrex/nethermind hard-cutoff V0 wrappers post-Osaka. erigon auto-upgrades V0→V1 server-side at JSON-RPC submission (rpc/jsonrpc/send_transaction.go:64-70) for tooling backward compat — spec-text deviation but consensus-preserving (V1 wrappers propagate normally). | erigon (1-vs-5) | D — contained upstream |
| [#191](items/191/) | ethrex/main (`v33.0.0-149-g7d85e3fe8`) carries five unmerged storage/Engine-API/RPC defects: (1) `CanonicalChainCache::get(u64::MAX)` collides with `EMPTY_SLOT=u64::MAX` returning `Some(0x00..00)` (blocked from EVM `BLOCKHASH`); (2) `forkchoice_update_locked_with_head` borrows `&_guard` across detached `spawn_blocking`, releasing `fcu_lock` on HTTP cancellation mid-DB-commit; (3) witness (+ destructive prune) & BAL persist to RocksDB before block staging; (4) `install_overlay_for_reorg`/`abort_reorg` clear `disk_state_root` but leave `LatestBlockHeader::state_root_on_disk` stale (plus U1/U2/U4 known-bug tests); (5) `eth_simulateV1` unchecked `prev_timestamp + 12` wraps/panics (geth also wraps silently in Go). 1-vs-5 on Surfaces 1–4 (`ethrex`), 2-vs-4 on Surface 5 (`ethrex`, `geth`); `contained` (no deterministic L1 state-root split). | geth, ethrex (2-vs-4) | D — contained upstream |
| [#193](items/193/) | geth/erigon `rlp.Stream.Kind()` checks nested payload size against stale pre-header `listLimit`, causing `uint64` underflow in `Stream.List()` on `C2C20102`, but balanced `ListEnd()` + EOF checks contain all consensus txs/BALs/blocks (6-of-6 reject); geth `rlpgen` accepts wrong-kind empty `0x80`/`0xC0` for `nilList`/`nilString` (unused in consensus decoders); raw RLP `Header` optional-hash `0x80` accepted by besu/ethrex/nethermind vs rejected by geth/erigon/reth (contained post-merge) | geth, besu, erigon, ethrex, nethermind (5-vs-1) | D — contained upstream |

## Remediated findings

| # | Finding | Split | Mainnet reach |
|---|---|---|---|
| [#15](items/015/) | ethrex BLS12-381 `from_uncompressed` misinterpreted byte[0]=0x40 as the infinity flag, returning the identity point instead of rejecting coords ≥ p (5-vs-1; fixed upstream in ethrex 28f3e58677) | ethrex (1-vs-5) | Active — anyone |
| [#163](items/163/) | ethrex `restore_cache_state` omitted `exists` flag; reverted tx that touched a non-existent address leaked `exists=true` into the per-tx cache, causing a same-block EIP-7702 SetCode tx with that authority to apply the spurious 12500-gas refund (5-vs-1; fixed upstream in ethrex d71b53d68 / v12.0.0-rc.2) | ethrex (1-vs-5) | Active — anyone |
| [#127](items/127/) | ethrex accepted blob versioned hash with 0x02 prefix (5-vs-1; fixed upstream in ethrex 0458d5e67) | ethrex (1-vs-5) | Active — proposer |

## Cross-cutting observations

**Header-field fork-gating class** ([#121](items/121/), [#122](items/122/)): every new-at-fork header field has at least one permissive client, but the permissive set differs per field — no shared abstraction forces consistency. Only **erigon** and **reth** are strict on all three audited fields. (Note: [#108](items/108/) — `requestsHash` — was also part of this class but is closed: T2.1 patched in geth, T2.2 impossible on post-Pectra chains.) For why the divergence doesn't propagate through the engine API on mainnet, see each item's own *Engine-API non-exploitability* section.

| Field | Fork | Permissive |
|---|---|---|
| `withdrawalsRoot` | Shanghai | **ethrex** |
| `parentBeaconBlockRoot` | Cancun | **besu** |
| `requestsHash` | Prague | ~~geth, besu~~ — closed, see [#108](items/108/) |

**ethrex EIP-161 class** ([#52](items/052/), [#96](items/096/)): two independent code paths (`!was_empty` guard and `filter(amount>0)` in withdrawals) share the same root cause — EIP-161 never fires on accounts ethrex doesn't touch.

**geth system-call asymmetry** ([#86](items/086/), [#90](items/090/)): `ProcessBeaconBlockRoot` silently discards errors; `ProcessParentBlockHash` panics. Opposite error semantics in the same file.

---

## Repository layout

```
itemNN/          per-item audit and fixtures
  README.md      finding, hypotheses, client code references
  fixture/       reproducing test (EF state/blockchain test, Go/Rust/Python)
WORKLOG.md       full sequential audit log (152 items)
METHODOLOGY.md   prompt templates and process documentation
AGENTS.md        agent instructions
items/045b/kurtosis/   live devnet demo (blob-fee fork, revm/reth fake_exponential overflow)
```
