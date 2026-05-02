# EVM Cross-Client Audit — Findings Summary

Six-client audit of the Ethereum execution layer at Prague (Pectra). Clients:
**geth**, **erigon**, **besu**, **nethermind**, **ethrex**, **revm/reth**.

132 items audited. Table below covers the most interesting confirmed divergences
and notable structural findings.

## Reachability key

| Code | Meaning |
|---|---|
| **Active** | Diverges on canonical mainnet blocks with no adversary |
| **D** | Dormant — requires synthetic state, custom chain, or adversarial proposer |

---

## Confirmed divergences

| # | Finding | Split | Permissive client(s) | Trigger | Mainnet reach | Reproducibility |
|---|---|---|---|---|---|---|
| **#45b** | revm/reth `fake_exponential` u128 overflow → wrong BLOBBASEFEE | 5-vs-1 | revm/reth | `excess_blob_gas` ≥ 284,284,039 | **Active** — sustained blob spam | **Live** — Kurtosis devnet fork demonstrated (`item45b/`); EF state test (`blobbasefee_divergence.json`) |
| **#89** | Second overflow regime at ~900M excess_blob_gas → 4-way BLOBBASEFEE split | 4-way | revm wraps; erigon/ethrex error; nethermind MaxValue; geth/besu BigInt | `excess_blob_gas` ≥ ~900M | **Active** — extreme blob spam | **EF state test** (`item89/fixture/test_second_overflow.json`); confirmed live on geth/erigon/revme |
| **#52** | ethrex `!was_empty` guard: pre-existing empty accounts not deleted by EIP-161 | 5-vs-1 | ethrex | Custom genesis / snap-sync malformed leaf | D — synthetic state | **EF state tests** (`item52/empty_account_touch.json`, `empty_account_touch_via_call.json`); state roots confirmed divergent |
| **#62** | revm/reth missing EIP-7610 storage-root collision check in CREATE | 5-vs-1 | revm/reth | Pre-allocated address with `{code=∅, storage≠∅}` | D — custom genesis | **Live** — Kurtosis devnet fork (`item62/kurtosis_demo/`); EF state test (`eip7610_collision_renamed.json`) |
| **#99** | `codeHash=0` EIP-161 predicate: 3-vs-3 split | 3-vs-3 | revm, erigon, besu | Synthetic account with codeHash=0 | D — snap-sync attack / custom genesis | **Code-level** — `predicate_check.rs`, `predicate_check_geth.go`, `evm_run.rs` (`item99/fixture/`); full EVM run confirms divergence |
| **#96** | ethrex skips zero-amount withdrawal; pre-existing empty account not deleted | 5-vs-1 | ethrex | Zero-amount CL withdrawal to pre-existing empty account | D — validators don't issue zero-amount | **EF blockchain test** (`item96/fixture/test_preexisting_empty_account_withdrawal.json`); ethrex `StateRootMismatch` confirmed |
| **#122** | `parentBeaconBlockRoot` missing: besu silently skips EIP-4788 (state impact on subsequent blocks) | 5-vs-1 | besu | Malicious proposer omits field from Cancun+ block | D — adversarial proposer | **EF blockchain test** (`item122/fixture/test_parentBeaconBlockRoot_missing.json`); besu `FAIL` (accepts), others `PASS` |
| **#121** | `withdrawalsRoot` missing: ethrex `(None,None)` arm accepts | 5-vs-1 | ethrex | Malicious proposer omits field from Shanghai+ block | D — adversarial proposer | **EF blockchain test** (`item121/fixture/test_withdrawalsRoot_fork_gating.json`); ethrex `StateRootMismatch` confirmed |
| **#108** | `requestsHash`: geth/besu accept Cancun block with unexpected field | 2-vs-4 | geth, besu | Malicious proposer adds field to pre-Prague block | D — adversarial proposer | **EF blockchain test** (`item108/fixture/test_requestsHash_fork_gating.json`); T2.2 geth/besu `FAIL`, others `PASS` |
| **#127** | ethrex `VALID_BLOB_PREFIXES=[0x01,0x02]` accepts blob hash with 0x02 prefix | 5-vs-1 | ethrex | Type-3 tx with `blob_versioned_hash[0]=0x02` | D — any user crafts tx, needs ethrex proposer | **Patch proposed** (`URGENT_20260502.md`); no runnable EF fixture (ethrex blocktest masks via auto-deploy) |
| **#107** | geth has no empty-code pre-check for EIP-7002/7251 system calls | 1-vs-4 | geth | Synthetic chain without 7002/7251 pre-deployed | D — custom chain | **Code-level** (`item107/fixture/empty_code_check.go`); EF blockchain test exists but erigon blocktest masks via `InitPraguePreDeploys()` |
| **#86** | EIP-4788 halt-on-revert: geth/erigon/ethrex tolerate; besu/reth strict | 3-vs-2 | geth, erigon, ethrex | Reverting 4788 bytecode | D — non-canonical bytecode | **EF blockchain test** (`item86/fixture/test_4788_revert.json`); geth `FAIL`, besu `CRASHES`, revme `PASS` confirmed |
| **#90** | EIP-2935 syscall-revert: erigon/nethermind bypass EVM; geth panics; besu crashes | EVM-bypass vs EVM-call | erigon, nethermind | Reverting 2935 bytecode | D — non-canonical bytecode | **EF blockchain test** (`item90/fixture/test_2935_revert.json`); geth `CRASH` (panic), erigon `FAIL` (accepts), revme `PASS` confirmed |
| **#106** | EIP-6110 deposit log ABI offset validation: geth blind-extracts, others validate | 1-vs-3+ | geth | Custom deposit contract with non-canonical ABI offsets | D — custom chain | **Code-level** (`item106/fixture/erigon_check.go`, `ethrex_check.rs`); geth accepts malformed log, erigon rejects — confirmed |

