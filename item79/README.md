# Item #79 — EXTCODESIZE / EXTCODEHASH / EXTCODECOPY on an EIP-7702-delegated account

Audit date: **2026-04-21**. Cross-client consensus audit of the three
external-code-inspection opcodes (0x3B / 0x3C / 0x3F) against an account
whose on-chain code is an EIP-7702 delegation designator
(`0xef0100 ‖ target_addr`, 23 bytes). Clients: go-ethereum, erigon, besu,
nethermind, ethrex (LEVM), reth/revm. This is speculative-item S1.2 from
the 2026-04-21 WORKLOG speculation list.

## Scope & gas

| Opcode       | Byte | Stack (pre) → (post)                           | Base gas                         | Dynamic gas                      | EIP fork       |
|--------------|------|------------------------------------------------|----------------------------------|----------------------------------|----------------|
| EXTCODESIZE  | 0x3B | `[addr] → [size]`                              | 0                                | EIP-2929: `WARM=100 / COLD=2600` | Frontier + 2929 |
| EXTCODEHASH  | 0x3F | `[addr] → [hash]`                              | 0                                | EIP-2929: `WARM=100 / COLD=2600` | Constantinople + 2929 |
| EXTCODECOPY  | 0x3C | `[addr, destOff, off, len] → []`               | 0 + mem-expand + `3 * ceil(len/32)` | EIP-2929 per-address             | Frontier + 2929 |

No Pectra delta for these opcodes. EIP-7702 (also Pectra) changes what
"the code at `addr`" *means* for delegated accounts: it MUST be the
23-byte designator marker, NOT the target's resolved code. The spec is
explicit on this point — EXTCODE* opcodes must expose the raw on-chain
bytes. Only CALL / CALLCODE / DELEGATECALL / STATICCALL resolve the
designator to the target's code for dispatch purposes.

**Delegation designator layout (EIP-7702):**
```
  offset 0     1     2     3                   22
      ┌─────┬─────┬─────┬──────────────────────┐
      │0xEF │0x01 │0x00 │ target_address (20B) │
      └─────┴─────┴─────┴──────────────────────┘
      │   magic   │ ver │                      │
      = 3-byte prefix `0xef0100` + 20-byte target = 23 bytes total
```

**Expected per-opcode outputs against a non-zero delegation:**
- `EXTCODESIZE(delegated)` = 23
- `EXTCODEHASH(delegated)` = `keccak256(0xef0100 ‖ target)`
- `EXTCODECOPY(delegated, 0, 0, 23)` writes the 23-byte marker verbatim

**Expected against zero-address delegation (auth target == `0x00…00`):**
Per EIP-7702 §7: "if address is `0x00..00`, do not write the designation;
clear the account's code and reset the code hash to the empty hash." So:
- `EXTCODESIZE(zero-delegated)` = 0
- `EXTCODEHASH(zero-delegated)` = `keccak256("") = 0xc5d2460186f7233c927e7db2dcc703c0e500b653ca82273b7bfad8045d85a470` (or 0 if account is empty per EIP-1052)
- `EXTCODECOPY(zero-delegated, 0, 0, N)` writes zero bytes

## 11-surface audit

### Per-client implementation table

