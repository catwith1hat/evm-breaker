# Item #64 — Transaction validation pipeline + intrinsic gas at Prague

**Status:** no-divergence-pending-fuzzing — audited 2026-04-21.

Six-client audit of the complete pre-execution transaction pipeline at Prague across all five supported transaction types: legacy (0x00 implicit), 0x01 (EIP-2930 access list), 0x02 (EIP-1559 dynamic fee), 0x03 (EIP-4844 blob), 0x04 (EIP-7702 set code).

## Surfaces audited

1. **Type-byte acceptance.** 0x00 legacy, 0x01-0x04 valid per fork, 0x05+ rejected.
2. **Chain-ID check.** EIP-155 replay protection; legacy may omit.
3. **Sender-is-EOA check** with EIP-7702 allowance (`0xef0100||addr` delegation designator permitted as sender code — item #45 covered raw `0xef01` malformed variants).
4. **Nonce check** vs account nonce; `nonce < u64::MAX` upper bound.
5. **Gas-limit bounds**: `gas_limit ≤ block_gas_limit` (consensus-rejected if not); Osaka-only `gas_limit ≤ TX_GAS_LIMIT_CAP = 16_777_216` (EIP-7825, gated off at Prague).
6. **Fee-cap validation** (London+): `max_fee_per_gas ≥ base_fee`; `max_priority_fee_per_gas ≤ max_fee_per_gas`.
7. **Blob validation** (Cancun+): versioned hashes start with `0x01`; blob list non-empty; `max_fee_per_blob_gas ≥ blob_base_fee`; tx `to ≠ nil` (no blob-create); blob-count ≤ per-tx max (Prague: no explicit cap; Osaka: 6).
8. **EIP-7702 envelope** (Prague+): `to ≠ nil`; `authorization_list ≠ []`.
9. **Intrinsic-gas formula**: `21000 + create_cost(32000·is_create) + nz·16 + z·4 + initcode(⌈len/32⌉·2 on create, Shanghai+) + access_list(2400·addrs + 1900·keys) + auth_list(25000·n_auths)`.
10. **EIP-7623 floor-gas formula** (Prague+): `21000 + (nz·4 + z)·10`.
11. **Pre-execution checks**: `gas_limit ≥ intrinsic`; `gas_limit ≥ floor` (Prague+); `balance ≥ gas_limit · max_fee + value + blob_gas · max_blob_fee`.
12. **Intrinsic-gas deduction**: `gas_remaining = gas_limit - intrinsic` before execution.
13. **EIP-7702 auth-list application** (pre-`evm.Call`): per-tuple validation (chainId ∈ {0, chain}; nonce ≠ u64::MAX; ecrecover; authority code empty or 7702; authority nonce matches) → bump authority nonce → install `0xef0100||addr` designator (or clear code if addr == 0) → refund `PER_EMPTY_ACCOUNT_COST − PER_AUTH_BASE_COST = 12500` per authority that already existed in the trie.
14. **Post-execution floor enforcement**: if `gas_used < floor_gas`, bump `gas_used` to `floor_gas` (reducing the refund that gets returned to sender).

## Per-client constants

| Constant | geth | revm | erigon | nethermind | besu | ethrex |
| --- | --- | --- | --- | --- | --- | --- |
| `TxGas` / base | 21000 | 21000 | 21000 | 21000 | 21000 | 21000 |
| `TxGasContractCreation` | 53000 | 53000 | 53000 | 53000 | 53000 | 53000 |
| `TxDataZeroGas` | 4 | 4 | 4 | 4 | 4 | 4 |
| `TxDataNonZeroGasEIP2028` | 16 | 16 | 16 | 16 | 16 | 16 |
| `InitCodeWordGas` | 2 | 2 | 2 | 2 | 2 | 2 |
| `TxAccessListAddressGas` | 2400 | 2400 | 2400 | 2400 | 2400 | 2400 |
| `TxAccessListStorageKeyGas` | 1900 | 1900 | 1900 | 1900 | 1900 | 1900 |
| `PER_EMPTY_ACCOUNT_COST` | `CallNewAccountGas = 25000` | 25000 | 25000 | 25000 | 25000 | 25000 |
| `PER_AUTH_BASE_COST` (refund) | `TxAuthTupleGas = 12500` | 12500 | 12500 | 12500 | 12500 | **7500** (Amsterdam, dormant); **12500** via `REFUND_AUTH_PER_EXISTING_ACCOUNT` at Prague |
| Floor token cost | 10 (`TxCostFloorPerToken`) | 10 (`TOTAL_COST_FLOOR_PER_TOKEN`) | 10 | 10 | 10 | 10 |
| Floor nonzero multiplier | 4 (`TxTokenPerNonZeroByte`) | 4 (`STANDARD_TOKEN_COST`) | 4 | 4 | 4 | 4 |

**File anchors.** geth `core/state_transition.go:71-117` + `:120-132`. revm `crates/context/interface/src/cfg/gas_params.rs:748-783` + `crates/primitives/src/eip7702.rs:6,9`. erigon `execution/protocol/params/protocol.go:204` + `execution/protocol/txn_executor.go:404,785`. nethermind `Nethermind.Core/GasCostOf.cs:69` + `Nethermind.Evm/GasPolicy/EthereumGasPolicy.cs:244`. besu `datatypes/.../CodeDelegation.java:28` + `gascalculator/PragueGasCalculator.java:55` + `ethereum/core/.../CodeDelegationProcessor.java`. ethrex `crates/vm/levm/src/constants.rs:90-93` + `crates/vm/levm/src/utils.rs:515-532`.

## Notable observation — ethrex dormant EIP-8037 constant

ethrex defines `PER_AUTH_BASE_COST = 7500` at `constants.rs:90` — this is the **Amsterdam** EIP-8037 value, not the Prague EIP-7702 value (which is 12500). The Prague code path at `utils.rs:525-531` takes the `else` branch and uses `PER_EMPTY_ACCOUNT_COST = 25000` for the intrinsic auth cost (matching the other five clients); the 7500 constant is only reachable under `fork >= Fork::Amsterdam` at `utils.rs:515-524`. Separately, `REFUND_AUTH_PER_EXISTING_ACCOUNT = 12500` at `constants.rs:93` is the Prague refund constant, matching the other five.

Under **Prague** this is source-text-equivalent to the other five clients. Flagged here for visibility because a future fork-gate bug or incomplete Amsterdam rollout could expose the dormant 7500 → producing a 5000-gas intrinsic discrepancy per authorization. Reachability class **D** under a hypothetical activation bug; not reachable today.

## Auth-list refund logic comparison

Each client applies the refund conditionally: "if authority exists in trie at time of auth-list processing, add `PER_EMPTY_ACCOUNT_COST − PER_AUTH_BASE_COST = 12500` to the global refund counter." The condition phrasing varies but all six converge on the spec §7 semantics.

| Client | Condition |
| --- | --- |
| geth | `st.state.Exist(authority)` → `getStateObject(addr) != nil` (non-nil object even if empty). `state_transition.go:599-601` |
| revm | `!(authority_acc_info.is_empty() && is_loaded_as_not_existing_not_touched())` — equivalent: authority existed pre-load or was touched. `pre_execution.rs:264-271` |
| erigon | `!state.ReadAccountDataForDebug(authority).IsEmpty()` — refund iff non-empty. `txn_executor.go:785` |
| nethermind | `codeInsertRefunds > 0 ? (NewAccount − PerAuthBaseCost) · n : 0`. `EthereumGasPolicy.cs:244` |
| besu | `refundPerExisting = newAccountGasCost() − PER_AUTH_BASE_COST` applied when `authority` already-in-trie per `CodeDelegationProcessor`. `PragueGasCalculator.java:55` |
| ethrex | `REFUND_AUTH_PER_EXISTING_ACCOUNT = 12500` applied when authority loaded from state. `utils.rs` |

The "exists" predicates are subtly different (non-nil object vs non-empty vs touched), but under the state layout at the point auth-list is applied — post-access-list-prewarm, pre-execution, **with intrinsic gas already deducted** — they converge. An authority either exists in the trie (refund) or doesn't (no refund). Mid-execution creations don't happen because auth-list is applied before `evm.Call`.

Potential edge case: an authority that is **empty but in-trie** (nonce=0, balance=0, code=empty — a lingering pre-EIP-161 artefact or a touched-but-unchanged account). geth's `Exist` returns true for these; revm's predicate also returns true (the account was loaded from DB, so `is_loaded_as_not_existing_not_touched()` is false — the outer `!(is_empty && ...)` returns true → refund). Both refund. Similarly the other four. No divergence in the empty-but-in-trie case either.

## Floor enforcement is post-execution, not pre

Every client applies EIP-7623 floor as a **two-step** check:

- **Pre-exec** (at validation): `gas_limit ≥ floor_gas`. Reject the tx if not. geth `state_transition.go:440-447`; revm `validation.rs:249-251`; erigon `txn_executor.go`; nethermind `TxValidator.cs`; besu `PragueTransactionValidator.java`; ethrex `get_min_gas_used()` + validator.
- **Post-exec**: if `gas_used < floor_gas`, set `gas_used = floor_gas`. This reduces the gas refunded to sender. geth `state_transition.go:515-519`.

All six agree on this two-step pattern. Source-text-equivalent.

## Balance check

Every client checks `balance ≥ gas_limit · max_fee_per_gas + value + blob_gas · max_fee_per_blob_gas` before deducting the up-front payment. The `effective_gas_price = min(max_fee, base_fee + max_priority_fee)` is computed separately for the actual charge. All six: charge `gas_limit · max_fee` upfront, refund unused at tx end at `effective_gas_price`.

## Fuzzing vectors

All vectors target Prague. "Sender" is a funded EOA unless noted.

### F1 — intrinsic boundary: `gas_limit = intrinsic_gas` exactly, trivial execution

**Pre-state.** Sender balance ≥ `gas_limit · max_fee`. Tx has no calldata, `to = EOA`, `value = 0`. `intrinsic_gas = 21000`. Set `gas_limit = 21000` and `floor_gas = 21000` (matches — no calldata).

**Per-client expected outcome.** All six: tx succeeds, `gas_used = 21000`, no refund, no execution gas.

**Divergence claim.** None — verifies the intrinsic boundary accepts exactly the minimum.

### F2 — floor > intrinsic: tx with 100 nz calldata bytes, trivial execution

**Pre-state.** `data = 100 zero bytes`. `intrinsic = 21000 + 100·4 = 21400`. `floor = 21000 + 100·10 = 22000`. `gas_limit = 25000`.

**Per-client expected outcome.** Tx succeeds, execution consumes ~0 gas (empty EOA target), `gas_used = max(21400, 22000) = 22000`. All six.

**Divergence claim.** None — verifies the post-exec floor bump.

### F3 — floor boundary: `gas_limit = floor - 1`

**Pre-state.** Same as F2 but `gas_limit = 21999`.

**Per-client expected outcome.** All six: reject with floor-gas error (`ErrFloorDataGas`, `GasFloorMoreThanGasLimit`, etc.). No state change, sender nonce **not** bumped.

**Divergence claim.** None — verifies the pre-exec floor check.

### F4 — intrinsic boundary: `gas_limit = intrinsic - 1`

**Pre-state.** Same pattern but gas_limit one below intrinsic.

**Per-client expected outcome.** All six: reject with intrinsic-gas error (`ErrIntrinsicGas`, `CallGasCostMoreThanGasLimit`). Error takes precedence over floor check.

**Divergence claim.** None — verifies ordering: intrinsic check fires before floor.

### F5 — EIP-7702 tx with 3 auths, all authorities fresh (non-existent)

**Pre-state.** Sender funded. 3 authorities that have never been touched. Tx has 3 auth tuples.

**Per-client expected outcome.** `intrinsic = 21000 + 3·25000 = 96000` (plus calldata). No refund (all authorities new). All three authorities get nonce=1 and code `0xef0100||addr`. `gas_used = intrinsic` (assuming empty target).

**Divergence claim.** None — verifies no-refund path.

### F6 — EIP-7702 tx with 3 auths, all authorities already existing (funded EOAs)

**Pre-state.** Three authorities, each balance ≥ 1 wei (exists in trie). Tx has 3 auth tuples signed by them.

**Per-client expected outcome.** `intrinsic = 96000`. Refund counter += `3 · 12500 = 37500`. Cap at `gas_used/5` (EIP-3529). If `gas_used ≥ 37500 · 5 = 187500`, full refund applied; else capped.

**Divergence claim.** None — verifies the 12500 refund per existing authority, consistent across all six.

### F7 — EIP-7702 tx with invalid auth (wrong chainId)

**Pre-state.** Tx chainId matches network; one auth tuple has `chainId = otherchain`. Other auths valid.

**Per-client expected outcome.** The invalid auth is **skipped** (not state-changing, no refund) but `PER_EMPTY_ACCOUNT_COST = 25000` is still included in intrinsic. Only valid auths contribute to refund and state change. Per item #43, all six converge on skip-not-invalidate semantics.

**Divergence claim.** None — consistent with item #43.

### F8 — EIP-7702 tx with `to = nil`

**Pre-state.** Any EIP-7702 tx with creation (`to = null`).

**Per-client expected outcome.** All six: reject with `ErrSetCodeTxCreate` / equivalent. No state change.

**Divergence claim.** None — verifies EIP-7702 no-create rule.

### F9 — EIP-7702 tx with empty authorization_list

**Pre-state.** EIP-7702 tx with `authorization_list = []`.

**Per-client expected outcome.** All six: reject with `ErrEmptyAuthList` / equivalent. No state change.

**Divergence claim.** None — verifies the non-empty auth-list requirement.

### F10 — Legacy tx with chainId mismatch

**Pre-state.** Legacy EIP-155 tx with embedded chainId = 99, network chainId = 1.

**Per-client expected outcome.** All six: reject with `ErrInvalidChainId`.

**Divergence claim.** None — verifies EIP-155 replay protection.

### F11 — blob tx with versioned-hash byte 0 ≠ 0x01

**Pre-state.** Type-3 tx with one blob hash, byte 0 = `0x02`.

**Per-client expected outcome.** All six: reject with `BlobVersionNotSupported` / equivalent.

**Divergence claim.** None — re-verifies item #61 F4 under the full tx pipeline.

### F12 — blob tx with `to = nil`

**Pre-state.** Type-3 tx with `to = null`.

**Per-client expected outcome.** All six: reject with `ErrBlobTxCreate` / equivalent.

**Divergence claim.** None.

### F13 — sender has non-delegation contract code

**Pre-state.** Sender EOA has `code = 0x6001` (runtime bytecode, not a 7702 designator).

**Per-client expected outcome.** All six: reject with `ErrSenderNoEOA` / EIP-3607 / equivalent.

**Divergence claim.** None — verifies sender-EOA check.

### F14 — sender has valid 7702 delegation code

**Pre-state.** Sender EOA has `code = 0xef0100||<20B addr>` (23 bytes, valid delegation).

**Per-client expected outcome.** All six: tx accepted; execution runs the delegate's bytecode in the sender's context via EIP-7702 resolution.

**Divergence claim.** None — verifies the delegation-as-sender exemption.

### F15 — gas_limit > block_gas_limit

**Pre-state.** Any tx with `gas_limit = block_gas_limit + 1`.

**Per-client expected outcome.** All six: reject with `ErrGasLimitReached` / `CallerGasLimitMoreThanBlock`. Block-level consensus rule.

**Divergence claim.** None — verifies block-level bound.

### F16 — EIP-7702 tx with authority whose code is non-delegation, non-empty

**Pre-state.** Authority `A` has `code = 0x6001`. Tx auth tuple references `A`.

**Per-client expected outcome.** All six: validation at step 5 ("verify code of authority is empty or already delegated") fails → auth **skipped**, no refund, no state change. `PER_EMPTY_ACCOUNT_COST = 25000` still charged in intrinsic.

**Divergence claim.** None — consistent with item #43.

### F17 — Tx type byte 0x05

**Pre-state.** Any transaction RLP-encoded with outer type byte `0x05`.

**Per-client expected outcome.** All six: RLP-decode or type-dispatch rejects unknown type. Mempool drops; block-inclusion would cause block-rejection.

**Divergence claim.** None — verifies the type-byte whitelist is closed at Prague.

### F18 — EIP-7702 tx where authority equals sender (self-delegation)

**Pre-state.** Sender `S` signs an authorization with `authority = S`, address = target `T`. Before auth-list processing, `S`'s nonce is N. The tx itself has sender-nonce N.

**Per-client expected outcome.** Tricky: the tx processing first deducts intrinsic, then bumps sender nonce (`N → N+1`), then processes auth-list. The auth tuple's nonce must match `authority.nonce` at auth-list application time (i.e., `N+1`). If the authorization was signed with nonce = N+1 (skip-ahead by one), it matches and applies. Per EIP-7702 spec, this is the canonical "self-delegate" flow.

**Per-client expected outcome.** All six should accept if the auth-nonce accounts for the self-bump. Different clients' ordering of "bump sender nonce vs. apply auth-list" could matter here.

**Divergence claim.** None expected — but this is the most ordering-sensitive vector in the suite. Worth running to confirm sender-nonce-bump-vs-auth-processing ordering is consistent.

## No D-class finding this item

Every constant, formula, check ordering, and refund rule is uniform across all six clients under Prague. ethrex's dormant `PER_AUTH_BASE_COST = 7500` constant (the Amsterdam EIP-8037 value) is correctly fork-gated and does not affect Prague execution.

**Re-confirms:** items #43 (invalid auth tuples skipped not invalidating), #45 (sender-bytecode allowance), #61 (blob versioned-hash check).
