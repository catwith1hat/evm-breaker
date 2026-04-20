---
item: 57
title: EIP-7702 EXTCODESIZE / EXTCODECOPY / EXTCODEHASH on delegated accounts
status: no-divergence-pending-fuzzing
date_audited: 2026-04-20
clients: [go-ethereum, besu, reth, ethrex, nethermind, erigon]
---

# 57. EIP-7702 EXTCODESIZE / EXTCODECOPY / EXTCODEHASH on delegated accounts

**Status: Closed (2026-04-20) — all six clients return the 23-byte designator verbatim. Four follow-up candidates recorded.**

Spec (EIP-7702 final, Prague-activated): when an authorization is applied to an authority address, the authority's code is set to the 23-byte delegation designator `0xef 0x01 0x00 || <20-byte target>` (or cleared to empty bytes if target is `0x0`). The account's `codeHash` is set to `keccak256(designator)` (or `KECCAK_EMPTY` when cleared). EXT* opcodes (EXTCODESIZE / EXTCODECOPY / EXTCODEHASH) operate on this raw stored designator without resolving the delegation:
- EXTCODESIZE returns `23`
- EXTCODECOPY copies bytes of the 23-byte designator
- EXTCODEHASH returns `keccak256(0xef 0x01 0x00 || target)`

Delegation resolution happens only for CALL/CALLCODE/DELEGATECALL/STATICCALL targets (which load and execute the pointed-to code) and for the currently-executing frame's CODESIZE/CODECOPY/CODEHASH (which operate on the resolved executing code, not the designator). The EXT* opcodes are deliberately not resolved — this is a consensus choice to keep code observation semantics uniform with the stored state.

#### Per-client audit (source-reviewed 2026-04-20)