| Client      | EXTCODESIZE                                                                                       | EXTCODEHASH                                                                                      | EXTCODECOPY                                                                                         |
|-------------|---------------------------------------------------------------------------------------------------|--------------------------------------------------------------------------------------------------|-----------------------------------------------------------------------------------------------------|
| go-ethereum | `core/vm/instructions.go:opExtCodeSize` — `slot.SetUint64(uint64(evm.StateDB.GetCodeSize(addr)))` | `core/vm/instructions.go:opExtCodeHash` — `if StateDB.Empty(addr) {clear} else {SetBytes(StateDB.GetCodeHash(addr))}` | `core/vm/instructions.go:opExtCodeCopy` — reads via `StateDB.GetCode(addr)` then `getDataAndSet` into memory |
| erigon      | `execution/vm/instructions.go:opExtCodeSize` — `evm.IntraBlockState().GetCodeSize(addr)`; also `MarkAddressAccess(addr,false)` for BAL | `execution/vm/instructions.go:opExtCodeHash` — comment (7) explicitly documents "delegated account hash equals extcodehash on the account directly"; uses `GetCodeHash(addr)` raw | `execution/vm/instructions.go:opExtCodeCopy` — `evm.IntraBlockState().GetCode(addr)` raw, then `getDataAndSet`; BAL-tagged |
| besu        | `evm/ExtCodeSizeOperation.java` — `account.getCode().size()` where `getCode()` returns the raw delegation bytes (not resolved) | `evm/ExtCodeHashOperation.java` — `account.getCodeHash().getBytes()` — the stored hash of the 23-byte marker | `evm/ExtCodeCopyOperation.java` — `account.getCode()` raw, `frame.writeMemory(memOffset, sourceOffset, numBytes, code)` |
| nethermind  | `EvmInstructions.CodeCopy.cs:InstructionExtCodeSize` — `CodeInfoRepository.GetCachedCodeInfo(addr, followDelegation: **false**, spec).CodeSpan.Length`; **+ peephole for `EXTCODESIZE {ISZERO\|GT\|EQ-with-0}` using `WorldState.IsContract(addr)` instead** | `EvmInstructions.Environment.cs:InstructionExtCodeHash` — `state.GetCodeHash(addr)` raw, with `IsDeadAccount(addr) → PushZero` EIP-1052 guard | `EvmInstructions.CodeCopy.cs:InstructionExtCodeCopy` — `GetCachedCodeInfo(addr, followDelegation: **false**, spec).CodeSpan` then `WriteToMemory` |
| revm        | `crates/interpreter/src/instructions/host.rs:extcodesize` — loads account via `load_account_code` ancillary, then `U256::from(account.code.as_ref().unwrap().len())` — uses the raw `code` field (not resolved target) | `crates/interpreter/src/instructions/host.rs:extcodehash` — `if account.is_empty() {B256::ZERO} else {account.code_hash}` — raw | `crates/interpreter/src/instructions/host.rs:extcodecopy` — `account.code.as_ref().unwrap().original_bytes()` raw, then `memory.set_data` |
| ethrex      | `vm/levm/src/opcode_handlers/environment.rs:OpExtCodeSizeHandler` — `vm.db.get_code_length(addr)` raw | `vm/levm/src/opcode_handlers/environment.rs:OpExtCodeHashHandler` — `account.is_empty() → push_zero; else push(account.info.code_hash)` raw | `vm/levm/src/opcode_handlers/environment.rs:OpExtCodeCopyHandler` — `vm.db.get_account_code(addr).bytecode` raw, then `current_call_frame.memory.store_n_bytes` |

### Resolving-vs-raw accessor dichotomy

Every client maintains **two parallel state-code accessors**: a raw one
used by EXTCODE* (and most opcodes outside CALL dispatch) and a
delegation-resolving one used only by CALL/CALLCODE/DELEGATECALL/STATICCALL
dispatch.

| Client      | Raw accessor (EXTCODE* / normal ops)                             | Resolving accessor (CALL dispatch only)                             |
|-------------|------------------------------------------------------------------|----------------------------------------------------------------------|
| go-ethereum | `StateDB.GetCode(addr)` / `GetCodeHash(addr)` / `GetCodeSize(addr)` | `evm.resolveCode(addr)` / `evm.resolveCodeHash(addr)` in `evm.go:562-589` |
| erigon      | `IntraBlockState.GetCode/GetCodeSize/GetCodeHash(addr)`          | `IntraBlockState.ResolveCodeHash(addr)` / `ResolveCode(addr)` in `intra_block_state.go:787-800` |
| besu        | `account.getCode()` / `account.getCodeHash()`                    | `CodeDelegationHelper.getTarget(worldUpdater, gasCalculator, account)` (invoked from MessageCallProcessor) |
| nethermind  | `GetCachedCodeInfo(addr, followDelegation: false, spec)`         | `GetCachedCodeInfo(addr, followDelegation: true, spec)` — same function, explicit flag |
| revm        | direct field access `account.code` / `account.code_hash`         | `load_account_code(...)` + delegation handling in CALL handlers (`crates/handler/src/instructions/`) |
| ethrex      | `db.get_account(addr)` → `account.info.code_hash` / `db.get_code_length(addr)` / `db.get_account_code(addr)` | `eip7702_get_code(db, substate, addr)` in `vm/levm/src/utils.rs:249-278` |