---

## Cross-cutting observations

**Header-field fork-gating class** (#108, #121, #122): every new-at-fork header
field has at least one permissive client. The permissive set differs per field —
no shared abstraction forces consistency. Only **erigon** and **reth** are strict
on all three audited fields. Pattern:

| Field | Fork | Strict | Permissive |
|---|---|---|---|
| `withdrawalsRoot` | Shanghai | geth, erigon, besu, nethermind, reth | **ethrex** |
| `parentBeaconBlockRoot` | Cancun | geth, erigon, ethrex, reth, nethermind¹ | **besu** |
| `requestsHash` | Prague | erigon, nethermind, ethrex, reth | **geth, besu** |

¹ Nethermind strict via RLP decoder (wrong field count), not consensus validator.

**ethrex EIP-161 class** (#52, #96): ethrex's `!was_empty` guard and
`filter(amount>0)` in withdrawals both prevent EIP-161 from firing on accounts
that other clients touch and delete. Two independent code paths, same root cause.

**geth system-call asymmetry**: `ProcessBeaconBlockRoot` (EIP-4788) uses
`_, _, _ = evm.Call(...)` — silently discards errors. `ProcessParentBlockHash`
(EIP-2935) uses `if err != nil { panic(err) }`. Opposite error semantics in the
same file.

**Systematic pattern**: 7 sigHash variants × 6 clients = zero divergences
(#115–#119, #126, #128). Mature subsystem. Stark contrast to the header-field
fork-gating class where 3 of 4 audited fields show divergences.

---

## Items closed as non-findings (selected)

| # | Claim | Verdict |
|---|---|---|
| #131 | ethrex `FP2_ZERO_MAPPED_TO_G2` constant possibly wrong | **Correct** — byte-for-byte match with geth gnark-crypto |
| #112 | erigon AA type 0x05 active on mainnet | **Non-finding** — gated by `AllowAA=false` by default |
| All sigHash items (#115–#128) | Encoding divergence across typed txs | **No divergence** — all six byte-identical |
| #124 | Cross-fork `excessBlobGas` calc at Cancun→Prague | **No divergence** — all six use current block's fork params |
| #144 | CREATE2 collision bypasses EIP-7702 designator overwrite | **Blocked** — EIP-684 collision check fires uniformly |