| Client | EXTCODESIZE path | EXTCODEHASH path | EXTCODECOPY path | Delegation-setter code/hash write | Zero-address clear path |
|---|---|---|---|---|---|
| go-ethereum | `core/vm/instructions.go:341-345` `StateDB.GetCodeSize(addr)` → length of raw stored code. For delegated: returns `23`. | `core/vm/instructions.go:414-423`: if `StateDB.Empty(addr)` → 0, else `GetCodeHash(addr)`. For delegated with nonce≥1: returns `keccak256(designator)` (not KECCAK_EMPTY). | `core/vm/instructions.go:368-386` `StateDB.GetCode(addr)` → raw designator bytes. Beyond `len=23`, `getData` zero-pads. | `core/state_transition.go:612` `state.SetCode(authority, types.AddressToDelegation(auth.Address))` → 23-byte designator. `statedb.go:445` `stateObject.SetCode(crypto.Keccak256Hash(code), code)` → hash = keccak256(23 bytes). | `state_transition.go:607` `state.SetCode(authority, nil)` → empty code, hash = KECCAK_EMPTY. No designator stored. |
| erigon | `execution/vm/instructions.go:545-556` `IntraBlockState.GetCodeSize(addr)` — same semantics as geth. Also calls `MarkAddressAccess(addr, false)` for EIP-7928 BAL (not Prague-observable). | `execution/vm/instructions.go:640-665`: if `Empty(addr)` → 0, else `GetCodeHash(addr)`. Returns `accounts.CodeHash` of stored bytes. | `execution/vm/instructions.go:579-601` `GetCode(addr)` → raw designator bytes. `SetFromData` zero-pads beyond length. | `execution/protocol/txn_executor.go:803-807` `state.SetCode(authority, types.AddressToDelegation(accounts.InternAddress(auth.Address)))` — same 23-byte designator as geth. | `txn_executor.go:799-802` `state.SetCode(authority, nil)` → empty code (matches geth). |
| besu | `evm/.../ExtCodeSizeOperation.java:65` `account.getCode().size()` → 23 for delegated. `AbstractOperation.java:100-104` uses `worldUpdater.get(address)` — no delegation follow-through. | `evm/.../ExtCodeHashOperation.java:64-70`: if `account==null \|\| account.isEmpty()` → empty bytes, else `account.getCodeHash().getBytes()`. Returns raw stored hash. | `evm/.../ExtCodeCopyOperation.java:78-81` `account.getCode()` → 23-byte designator, written via `frame.writeMemory(memOffset, sourceOffset, numBytes, code)` which zero-pads. | `evm/.../worldstate/CodeDelegationService.java:48` `account.setCode(Bytes.concatenate(CODE_DELEGATION_PREFIX, codeDelegationAddress.getBytes()))` — 23 bytes. World-updater computes keccak256 on commit. | `CodeDelegationService.java:43-46` `if (codeDelegationAddress.equals(Address.ZERO)) { account.setCode(Bytes.EMPTY); return; }`. Matches spec. |
| reth (revm) | `revm-interpreter/src/instructions/host.rs:54-75` `account.code.as_ref().unwrap().len()`. `Bytecode::Eip7702` has `original_len = 23` (`bytecode/mod.rs:156-169`). Returns `23`. | `host.rs:78-104`: if `account.is_empty()` → `B256::ZERO`, else `account.code_hash`. Set at delegation time via `bytecode.hash_slow()` = keccak256 of 23 bytes. | `host.rs:109-148` `account.code.as_ref().unwrap().original_bytes()` → 23-byte designator, `Bytes.slice(..original_len)`. | `context/interface/src/journaled_state/account.rs:448-459` `delegate(address)`: `Bytecode::new_eip7702(address)` + `bytecode.hash_slow()`. | `account.rs:449-450` `if address.is_zero() { (Bytecode::default(), KECCAK_EMPTY) }` — explicit spec-compliant clear. |
| ethrex (LEVM) | `crates/vm/levm/src/opcode_handlers/environment.rs:286-308` `vm.db.get_code_length(address)` — `gen_db.rs:253-259` reads `account.info.code_hash` and looks up `get_code(code_hash)` length. For delegated: 23. | `environment.rs:364-396`: `account.info.code_hash.0`, reverses bytes for little-endian U256. If `account.is_empty()` → 0. | `environment.rs:311-360` `vm.db.get_account_code(address).bytecode` — raw 23-byte designator from `gen_db.rs:215-218`. Writes via `memory.store_data` + `store_zeros` for zero-padding. | `crates/vm/levm/src/utils.rs:366-382` concatenates `SET_CODE_DELEGATION_BYTES` (= `0xef0100`) with `auth_tuple.address.as_bytes()` — 23 bytes. `update_account_bytecode` with `Code::from_bytecode` recomputes hash. | `utils.rs:374-378` `if auth_tuple.address != Address::zero() { delegation_bytes.into() } else { Bytes::new() }`. Matches spec — empty code, hash reset via `Code::from_bytecode(empty, crypto)`. |
| nethermind | `src/Nethermind/.../EvmInstructions.CodeCopy.cs:346-349` `CodeInfoRepository.GetCachedCodeInfo(address, followDelegation: false, spec, out _).CodeSpan.Length` — **explicit `followDelegation: false`** flag. Returns 23 for delegated. | `EvmInstructions.Environment.cs:624-654`: if `IsDeadAccount(address)` → 0, else `state.GetCodeHash(address)` → 32-byte raw hash. `Account.IsContract = CodeHash != KECCAK_EMPTY`. | `EvmInstructions.CodeCopy.cs:185-250` loads code via `CodeInfoRepository.GetCachedCodeInfo(address, followDelegation: false, spec, out _)` — raw designator bytes. | `CodeInfoRepository.cs:103-125` `SetDelegation`: builds 23-byte buffer `DelegationHeader + codeSource.Bytes`, computes `ValueKeccak.Compute(authorizedBuffer)`, calls `worldState.InsertCode(authority, codeHash, authorizedBuffer, spec)`. | `CodeInfoRepository.cs:118-122` `else { authorizedBuffer = Array.Empty<byte>(); codeHash = ValueKeccak.OfAnEmptyString; }` — matches spec for `Address.Zero`. |

All six clients converge on the same observable behavior. In particular:
- Delegated account EXTCODESIZE = **23**
- Delegated account EXTCODEHASH = `keccak256(0xef 0x01 0x00 || target_address)`
- Delegated account EXTCODECOPY copies 23 designator bytes (then zero-pads)
- Cleared (address=0x0) authority: code = empty, codeHash = KECCAK_EMPTY; EXT* opcodes behave as if account never had code
- The delegated-to target's own code is never observed via EXT* on the authority — clients implement this by simply not resolving the delegation for these three opcodes (nethermind does so explicitly via `followDelegation: false`; others do so implicitly since they just read the raw stored code).

#### Peephole optimization soundness (nethermind only)