**Key observation:** every client got this architecturally right. The
resolving accessor is a strict superset of the raw accessor — it first
calls the raw one, then, only if the resulting code starts with
`0xef0100`, does a second raw-code load against the target. EXTCODE*
opcodes never invoke the resolving path.

### nethermind `followDelegation` flag surface

nethermind is distinctive in consolidating raw and resolving into a
single function parameterized by `followDelegation`:

```csharp
// EvmInstructions.CodeCopy.cs — EXTCODECOPY
ReadOnlySpan<byte> accountCode =
    vm.CodeInfoRepository.GetCachedCodeInfo(address, followDelegation: false, spec, out _)
      .CodeSpan;
```

```csharp
// InstructionExtCodeSize fallthrough (non-peephole)
ReadOnlySpan<byte> accountCode =
    vm.CodeInfoRepository.GetCachedCodeInfo(address, followDelegation: false, spec, out _)
      .CodeSpan;
stack.PushUInt32<TTracingInst>((uint)accountCode.Length);
```

The explicit `followDelegation: false` is a self-documenting spec
reminder. The resolving call site (CALL handlers) passes `true`. Risk:
a future refactor that flips the default. Defensive code review should
look for any `GetCachedCodeInfo` site that omits the flag.

### nethermind EXTCODESIZE peephole optimization

nethermind applies a special optimization when EXTCODESIZE is immediately
followed by `ISZERO`, `GT 0`, or `EQ 0` — common idioms in `require(X.code.length > 0, "EOA")`
contract guards:

```csharp
// InstructionExtCodeSize header
int programCounter = vm.EvmState.ProgramCounter;
Instruction nextInstruction = (Instruction)codeSection[programCounter];
bool optimizeAccess = false;
if (nextInstruction == Instruction.ISZERO) {
    optimizeAccess = true;
} else if ((nextInstruction == Instruction.GT || nextInstruction == Instruction.EQ)
           && stack.PeekUInt256IsZero()) {
    optimizeAccess = true;
    stack.PopLimbo();  // discards the 0 operand
}
if (optimizeAccess) {
    // EIP-2929 warm/cold charge still happens, but code is not loaded.
    bool isCodeLengthNotZero = vm.WorldState.IsContract(address);
    if (nextInstruction == Instruction.GT) isCodeLengthNotZero = !isCodeLengthNotZero;
    if (!isCodeLengthNotZero) stack.PushOne<TTracingInst>();
    else stack.PushZero<TTracingInst>();
    // SKIP next instruction
    vm.EvmState.ProgramCounter = programCounter + 1;
    return EvmExceptionType.None;
}
```

The optimization checks `IsContract(addr)` (which in `StateProvider.cs:81-85`
and `Account.cs:141` is defined as `CodeHash != Keccak.OfAnEmptyString.ValueHash256`)
instead of computing the actual code length.

**Correctness analysis for delegated accounts:**

| Delegation state                 | Actual code length | `CodeHash` value                   | `IsContract()` returns | `EXTCODESIZE ISZERO` expected | Peephole output |
|----------------------------------|--------------------|------------------------------------|------------------------|-------------------------------|-----------------|
| Non-zero delegation `target`     | 23                 | `keccak256(0xef0100 ‖ target)`     | `true`                 | 0 (size != 0, ISZERO = 0)     | 0 ✓             |
| Zero-address delegation (`0x0`)  | 0                  | `keccak256("")`                    | `false`                | 1 (size == 0, ISZERO = 1)     | 1 ✓             |
| EOA (no code ever set)           | 0                  | `0` or `keccak256("")`             | `false`                | 1                             | 1 ✓             |
| Plain deployed contract          | ≥ 1                | `keccak256(code)`                  | `true`                 | 0                             | 0 ✓             |

