# Item #66 — EXTCODESIZE / EXTCODEHASH / EXTCODECOPY / BALANCE at Prague

**Status:** no-divergence-pending-fuzzing — audited 2026-04-21.

Six-client audit of the four account-introspection opcodes BALANCE (0x31), EXTCODESIZE (0x3B), EXTCODECOPY (0x3C), EXTCODEHASH (0x3F) at Prague. Covers EIP-2929 cold/warm address access, EIP-7702 designator-non-resolution semantics, EIP-1052 empty-account codehash rule, EXTCODECOPY word-copy and memory-expansion gas, and the peephole-optimization surface in nethermind.

SELFBALANCE (0x47) is a fixed-cost `GasLow = 5` self-reference and is trivially uniform; it is included only as a sanity row.

## Surfaces audited

1. **Cold/warm address access (EIP-2929).** If `addr` is not in `accessed_addresses`, charge `COLD_ACCOUNT_ACCESS_COST = 2600` and add it to the access list; otherwise charge `WARM_STORAGE_READ_COST = 100`. Precompile addresses are pre-warmed (implicit membership of the access list from the transaction-intrinsic phase per EIP-2929 §"transaction access list").
2. **Static-base cost.** In pre-Berlin terms the opcodes had fixed costs (`BALANCE = 700`, `EXTCODEHASH = 700`, `EXTCODESIZE = 700`, `EXTCODECOPY = 700 + 3·ceil(len/32)`); Berlin collapses the static part to `0` (paid instead as `2600`/`100` via access). Prague inherits Berlin.
3. **Memory expansion + copy cost (EXTCODECOPY only).** `3 · ceil(len/32)` word-copy cost plus quadratic memory expansion delta based on `dst_offset + len`, both charged on top of access.
4. **EIP-7702 designator non-resolution.** When the target account has a `0xef0100 || target_addr` delegation designator set, the four opcodes MUST NOT resolve to the delegate: EXTCODESIZE returns `23`, EXTCODEHASH returns `keccak256(0xef0100 || target_addr)`, EXTCODECOPY copies the 23 designator bytes. BALANCE returns the designator-account's balance (not the delegate's). This is the behavioural contrast with CALL/CALLCODE/DELEGATECALL/STATICCALL (item #63), which DO follow the designator for a single hop.
5. **Empty-account EXTCODEHASH (EIP-1052).** If the target account is "empty" (no code, nonce == 0, balance == 0) OR non-existent, push `0x00…00` (not `keccak256("")`). Otherwise push `GetCodeHash(addr)` (which equals `keccak256(code)` including 7702 designator bytes).
6. **Empty-account BALANCE/EXTCODESIZE.** Non-existent accounts push `0`. An account that exists with `code_hash = keccak256("")` is not "empty" for EXTCODEHASH purposes iff it has nonzero balance or nonzero nonce — matters for touching/self-destruct edge cases.
7. **EXTCODECOPY with `len == 0`.** No memory read or write, but the address-access cost is still charged; memory expansion is a no-op. All six clients still warm the address.
8. **Journal rollback on OOG.** If gas is insufficient after the access-list addition, the frame halts and the journal snapshot taken at frame entry rolls back both the access-list entry and any `AddAccountRead`/BAL-touch records. Same pattern as item #63.
9. **Peephole optimization (nethermind only).** `EXTCODESIZE ISZERO` and `EXTCODESIZE GT 0` / `EXTCODESIZE EQ 0` are fused into a single `IsContract(address)` check: reads only the code hash, pushes `0` or `1`, and also consumes the second opcode's `VeryLow = 3` gas. Fuzzing surface: for a 7702-delegated account `IsContract` must agree with `len(code) != 0` (where `code` is the 23-byte designator).

## Per-client gas composition

All six clients land on the same total at Prague: `100 warm / 2600 cold` for BALANCE/EXTCODESIZE/EXTCODEHASH, and `100 warm / 2600 cold + 3·ceil(len/32) + memory_expansion` for EXTCODECOPY.

| Client | Static (constant) | Warm adder | Cold adder | Where composed |
| --- | --- | --- | --- | --- |
| go-ethereum | `WarmStorageReadCostEIP2929 = 100` (constantGas) | `0` | `ColdAccountAccessCostEIP2929 − WarmStorageReadCostEIP2929 = 2500` (dynamicGas) | `core/vm/eips.go:131-140`, `operations_acl.go:144-154` |
| erigon | `params.WarmStorageReadCostEIP2929 = 100` | `0` | `2500` | `execution/vm/eips.go` (identical shape) |
| besu | `getExtCodeSizeOperationGasCost = 0` / `extCodeHashOperationGasCost = 0` / `getBalanceOperationGasCost = 0` / `extCodeCopyOperationGasCost = 3·ceil(len/32)` | `100` | `2600` | `BerlinGasCalculator.java:111-178`, ops `ExtCodeSizeOperation.java:46-51`, `ExtCodeHashOperation.java:46-51`, `ExtCodeCopyOperation.java:51-61`, `BalanceOperation.java:47-52` |
| nethermind | `spec.GasCosts.ExtCodeCost = 0` / `ExtCodeHashCost = 0` / `BalanceCost = 0` (hotCold spec) | `WarmStateRead = 100` | `ColdAccountAccess = 2600` | `Nethermind.Core/Specs/SpecGasCosts.cs:65-85`, `Nethermind.Evm/GasPolicy/EthereumGasPolicy.cs:132-158` |
| revm | `0` static; `warm_cold_cost`/`warm_cold_cost_with_delegation` returns the full `100`/`2600` | (included) | (included) | `crates/interpreter/src/instructions/host.rs:18-158`, `crates/context/interface/src/cfg/gas_params.rs` (`account_access_gas`) |
| ethrex/LEVM | `DEFAULT_STATIC = 0` | `DEFAULT_WARM_DYNAMIC = 100` | `DEFAULT_COLD_DYNAMIC = 2600` | `crates/vm/levm/src/gas_cost.rs:99-129,635-685` |

## 7702 non-resolution — source pointers

| Client | Returns raw designator? | Evidence |
| --- | --- | --- |
| go-ethereum | yes | `core/vm/instructions.go:258-262` (`StateDB.GetBalance`), `:341-345` (`GetCodeSize`), `:368-386` (`GetCode`), `:414-423` (`GetCodeHash`). No `Resolve*` variant exists for these opcodes. |
| erigon | yes | `execution/vm/instructions.go:384-395, 545-556, 579-600, 640-665`. Uses `GetBalance`/`GetCodeSize`/`GetCode`/`GetCodeHash`, NOT `ResolveCode`/`ResolveCodeHash` (compare `intra_block_state.go:787-813`). |
| besu | yes | `Account.getCode()` returns the designator bytes as stored; `CodeDelegationService.processCodeDelegation` (`worldstate/CodeDelegationService.java:40-50`) writes `0xef0100 || addr` directly as the account's code. EXTCODE* operations call `account.getCode()`/`account.getCodeHash()` with no unwrapping. |
| nethermind | yes (explicit) | `Nethermind.Evm/Instructions/EvmInstructions.CodeCopy.cs:218-222, :345-348` — both EXTCODESIZE and EXTCODECOPY call `CodeInfoRepository.GetCachedCodeInfo(address, followDelegation: false, spec, out _)`. EXTCODEHASH uses `state.GetCodeHash(address)` directly (`EvmInstructions.Environment.cs:645`). |
| revm | yes | `crates/interpreter/src/instructions/host.rs:61-73` EXTCODESIZE reads `account.code.as_ref().unwrap().len()`; `:140-142` EXTCODECOPY calls `account.code.as_ref().unwrap().original_bytes()`. For `Bytecode::Eip7702` variant, `original_bytes()`/`len()` return the 23-byte designator (`crates/bytecode/src/bytecode/mod.rs:300-328`), because `new_eip7702` constructs the bytecode with `original_len = 23`. |
| ethrex/LEVM | yes | `crates/vm/levm/src/opcode_handlers/environment.rs:287-309` (EXTCODESIZE → `get_code_length`), `:311-361` (EXTCODECOPY → `get_account_code(addr).bytecode`), `:363-396` (EXTCODEHASH → `account.info.code_hash`), `:52-75` (BALANCE → `account.info.balance`). None call the delegation resolver used by CALL in `vm.rs`. |

## Empty-account / non-existent semantics

| Opcode | Non-existent | Empty (code/nonce/balance all zero) | Expected value |
| --- | --- | --- | --- |
| BALANCE | push 0 | push 0 | 0 |
| EXTCODESIZE | push 0 | push 0 | 0 |
| EXTCODEHASH | push 0 | push 0 (per EIP-1052) | 0 |
| EXTCODECOPY | copy zeroes | copy zeroes | zero-padded region |

Per-client empty-check mechanism:

- **geth** (`instructions.go:414-423`): `if StateDB.Empty(addr) { slot.Clear() } else { slot.SetBytes(GetCodeHash(addr).Bytes()) }`.
- **erigon** (`instructions.go:649-663`): identical shape.
- **besu** (`ExtCodeHashOperation.java:66-70`): `account == null || account.isEmpty()` → `Bytes.EMPTY`.
- **nethermind** (`EvmInstructions.Environment.cs:638-647`): `IsDeadAccount(address)` → PushZero.
- **revm** (`host.rs:97-103`): `account.is_empty()` → `B256::ZERO`.
- **ethrex** (`environment.rs:374-392`): `account.is_empty()` → `push_zero`.

EIP-161 defines empty = `(nonce == 0 ∧ balance == 0 ∧ code_hash == keccak256(""))`. All six implementations agree; divergence would require one of them to treat a non-existent-but-accessed account differently from an empty-existing account.

## Ordering

| Step | geth | erigon | besu | nethermind | revm | ethrex |
| --- | --- | --- | --- | --- | --- | --- |
| a. pop address | via `slot.Bytes20()` peek | `peekAddress()` | `popStackItem` | `PopAddress` | `popn_top!` | `stack.pop1` |
| b. precompile check | — (precompiles pre-warmed in tx intrinsic) | — | explicit: `warmUpAddress \|\| isPrecompile` | inside `ConsumeAccountAccessGas` | inside `warm_cold_cost` | `substate.add_accessed_address` |
| c. access-list add | `AddAddressToAccessList` before gas check | same | `warmUpAddress` before gas check | `accessTracker.WarmUp` then charge | access-list inside load | before gas charge |
| d. gas charge (constant + dynamic) | static 100, dynamic 0/2500 | same | `cost = 0 + (100\|2600)` | `Consume(0)` + `ConsumeAccountAccessGas` | single combined charge | `increase_consumed_gas` |
| e. gas-available check | `gasRemaining >= gasCost` in interpreter | same | `frame.getRemainingGas() < cost` | `UpdateGas` returns bool | `gas!` macro | inside `increase_consumed_gas` |
| f. state read | `StateDB.GetBalance/GetCodeSize/GetCode/GetCodeHash` | `IntraBlockState.*` | `account.getBalance/.getCode/.getCodeHash` | `WorldState.GetBalance` / `CodeInfoRepository.GetCachedCodeInfo(…, followDelegation: false)` / `WorldState.GetCodeHash` | `account.balance/.code/.code_hash` | `db.get_account(…).info` / `db.get_account_code(…)` / `db.get_code_length(…)` |
| g. push / write memory | `slot.Set(…)` / `Memory.Set` | same | `frame.pushStackItem` / `frame.writeMemory` | `stack.Push*` / `vm.VmState.Memory.TrySave` | `*top = …` / `memory.set_data` | `stack.push` / `memory.store_data` |

Observational equivalence of (c/d) orderings: the access-list entry is added inside the frame's journal snapshot, so an OOG at step (e) rolls back the warm-up, leaving the substate unchanged across all six clients. This is the same argument as item #63.

## EIP-7928 BAL (dormant surface — erigon only)

Erigon's four handlers call `evm.IntraBlockState().MarkAddressAccess(addr, false)` (`instructions.go:389, 549, 587, 647`). This builds a Block Access List per EIP-7928. Prague does not activate EIP-7928 on mainnet (planned for a later fork), so the BAL is produced but not consensus-checked; no other client emits it.

D-class reachability: if an RPC consumer or parallel-execution validator on erigon starts enforcing BAL inclusion, a missing address touch (e.g., in a short-circuited path) would diverge. For Prague execution itself, this is inert.

## ethrex BAL recorder (parallel concern)

ethrex BALANCE/EXTCODESIZE/EXTCODECOPY/EXTCODEHASH call `vm.db.bal_recorder.as_mut()?.record_touched_address(address)` (`environment.rs:67-69, 301-303, 329-331, 379-381`). Like erigon's `MarkAddressAccess`, this is off-path for Prague consensus but records the same touches. Divergence from erigon is possible in edge cases: ethrex's recorder fires AFTER the gas check, whereas erigon's marker fires BEFORE. For successful executions equivalent; for OOG executions ethrex would NOT record the touch while erigon would — irrelevant to Prague but a consistency note for a later BAL activation.

## Notable observations

- **Besu EXTCODECOPY lacks the underflow try-catch** that the other three besu operations have (`ExtCodeCopyOperation.java:64-84` vs. `ExtCodeSizeOperation.java:54-74`). Stack underflow with 4 required items likely throws a different exception path and may report a different `ExceptionalHaltReason`. Does not affect state-transition semantics (the frame halts either way), but a fuzzer that hand-crafts a call with <4 stack items could elicit a different halt reason string.
- **Nethermind peephole.** The `EXTCODESIZE ISZERO/GT/EQ` fusion (`EvmInstructions.CodeCopy.cs:293-342`) is only applied when `!TTracingInst.IsActive`. Semantics: pushes `IsContract(address) != GT_inversion`. Fuzzing vector: confirm `IsContract` agrees with `len(getCodeRaw(address)) != 0`, including the 23-byte 7702 designator case (delegated account ⇒ `IsContract = true`).
- **EXTCODEHASH for precompiles.** Mainnet precompiles (0x01–0x09 at Prague) were all transferred 1 wei historically; they are not empty, so EXTCODEHASH pushes `keccak256("")` (`GetCodeHash` of a no-code account). If a chain bypasses that 1-wei seeding (test-net / dev-mode), EXTCODEHASH would push `0` instead. Not a Prague mainnet divergence; flagged because items #31–#33 found private-chain forks here.
- **revm `original_bytes()` semantics for 7702.** Confirmed: `new_eip7702(address)` sets `original_len = 23` and stores the `0xef0100 || target_addr` bytes at offset 0 of `bytecode`. Therefore EXTCODESIZE = 23, EXTCODECOPY copies `ef0100<20 byte addr>` (not the delegate's code), EXTCODEHASH returns the stored `code_hash` which is `keccak256(designator_bytes)`.

## Differential fuzzing vectors

1. **F1 — cold BALANCE.** `BALANCE(random)` with address not in access list. Expected: 2600 gas, push `state.balance(addr)` (0 if non-existent).
2. **F2 — warm BALANCE.** BALANCE of the currently executing address (pre-warmed): 100 gas.
3. **F3 — BALANCE of precompile.** `BALANCE(0x01)` at start of transaction: 100 gas (pre-warmed by EIP-2929 §"precompiles are always warm").
4. **F4 — cold EXTCODESIZE empty account.** Expect 2600 gas, push 0.
5. **F5 — warm EXTCODESIZE with 23-byte 7702 designator.** Set delegation via type-4 auth to `target`, then EXTCODESIZE the designator-account. Expect 100 gas, push 23 — NOT the size of `target`'s code.
6. **F6 — EXTCODEHASH of empty account.** Expect push 0, NOT `keccak256("")`.
7. **F7 — EXTCODEHASH of precompile.** On mainnet-seeded chain: push `keccak256("")`. On bare dev-net: push 0.
8. **F8 — EXTCODEHASH of 7702-delegated account.** Expect `keccak256(0xef0100 || target_addr)`, NOT `keccak256(code_of_target)`.
9. **F9 — EXTCODECOPY zero length.** `EXTCODECOPY(addr, 0, 0, 0)` with cold `addr`: 2600 gas, no memory expansion, but `addr` becomes warm and appears in BAL.
10. **F10 — EXTCODECOPY exceeding code length.** Copy `(len > 23)` bytes from a 7702-delegated account starting at offset 0: first 23 bytes = designator, remaining = zero-pad. Assert no resolution to delegate's code.
11. **F11 — EXTCODECOPY with large memory expansion.** `dst_offset = 1<<20, len = 0x20`: verify quadratic expansion cost is identical across clients.
12. **F12 — same-address warm/cold sequencing.** `EXTCODESIZE(addr); EXTCODEHASH(addr)`: first is cold (2600), second is warm (100). Swap order: still 2600 + 100.
13. **F13 — OOG between warm-up and state read.** Craft a frame with gas exactly = `cold_access_cost - 1`: frame OOGs, access-list entry must roll back (parent frame sees `addr` as still cold).
14. **F14 — EXTCODESIZE of self-destructed-this-tx account.** If `addr` was `SELFDESTRUCT`ed in the same tx (Cancun+/Prague semantics per EIP-6780: only deletes if created in same tx), EXTCODESIZE after the SELFDESTRUCT must reflect the not-actually-deleted state for pre-existing accounts.
15. **F15 — BALANCE of self after `SELFDESTRUCT`.** Similar EIP-6780 edge case: if the currently executing contract's `SELFDESTRUCT(beneficiary)` has already run but the frame keeps executing, BALANCE(self) should be 0.
16. **F16 — Nethermind peephole boundary.** `EXTCODESIZE PC PC ISZERO` (non-trivial code between): peephole must NOT fuse. Check gas metering matches non-fused path.
17. **F17 — Nethermind peephole with 7702-delegated address.** Fuse triggers on `EXTCODESIZE(delegated) ISZERO`: expected push 0 (since code is 23 bytes, non-empty). `IsContract` must return true for delegated accounts.
18. **F18 — EXTCODEHASH of precompile-shadowed address on private chain.** If address `0x01` has code deployed on a custom chain, EXTCODEHASH must return the hash of THAT code, and the precompile's pre-warming must still apply (100 gas).
19. **F19 — EXTCODECOPY with overflow offsets.** `src_offset = 2^64 − 1, len = 1`: all six must produce a one-byte zero read at memory `dst_offset`. Verify no client saturates to a different value.
20. **F20 — EXTCODECOPY into non-contiguous memory region.** `EXTCODECOPY(addr, 0xff00, 0, 0x200)`: expansion cost + word-copy cost combine identically.
21. **F21 — BALANCE during static call.** BALANCE is read-only; must succeed inside STATICCALL with the same gas schedule.
22. **F22 — access-list interaction with tx-level access list.** Tx includes `{addr: [], storageKeys: []}` in the access list: first BALANCE(addr) should be warm (100), confirming intrinsic gas was charged correctly in item #64.
23. **F23 — dead account after REVERT.** Create/fund an account via internal call, REVERT: EXTCODEHASH on that address should return 0 (account never existed post-revert).

## Prior items overlap

- Item #15–#17: BASEFEE, CHAINID, GAS — fixed-cost non-state opcodes, no overlap beyond structure.
- Item #23: transient storage (TSTORE/TLOAD) — same access-list machinery but storage-keyed, not address-keyed.
- Item #63: CALL-family ordering with delegation resolution — the CONTRAST item for EIP-7702 semantics.
- Item #64: transaction pre-execution, intrinsic gas and access-list pre-warming — sets the initial warm set consumed by F22.
- Item #65: SSTORE/SLOAD gas schedule — same `COLD_SLOAD = 2100` / `WARM = 100` numerics, but storage-keyed.

## Conclusion

No consensus-level divergence detected between the six clients on BALANCE / EXTCODESIZE / EXTCODEHASH / EXTCODECOPY at Prague. All six land on identical totals (100 warm / 2600 cold, plus 3·ceil(len/32) + memory expansion for EXTCODECOPY), uniformly refuse to resolve EIP-7702 delegation, and uniformly apply the EIP-1052 empty-account rule. Status: `no-divergence-pending-fuzzing`. Fuzzing priorities: F5, F8, F10, F14, F17, F23.