Nethermind has a peephole optimization for the common pattern `EXTCODESIZE addr; ISZERO` / `EXTCODESIZE addr; 0 GT` / `EXTCODESIZE addr; 0 EQ` at `EvmInstructions.CodeCopy.cs:293-343`. It short-circuits using `WorldState.IsContract(address)` (= `CodeHash != KECCAK_EMPTY`) and pushes 0/1 directly, skipping the length read. For delegated accounts:
- `CodeHash = keccak256(0xef 0x01 0x00 || target) ≠ KECCAK_EMPTY` → `IsContract = true` → optimization pushes the same value as the explicit `EXTCODESIZE=23` path would.
- For `ISZERO`: `iszero(23) = 0`; optimization pushes 0. Match.
- For `0 EQ`: `23 == 0 = 0`; optimization pushes 0. Match.
- For `0 GT`: `0 > 23 = 0`; but GT semantics on EVM stack are `a > b` where `a` is the top-most popped element = EXTCODESIZE result, `b` = the peeked 0. So `23 > 0 = 1`. Optimization inverts (`isCodeLengthNotZero = !true = false`), pushes 1. Match.

Optimization remains consensus-safe under EIP-7702 only because `IsContract` is defined as `CodeHash != KECCAK_EMPTY`, and delegated-to-zero (clear) correctly resets `CodeHash` back to KECCAK_EMPTY (see zero-address clear path in table). If any future change to the clear path left `CodeHash` as a non-empty hash while setting `Code = []`, this optimization would diverge from literal `EXTCODESIZE=0`.

#### Follow-up candidates (for later fuzzing / revisit)

1. **Delegated-to-precompile address EXT* semantics** — If an authorization installs a delegation pointing to a precompile (e.g., `0x01` ECRECOVER), the authority's stored code is still the 23-byte designator `0xef 0x01 0x00 || 0x0000...0001`. EXTCODESIZE returns 23, EXTCODEHASH returns `keccak256(designator)`, EXTCODECOPY copies the designator. Delegation target being a precompile doesn't change these. However, CALL semantics do change (precompile check happens on resolved target). Worth a targeted differential test: `EXTCODESIZE(delegated_to_precompile)` must equal 23 across all 6 clients, and `CALL(delegated_to_precompile)` must invoke the precompile (per [item38/README.md](../item38/README.md)). Not yet audited as a dedicated test vector.

2. **Nethermind EXTCODESIZE peephole interaction with tracing** — `EvmInstructions.CodeCopy.cs:295` gates the optimization on `!TTracingInst.IsActive`. When instruction tracing is on, the optimization is bypassed and the literal code-length read runs. If any tracer consumer relies on seeing the fused sequence (EXTCODESIZE + ISZERO) as two separate step events, they will see them as two steps in traced mode but as one merged step in non-traced consensus mode. This is a non-consensus divergence (tracing output only), but could cause fuzzing harnesses that compare traces across clients to flag a false positive. Flag for revisit if the CTF harness uses tracer-based comparison.

3. **Empty-but-existing-authority EXTCODEHASH observable** — After a delegate-then-clear sequence (two auths, second with `target=0x0`), the authority has `nonce=2`, `code=[]`, `codeHash=KECCAK_EMPTY`, balance=whatever. `Empty()` returns true only if `nonce==0 && balance==0 && codeHash==KECCAK_EMPTY` — so with `nonce=2`, the account is NOT empty, and EXTCODEHASH returns KECCAK_EMPTY (= `0xc5d2460186f7233c...`), NOT zero. This is correct per spec but a subtle observable change from "never-delegated EOA" (which returns 0 from EXTCODEHASH because it's empty/absent) vs "delegated-then-cleared EOA" (which returns KECCAK_EMPTY because it's not empty). Differential test: delegate-to-zero a fresh EOA, then EXTCODEHASH it — expected `0xc5d2...` across all 6 clients. Currently not audited with a dedicated vector; all 6 clients' code paths derived in this audit imply convergence, but the spec-corner-case deserves an empirical check.

4. **EXTCODECOPY with `offset >= 23` on delegated account** — The zero-padding behavior for reads past the end of the 23-byte designator should yield zeros. Every client uses its generic memory-store-with-zero-pad helper (`getData` in geth, `SetFromData` in erigon, `frame.writeMemory` in besu, `memory.store_data + store_zeros` in ethrex, `store_data` in revm, `WriteMemory` in nethermind). The helpers are well-tested for ordinary contracts but rarely exercised with `len=23`. Worth a fuzzing vector: `EXTCODECOPY(delegated, dst=0, src=20, len=10)` should read bytes [20..23] of the designator = the last 3 bytes of the target address, then 7 zero bytes. Tests the offset-at-boundary edge case for all clients. Not audited.

No forking divergence identified in EIP-7702 EXT* opcode handling; all six clients converge on the 23-byte designator interpretation. Four low-probability edge cases flagged for follow-up fuzzing.

## Erigon re-audit note

No Erigon re-audit bullet for item #57 — the re-audit covered items #1–#54 only (commit `c17602c77175ad4c2ac0143761f74d86448be03d`). Item #57 was audited after the re-audit was written.