The optimization is observationally equivalent for all four cases on
delegated accounts. The reason it holds: EIP-7702 authorization stores
the 23-byte designator AND updates `codeHash = keccak256(designator)` in
lock-step (every client verified). Zero-address delegation specifically
resets `codeHash = keccak256("")`. So `IsContract()` agrees with
`EXTCODESIZE != 0` in every state.

**Caveat:** this optimization is fragile to any future change that
desynchronizes `codeHash` from the stored bytes. If a client ever stored
a 23-byte marker but forgot to update `codeHash`, nethermind's peephole
would return 0 (= "code len == 0") while other clients' non-peephole path
would return 23. This is *not* a bug today but is a latent fragility.

### Zero-address delegation surface

All six clients correctly handle EIP-7702 §7's zero-address special case.
The zero-address delegation is a "de-delegation" primitive — it revokes
any existing delegation on the authority account and clears its code
entirely.

| Client      | Zero-address handling                                                                                                              |
|-------------|------------------------------------------------------------------------------------------------------------------------------------|
| go-ethereum | `core/state_transition.go:590-615`: `if auth.Address == (common.Address{}) { st.state.SetCode(authority, nil); return nil }`       |
| erigon      | `execution/protocol/txn_executor.go:798-807`: same pattern — zero-target → `SetCode(authority, nil)` which clears code + codeHash  |
| besu        | `ethereum/.../CodeDelegationService.java:processCodeDelegation`: `if (codeDelegationAddress.equals(Address.ZERO)) { account.setCode(Bytes.EMPTY); return; }` |
| nethermind  | `Nethermind.Evm/CodeInfoRepository.cs:100-125`: `if (codeSource != Address.Zero) { … 23-byte buffer … } else { authorizedBuffer = Array.Empty<byte>(); codeHash = ValueKeccak.OfAnEmptyString; } worldState.InsertCode(authority, codeHash, authorizedBuffer, spec)` |
| revm        | `crates/context/interface/src/journaled_state/account.rs:443-459`: `if address.is_zero() { (Bytecode::default(), KECCAK_EMPTY) } else { Bytecode::new_eip7702(address) }` |
| ethrex      | `vm/levm/src/utils.rs:374-378`: `let code = if auth_tuple.address != Address::zero() { delegation_bytes.into() } else { Bytes::new() };` then `update_account_bytecode` |

After zero-address delegation, the authority account's code is empty and
its codeHash is `keccak256("")`. EXTCODE* opcodes against such an account
return the values expected for any code-less account:

- EXTCODESIZE → 0
- EXTCODEHASH → `keccak256("")` if account exists and is non-empty per
  EIP-1052, else 0 (see per-client EIP-1052 empty-account handling below)
- EXTCODECOPY → writes zero bytes (memory expansion still happens,
  still pays per-word copy gas for zero bytes)

### EIP-1052 EXTCODEHASH empty-account surface

EIP-1052 (Constantinople) stipulates: if the target account is empty (no
balance + zero nonce + no code, per EIP-161), EXTCODEHASH returns 0, not
`keccak256("")`. All six clients agree, but with subtly different
predicates:

| Client      | Empty-account predicate                                                        | Source                                                     |
|-------------|--------------------------------------------------------------------------------|------------------------------------------------------------|
| go-ethereum | `StateDB.Empty(addr)` — `nonce == 0 && balance == 0 && codeHash == emptyCodeHash` | `core/vm/instructions.go:opExtCodeHash`                    |
| erigon      | `IntraBlockState.Empty(addr)` (same semantics)                                  | `execution/vm/instructions.go` opExtCodeHash               |
| besu        | `account == null \|\| account.isEmpty()` → `Bytes.EMPTY` push                   | `ExtCodeHashOperation.java`                                |
| nethermind  | `state.IsDeadAccount(addr) → PushZero` (IsDeadAccount includes Empty per EIP-161) | `EvmInstructions.Environment.cs:InstructionExtCodeHash`    |
| revm        | `account.is_empty()` → `B256::ZERO`                                             | `crates/interpreter/src/instructions/host.rs:extcodehash`  |
| ethrex      | `account.is_empty() → push_zero`                                                | `opcode_handlers/environment.rs:OpExtCodeHashHandler`      |

