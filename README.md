# evm-breaker — LLM-driven EVM cross-client audit

An autonomous audit of the Ethereum execution layer across six production clients at the Fusaka (Osaka + Fulu) hard fork, driven entirely by a large language model.

**Clients audited:** geth · erigon · besu · nethermind · ethrex · revm/reth

---

## Methodology

The audit is structured as a sequence of hypothesis-driven items. Each item picks a candidate divergence surface, audits six client source trees in parallel, records the finding, and where a divergence is confirmed, produces a reproducing fixture (EF state test, EF blockchain test, Kurtosis devnet demo, or code-level reproducer).

Full methodology, prompt templates, and repository conventions: [METHODOLOGY.md](METHODOLOGY.md)

Every item in the audit (whether or not it produced a divergence): [ITEM_TOC.md](ITEM_TOC.md)

---

## Active findings (as of 2026-05-09)

### Glamsterdam BAL audit (EIP-7928, status: source-code-reviewed; empirical fixtures pending)

Forward-looking divergences that materialise on day 1 of
Glamsterdam activation. See [forks/glamsterdam.md](forks/glamsterdam.md)
for the fork pipeline and devnet branches; [items/160/](items/160/)
is the BAL audit's root mapping.

| # | Finding | Split | Mainnet reach |
|---|---|---|---|
| [#164](items/164/) | revm omits SLOAD-only `storage_reads` from BAL — `update_reads()` exists at `bal/account.rs:353` but is never called by `commit()` | reth (1-vs-5) | Glamsterdam day-1 — every block with any pure SLOAD |
| [#165](items/165/) | SELFDESTRUCT-in-tx records nonce/code changes for the destroyed account: nethermind via `DeleteAccount` LIFO; reth via `AccountInfoBal::update` against `empty_info` | nethermind, reth (2-vs-4) | Glamsterdam day-1 — every SELFDESTRUCT execution |
| [#166](items/166/) | Coinbase forced into BAL on zero-priority-fee blocks: geth's `state.GetBalance(coinbase)` (TODO-flagged), besu's `getOrCreate+addTouchedAccount`, reth's `load_account_mut+incr_balance(0)` | geth, besu, reth (3-vs-3) | Glamsterdam day-1 — synthetic blocks; mainnet rare |
| [#167](items/167/) | EIP-7702 authority recorded in BAL preemptively before ecrecover validation completes: besu `CodeDelegationProcessor.java:128` | besu (1-vs-5) | Glamsterdam day-1 — every type-4 tx with chain_id-mismatched / failed-ecrecover auth |
| [#168](items/168/) | SYSTEM_ADDRESS unfiltered in BAL: geth's recorder records the system caller during EIP-2935/EIP-4788 system calls | geth (1-vs-5) | Glamsterdam day-1 — **every block** runs system calls |
| [#170](items/170/) | EIP-7002 / EIP-7251 dequeue's slot-4+ reads missing from `storage_reads`: nethermind explicit predicate exemption (`BlockAccessList.cs:626`); reth via #164 | nethermind, reth (2-vs-4) | Glamsterdam day-1 — every block with active validator queues |
| [#171](items/171/) | reth's `apply_post_execution_changes()` runs without bumping BAL index from `n` to `n+1` — post-exec entries get tagged with the wrong index. Same bug in the `eth_blockAccessList` RPC helper | reth (1-vs-5) | Glamsterdam day-1 — every block with non-empty post-exec queues |
| [#173](items/173/) | No-op SSTORE (`SSTORE x` with pre=`x`): nethermind keeps in `storage_changes` (per-index dedup ignores pre-tx baseline); reth omits the slot entirely (no `EvmState` entry) | nethermind, reth (2-vs-4) | Glamsterdam day-1 — common contract patterns |
| [#169](items/169/) | ethrex withdrawal recipient amount=0 internal inconsistency: BAL records via `extend_touched_addresses` but state-transition `process_withdrawals` filters `amount > 0` (composes with #60). State root diverges, BAL hash matches | ethrex (1-vs-5; state-side) | D — synthetic state |

**Summary**: 14 confirmed BAL-related divergences across 5 of 6
clients. erigon clean; ethrex clean on BAL hash. reth/revm
carries 6 surfaces (5 sharing the same architectural choice —
state-delta-only recording). nethermind 3, besu 2, geth 2.
4 surfaces (#164, #168, #170, #171) fire on every Glamsterdam
block.

### Pre-Glamsterdam findings (Fusaka-era; status: final)

| # | Finding | Split | Mainnet reach |
|---|---|---|---|
| [#44](items/044/) | revm/reth bytecode-decoder rejects malformed `0xef01...` prefixes as bad EIP-7702 designators; 5 strict clients accept as legacy bytecode | reth (1-vs-5) | D — custom chain |
| [#45](items/045/) | tx-level consequence of #44: revm/reth refuse state with malformed `0xef01...` sender bytecode; 5 strict clients reject the tx instead | reth (1-vs-5) | D — custom chain |
| [#45b](items/045b/) | revm/reth `fake_exponential` u128 overflow → wrong BLOBBASEFEE | reth (1-vs-5) | D — custom chain |
| [#52](items/052/) | ethrex `!was_empty` guard: pre-existing empty accounts not deleted by EIP-161 | ethrex (1-vs-5) | D — custom chain |
| [#60](items/060/) | ethrex `amount > 0` filter in process_withdrawals composes with #52 EIP-161 bug; forks on zero-amount withdrawal to pre-existing empty account | ethrex (1-vs-5) | D — custom chain |
| [#61](items/061/) | revm/reth `fake_exponential` u128 overflow surface (#45b carryover) under Prague EIP-7691/7918 schedule | reth (1-vs-5) | D — custom chain |
| [#62](items/062/) | revm/reth missing EIP-7610 storage-root collision check in CREATE | geth, reth (2-vs-4) | D — custom chain |
| [#86](items/086/) | EIP-4788 system-call halt-on-revert: only reth strict-rejects per spec; geth/erigon/ethrex/nethermind tolerate; besu crashes | besu, erigon, ethrex, geth, nethermind (5-vs-1) | D — custom chain |
| [#90](items/090/) | EIP-2935 syscall-revert: erigon/nethermind bypass EVM and extend the bad-block chain; geth/besu/reth/ethrex halt | erigon, nethermind (2-vs-4) | D — custom chain |
| [#112](items/112/) | erigon parses tx type 0x05 (gated by `--aa`, off on mainnet); ethrex parses 0x7d/0x7e for L2 — by-design custom-chain extensions | erigon, ethrex (2-vs-4) | D — custom chain |
| [#89](items/089/) | Second `fake_exponential` overflow at ~900M excess_blob_gas → 4-way BLOBBASEFEE split | erigon, ethrex, nethermind, reth (4-vs-2) | D — synthetic state |
| [#96](items/096/) | ethrex skips zero-amount withdrawal; pre-existing empty account not deleted | ethrex (1-vs-5) | D — synthetic state |
| [#99](items/099/) | `codeHash=0` in EIP-161 predicate: 3-vs-3 split | besu, erigon, reth (3-vs-3) | D — synthetic state |
| [#106](items/106/) | EIP-6110 deposit log ABI offset validation: geth blind-extracts, others validate | geth (1-vs-5) | D — synthetic state |
| [#107](items/107/) | geth has no empty-code pre-check for EIP-7002/7251 system calls | geth (1-vs-5) | D — synthetic state |
| [#108](items/108/) | T2.2 pre-Prague-disallow of `requestsHash` header missing in geth/besu (T2.1 closed; unreachable on post-Pectra) | besu, geth (2-vs-4) | D — synthetic state |
| [#121](items/121/) | `withdrawalsRoot` absent from header: ethrex lacks fork-gating check | ethrex (1-vs-5) | D — synthetic state |
| [#122](items/122/) | `parentBeaconBlockRoot` absent from header: besu lacks fork-gating check; silently skips EIP-4788, state diverges on subsequent blocks | besu (1-vs-5) | D — synthetic state |

## Remediated findings

| # | Finding | Split | Mainnet reach |
|---|---|---|---|
| [#15](items/015/) | ethrex BLS12-381 `from_uncompressed` misinterpreted byte[0]=0x40 as the infinity flag, returning the identity point instead of rejecting coords ≥ p (5-vs-1; fixed upstream in ethrex 28f3e58677) | ethrex (1-vs-5) | Active — anyone |
| [#127](items/127/) | ethrex accepted blob versioned hash with 0x02 prefix (5-vs-1; fixed upstream in ethrex 0458d5e67) | ethrex (1-vs-5) | Active — proposer |
| [#163](items/163/) | ethrex `restore_cache_state` did not restore `exists`; reverted-tx touch leaked into the per-tx cache, causing same-block EIP-7702 SetCode to apply spurious 12500 refund (5-vs-1; fixed upstream in ethrex d71b53d68 / v12.0.0-rc.2) | ethrex (1-vs-5) | Active — anyone |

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