A zero-address-delegated account has `codeHash = keccak256("")` so it
passes the "no code" half of the empty test. Whether EXTCODEHASH returns
0 or `keccak256("")` depends on whether the account has balance / nonce.
An authority that was newly-authorized (nonce bumped to 1 by the auth
itself) and then immediately de-delegated to zero-address *within the
same tx* has nonce ≥ 1 and will return `keccak256("")`. A freshly-created
empty EOA that has never been authorized will return 0. This is
**not** a delegation-specific divergence surface — it is the standard
EIP-1052 path — but it interacts with delegation in a way that merits a
differential vector (see D4 below).

### EIP-2929 warm/cold access surface

All three opcodes pay an EIP-2929 address-access charge before any code
load:

- First access: `COLD_ACCOUNT_ACCESS = 2600` gas
- Subsequent access: `WARM_STORAGE_READ = 100` gas

All six clients thread this through identically:
- geth/erigon: `gasEip2929AccountCheck(addr)` prelude
- besu: `CalculateGas(warmOrCold)` in each operation's `cost()` method
- nethermind: `EvmState.AccessedAddresses.TryAdd(addr)` + `GasCostOf.ColdAccountAccess/WarmStateRead`
- revm: `SubRoutineCheckpoint` + `load_account_code_delegated()`
- ethrex: `env.accessed_addresses.insert(addr) ? COLD : WARM`

**Does EIP-2929 charge against the target of a delegation when EXTCODE*
is invoked?** Per spec: **no.** EXTCODE* only accesses the authority
address. The target is only accessed if the account is *called* (which
triggers a delegation resolution and a separate EIP-2929 access against
the target — see item #12 for the full delegation+2929 matrix). All six
clients correctly do NOT charge for target access on EXTCODE*.

### EIP-7928 Block Access List surface

erigon and ethrex track EIP-7928 BAL per opcode. Both tag the
authority address (the one being inspected), not the delegation target:

- erigon: `MarkAddressAccess(addr, false)` in each of opExtCodeSize/Hash/Copy
- ethrex: `bal_recorder.record_touched_address(addr)` alongside
  EIP-2929 bookkeeping

This matches spec (BAL is about state touched, not delegation links).
geth/besu/nethermind/revm do not yet enforce EIP-7928.

### EXTCODECOPY memory-expansion and copy-gas surface

`EXTCODECOPY(addr, destOffset, srcOffset, len)`:
- Memory-expansion gas computed on `destOffset + len` vs current memory size.
- Copy gas = `3 * ceil(len / 32)` regardless of how much of the source
  is actually inside the code (source over-read is zero-filled).

For a 23-byte delegation marker:
- `EXTCODECOPY(addr, 0, 0, 23)` writes the full marker, `len=23 → ceil(23/32)=1 → 3 gas`.
- `EXTCODECOPY(addr, 0, 10, 32)` writes `marker[10..23]` (13 bytes) then 19 zero bytes.
- `EXTCODECOPY(addr, 0, 23, 32)` writes 32 zero bytes (source fully past end).
- `EXTCODECOPY(addr, 0, 0, 48)` writes `marker[0..23]` then 25 zero bytes.

All six clients implement the zero-fill via their standard
`getDataAndSet` / `writeMemory` / `copy_data` / `store_n_bytes`
primitives. No divergence expected.

### Static-context surface

EXTCODESIZE / EXTCODEHASH / EXTCODECOPY are all read-only. They are
permitted inside STATICCALL context and their behavior is unchanged.
Even for a delegated account, the static flag does not propagate into
EXTCODE* behavior (the static flag is a CALL-context attribute, not an
opcode-observability attribute). All six clients agree.

### Exit-code surface

These opcodes cannot fail except by:
- Stack underflow (outer dispatcher handles)
- OOG on EIP-2929 access, memory expansion, or copy-gas (outer dispatcher)

No intrinsic failure modes. No EIP-7702-specific revert path. No divergence.

### Delegation marker identity surface

Each client materializes the 23-byte marker at authorization time, and
all six hash it as raw bytes (not as a synthetic or magic hash).

| Client      | Construction at auth-apply time                                            | `codeHash` stored                |
|-------------|----------------------------------------------------------------------------|----------------------------------|
| go-ethereum | `types.AddressToDelegation(target)` = `append([0xef,0x01,0x00], target...)` | `crypto.Keccak256Hash(marker)` via `SetCode` |
| erigon      | same pattern (see `core/state_transition.go:applyAuthorization`)           | same                             |
| besu        | `Bytes.concatenate(CODE_DELEGATION_PREFIX, target.getBytes())`             | `Hash.hash(marker)` via `setCode` |
| nethermind  | `new byte[DelegationHeader.Length + Address.Size]` then `CopyTo`; `ValueKeccak.Compute(buffer)` | explicit `codeHash` var          |
| revm        | `Bytecode::new_eip7702(target)` → `[0xef, 0x01, 0x00, …target]` in an `Arc<BytecodeInner>`; `hash_slow() = keccak256(original_byte_slice())` | cached via `OnceLock`            |
| ethrex      | `[SET_CODE_DELEGATION_BYTES[..], target.as_bytes()].concat()`; `Code::from_bytecode(bytes, crypto)` computes keccak lazily | via Code's hash field            |

revm's dead-code `EIP7702_MAGIC_HASH` constant (value
`0xeadcdba6...`) in `crates/bytecode/src/eip7702.rs` is declared but
never referenced. This is a latent cleanliness item but not a bug — the
actual hash computation is `keccak256(original_byte_slice())` via
`hash_slow()`, which operates on the full 23-byte marker. If any client
were to use the magic constant *instead of* the computed hash, every
delegated account would share a single codeHash and break state-root
consensus globally. The fact that revm has the constant but doesn't use
it is worth a periodic re-grep.

## Fuzzing vectors

### D — Non-zero delegation (`authority A → target B`)

Pre-state: A is EOA (nonce n); B is a deployed contract with non-empty
code C. Apply a type-4 tx authorizing A→B. After auth, A's on-chain code
is `0xef0100 ‖ B`, A's codeHash is `keccak256(0xef0100 ‖ B)`, A's nonce
is n+1.

- **D1** `EXTCODESIZE(A)` = 23. (NOT `len(C)`.) **Priority**.
- **D2** `EXTCODEHASH(A)` = `keccak256(0xef0100 ‖ B)`. (NOT `keccak256(C)`.) **Priority**.
- **D3** `EXTCODECOPY(A, 0, 0, 23)` writes marker verbatim. First byte must be `0xEF`.
- **D4** `EXTCODECOPY(A, 0, 0, 3)` writes the prefix `0xef0100`.
- **D5** `EXTCODECOPY(A, 0, 3, 20)` writes B's 20-byte address alone.
- **D6** `EXTCODECOPY(A, 0, 0, 48)` writes marker + 25 zero bytes.
- **D7** `EXTCODECOPY(A, 0, 23, 32)` writes 32 zero bytes (srcOffset past end).
- **D8** `EXTCODECOPY(A, 0, 10, 13)` writes `B[10..20]` + `0xef` + `0x01` + `0x00` — this exercises a mid-marker read straddling the prefix/address boundary.
- **D9** Cross-check: `EXTCODESIZE(B)` = `len(C)` (target is unaffected by the delegation, its own code unchanged).

### Z — Zero-address delegation (`authority A → 0x00..00`)

Pre-state: A has non-zero existing delegation to some B'. Apply a
type-4 auth A → `0x00…00`. After auth, A's code is empty and A's
codeHash is `keccak256("")`.

- **Z1** `EXTCODESIZE(A)` = 0.
- **Z2** `EXTCODEHASH(A)` = `keccak256("")` = `0xc5d24601…a470` IF A is
  non-empty (has nonce ≥ 1 — which it does because auth bumped it); else 0.
  **Priority** — this is the EIP-1052 x EIP-7702 interaction.
- **Z3** `EXTCODECOPY(A, 0, 0, 32)` writes 32 zero bytes.
- **Z4** Sequence: auth A→B (non-zero), observe `EXTCODESIZE(A)=23`, then
  auth A→0 in same tx (different auth tuple), observe `EXTCODESIZE(A)=0`.
- **Z5** Auth A→0 on an A that was never previously delegated and
  had nonce 0 + balance 0. After auth, A has nonce 1 (bumped by the
  auth even though code-clear is a no-op) → A is non-empty →
  `EXTCODEHASH(A) = keccak256("")`, NOT 0. Some spec readers might
  expect 0 here; the nonce-bump rescues it.

### T — Target-type variants

Fix A's delegation A→B and vary B's type.

- **T1** B is a plain deployed contract with code. `EXTCODESIZE(A)=23`
  regardless of `len(code_B)`. Cross-check `CALL(A)` executes `code_B`.
- **T2** B is an EOA with no code. `EXTCODESIZE(A)=23`. `CALL(A)` is a
  value-transfer no-op equivalent to calling an EOA (per EIP-7702 §8).
- **T3** B is a precompile address (e.g. 0x01 ecrecover). `EXTCODESIZE(A)=23`.
  `CALL(A)` executes the precompile. Interaction: precompile addresses
  are warm by default; does a delegation to a precompile interact with
  EIP-2929 warm-set semantics for `EXTCODE*(A)`? Answer: no — A is a
  separate address from the precompile.
- **T4** B is the zero address. Covered by Z above.
- **T5** B is A itself (self-delegation). `EXTCODESIZE(A)=23`, marker is
  `0xef0100 ‖ A`. `CALL(A)` would loop (resolve to A again) — but EIP-7702
  spec resolves only one hop, so the second access to A's code surfaces
  the marker again and CALL to a marker short-circuits as EOA-like.
- **T6** B is a contract that itself has delegation B→B'. Spec: EIP-7702
  resolution is one-hop only. `EXTCODESIZE(A)=23` (marker). `CALL(A)`
  executes B's actual code on A's storage — even if B is itself a marker,
  CALL does NOT chain through. (See item #79-follow-up S1.1 delegation
  cycles for stress tests.)

### G — EIP-2929 warm/cold

- **G1** First `EXTCODESIZE(A)` in tx: +2600 gas (cold), pushes A to warm set.
- **G2** Second `EXTCODESIZE(A)` in tx: +100 gas (warm).
- **G3** `EXTCODESIZE(A)` does NOT warm A's delegation target B in the
  accessed-addresses set. First subsequent `CALL(A)` still pays cold
  access for B (via delegation resolution inside CALL). **Priority** —
  this is the bookkeeping-ordering specification of EIP-7702 §8 and is
  tested by the ethereum-tests suite but worth differential-verifying.
- **G4** `EXTCODECOPY(A, ..., len=0)`: no code load, but EIP-2929 charge
  still applies (the address was accessed).

### P — nethermind peephole exercise

- **P1** Compile sequence `PUSH20 A; EXTCODESIZE; ISZERO; JUMPI target` on
  each client with A = non-zero-delegated authority. nethermind takes
  the peephole branch (IsContract=true → pushes 0 → JUMPI not taken).
  Others execute full EXTCODESIZE (23) then ISZERO (0) then JUMPI-not-taken.
  **Priority** — differential observation is equal but traces differ.
- **P2** `PUSH20 A; EXTCODESIZE; ISZERO; JUMPI target` with A = zero-delegated
  (code cleared). nethermind peephole: IsContract=false → pushes 1 → JUMPI taken.
  Others: EXTCODESIZE (0), ISZERO (1), JUMPI taken. Equal observation, different trace.
- **P3** `PUSH20 A; EXTCODESIZE; PUSH 0; GT; …` with A = non-zero-delegated.
  Exercise peephole `EQ-with-0` vs `GT`.
- **P4** `PUSH20 A; EXTCODESIZE; PUSH 5; GT` with A = non-zero-delegated.
  Peephole does NOT apply (stack top before GT is 5, not 0). Fall through
  to non-peephole path. Verify gas matches.

### M — EXTCODECOPY memory boundary cases

- **M1** `EXTCODECOPY(A, destOff=u256::MAX-10, srcOff=0, len=23)` — memory-
  expansion OOG on `destOff + 23` overflow. Every client must saturate/
  guard. Exercises the same five u256→usize decoding idioms as item #74.
- **M2** `EXTCODECOPY(A, 0, u256::MAX, 23)` — srcOff saturates to past-end,
  writes 23 zero bytes. No memory-expansion surprise.
- **M3** `EXTCODECOPY(A, 0, 0, u256::MAX)` — len overflow → OOG via
  copy-gas `3 * ceil(len/32)` which overflows into a gas-limit error.
- **M4** `EXTCODECOPY(A, 0, 0, 0)` — zero-length copy. No memory
  expansion. EIP-2929 access charge still applies. Verify on all six.

### Priority probes

- **P1 (overall)** `EXTCODESIZE(delegated_to_non_zero_B) == 23` exactly.
  Any client that returns `len(code_B)` instead (by accidentally using
  the resolving accessor) is immediately caught.
- **P2 (overall)** `EXTCODEHASH(delegated_to_non_zero_B) == keccak256(0xef0100 ‖ B)`.
  Any client that returns `keccak256(code_B)` is immediately caught.
- **P3 (overall)** `EXTCODECOPY(delegated_to_non_zero_B, 0, 0, 23)`
  first byte is `0xEF`. Any resolving-accessor bug would write
  `code_B[0]` instead (often `0x60` for a typical PUSH1 prologue).
- **P4 (overall)** `EXTCODEHASH(zero_delegated_A)` = `keccak256("")` when
  A has nonce ≥ 1 (post-auth), 0 when A is otherwise empty. Tests the
  EIP-1052 x EIP-7702 interaction corner.
- **P5 (overall)** nethermind peephole with zero-delegated authority —
  verify IsContract()=false path produces the same observable stack as
  others' non-peephole size=0 → ISZERO=1.

## Status

**No source-level divergence found across six clients for
EXTCODESIZE / EXTCODEHASH / EXTCODECOPY on EIP-7702-delegated accounts.**

All six clients:

1. Use raw (non-delegation-resolving) state accessors for all three opcodes.
2. Maintain two distinct accessors: raw (used here) vs resolving (used
   only by CALL dispatch). Architecture is consistent.
3. Correctly handle the zero-address delegation special case — auth-apply
   clears code and sets codeHash to `keccak256("")`, and EXTCODE*
   subsequently returns 0/keccak-empty/empty-bytes.
4. Correctly store the 23-byte marker `0xef0100 ‖ target` at
   authorization-apply time and hash it as raw bytes for the codeHash
   field. No client uses a synthetic or pre-computed hash that would
   break state-root consensus.
5. Charge EIP-2929 access against the authority address only, not the
   delegation target, matching spec for EXTCODE* (target access is a
   CALL-dispatch concern).

Distinctive implementation paths worth stress-fuzzing:

- **nethermind's `GetCachedCodeInfo(addr, followDelegation, spec)` flag** —
  any regression that flips the default on the EXTCODE* call sites would
  instantly fork. The flag is explicit and self-documenting; a future
  refactor extracting a helper should preserve it.
- **nethermind's EXTCODESIZE `{ISZERO|GT|EQ}` peephole** — observationally
  equivalent today because `IsContract() = (codeHash != keccak256(""))`
  agrees with `code.length != 0` in every valid state. Latent fragility
  if any future storage path desynchronizes codeHash from stored bytes.
- **revm's `new_eip7702` Bytecode constructor and lazy hashing** —
  hash via `OnceLock` means first EXTCODEHASH query forces a
  `keccak256(23 bytes)` compute. First-access latency, not correctness.
- **revm's dead-code `EIP7702_MAGIC_HASH`** — declared but unused. Worth
  periodic re-grep in case a future code path mistakes it for the
  designator's codeHash.
- **EIP-1052 x EIP-7702 interaction for zero-delegated accounts (Z2, Z5,
  P4)** — the nonce-bump from the auth application itself makes the
  authority non-empty, so `EXTCODEHASH` returns `keccak256("")` not 0.
  Every client's empty-account predicate correctly factors in nonce.

This item confirms the EXTCODE*-on-delegated-account surface as
non-divergent at Prague. Follow-on speculative items S1.1 (delegation
cycles) and S1.3 (DELEGATECALL into delegated) probe orthogonal
directions of the 7702 surface.
