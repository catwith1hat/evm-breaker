---
status: final
impact: none
last_update: 2026-05-08
builds_on: [53, 57, 63, 64, 65]
eips: [EIP-1052, EIP-2929, EIP-7702, EIP-7928]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v11.0.0-4-g3aaeae948
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee34
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 66: BALANCE / EXTCODESIZE / EXTCODECOPY / EXTCODEHASH at Prague/Osaka

## Summary

Six-client audit of the four account-introspection opcodes BALANCE
(`0x31`), EXTCODESIZE (`0x3B`), EXTCODECOPY (`0x3C`), EXTCODEHASH
(`0x3F`) at Prague/Osaka. Nine surfaces compared (EIP-2929 cold/warm
access, static base, EXTCODECOPY word-copy + memory expansion,
EIP-7702 designator non-resolution, EIP-1052 empty-account codehash,
non-existent vs empty BALANCE/EXTCODESIZE, zero-length EXTCODECOPY,
journal rollback on OOG, nethermind peephole optimization). All six
clients land on the same totals (100 warm / 2600 cold for
BALANCE/EXTCODESIZE/EXTCODEHASH; +`3·ceil(len/32)` + memory expansion
for EXTCODECOPY) and uniformly **do not** resolve EIP-7702 delegation
(item #57). EIP-1052 empty-account rule (push 0, not `keccak256("")`)
is uniform via per-client `Empty()`/`is_empty()`/`isEmpty()`/
`IsDeadAccount` predicates. Ordering of access-list write vs gas
check differs but is unobservable due to journal rollback on OOG.
Status `source-code-reviewed`. Osaka adds no change to these four
opcodes.

## Question

For BALANCE / EXTCODESIZE / EXTCODECOPY / EXTCODEHASH at the Fusaka EL
fork target, do all six clients agree on:

  1. EIP-2929 cold (2600) / warm (100) address-access pricing,
     including precompile pre-warming?
  2. EXTCODECOPY word-copy gas (`3·ceil(len/32)`) + quadratic memory
     expansion?
  3. EIP-7702 designator non-resolution: EXTCODESIZE returns 23,
     EXTCODECOPY copies the 23-byte designator, EXTCODEHASH returns
     `keccak256(0xef0100 || target)`, BALANCE returns the
     designator-account's balance — **none** of the four resolves to
     the delegate (contrast item #63 CALL family which DOES follow
     the designator)?
  4. EIP-1052 empty-account rule: push 0 (not `keccak256("")`) when
     account is empty or non-existent?
  5. Journal rollback on OOG: access-list entry added by the opcode
     is reverted if the frame OOGs?
  6. Osaka introduces no change to these four opcodes?

## Hypotheses

- **H1.** All six clients use `WARM_STORAGE_READ_COST = 100` /
  `COLD_ACCOUNT_ACCESS_COST = 2600`; precompiles pre-warmed via the
  EIP-2929 §"transaction access list" intrinsic phase.
- **H2.** EXTCODECOPY word-copy = `3 × ceil(len/32)`; memory
  expansion = standard quadratic per word.
- **H3.** All six clients use the *non-resolving* code accessors for
  EXTCODE* (item #57 finding); BALANCE reads the designator-account
  balance directly.
- **H4.** All six clients implement EIP-1052 empty-account →
  `B256::ZERO` push (not `keccak256("")`).
- **H5.** Access-list entry survives if the frame succeeds or
  REVERTs; it is rolled back on exceptional halt (OOG, sentry-fail,
  static-violation).
- **H6.** Osaka does not modify these four opcodes' constants or
  behaviour. EIP-7928 (BAL recording) is plumbed in some clients
  (erigon `MarkAddressAccess`, ethrex `bal_recorder`) but
  consensus-inert under Fusaka EL.

## Findings

### geth

Constants at `params/protocol_params.go:68–70`:

```go
// params/protocol_params.go:68–70
ColdAccountAccessCostEIP2929 = uint64(2600) // COLD_ACCOUNT_ACCESS_COST
...
WarmStorageReadCostEIP2929   = uint64(100)  // WARM_STORAGE_READ_COST
```

H1 ✓.

EIP-2929 dynamic-gas wiring at `core/vm/eips.go:131–140` and
`core/vm/operations_acl.go:144–154`. The four opcode handlers in
`core/vm/instructions.go` use the *non-resolving* state accessors
(item #57 finding):

  * `opBalance` (`:258–262`) → `evm.StateDB.GetBalance(scope.Stack.peek().Bytes20())`.
  * `opExtCodeSize` (`:341–345`) → `evm.StateDB.GetCodeSize(addr)`.
  * `opExtCodeCopy` (`:368–386`) → `evm.StateDB.GetCode(addr)` + `getData()` zero-pads.
  * `opExtCodeHash` (`:414–423`) → `if evm.StateDB.Empty(address) { slot.Clear() } else { slot.SetBytes(evm.StateDB.GetCodeHash(address).Bytes()) }`.

None calls `resolveCode*` (which is reserved for the CALL machinery).
H3 ✓. EIP-1052 empty-account rule explicit in `opExtCodeHash`. H4 ✓.

H5 ✓ via journal rollback on `ErrOutOfGas` (the access-list write at
`AddAddressToAccessList` is journalled). H6 ✓ — Osaka inherits Prague
opcode wiring unchanged.

### besu

Constants in `evm/src/main/java/org/hyperledger/besu/evm/gascalculator/BerlinGasCalculator.java:111–178`.

  * `ExtCodeSizeOperation.java:46–51` → `account.getCode().size()`
    (item #57 finding); EXTCODESIZE = 23 for delegated.
  * `ExtCodeHashOperation.java:46–51, :64–70` → `if (account == null
    || account.isEmpty()) return EMPTY_BYTES; else return
    account.getCodeHash().getBytes();` — H4 ✓.
  * `ExtCodeCopyOperation.java:51–61, :78–81` → `account.getCode()`
    raw 23-byte designator, written via `frame.writeMemory` which
    zero-pads.
  * `BalanceOperation.java:47–52` → `account.getBalance()`.

EIP-2929 charged via `frame.warmUpAddress(addr) || isPrecompile` at
the start of each handler. H1, H3, H5 ✓. H6 ✓.

### erigon

Mirror of geth. Constants in `execution/protocol/params/protocol.go`.
Handlers at `execution/vm/instructions.go:385–396, 546–556, 580–602,
641–666`. Each calls `evm.IntraBlockState().MarkAddressAccess(address,
false)` (e.g. `:390, :550, :588, :648`) — the EIP-7928 BAL marker.

The non-resolving accessors `GetBalance`/`GetCodeSize`/`GetCode`/
`GetCodeHash` are used (item #57 cited the EXTCODE* path); compare
`ResolveCode*` at `execution/state/intra_block_state.go:787–813` which
is reserved for CALL.

H1 ✓. H3 ✓. H4 ✓ (`opExtCodeHash:649–664` quoted in item #57). H5 ✓
via journal/snapshot.

H6 ✓: BAL recording via `MarkAddressAccess` is per EIP-7928 — plumbed
but consensus-inert at Fusaka EL (Prague/Osaka does not activate
EIP-7928 on the consensus path).

### revm

`crates/interpreter/src/instructions/host.rs:18–158`.

  * `extcodesize` (`:55–65`, item #57): `account.code.as_ref().unwrap().len()`.
  * `extcodehash` (`:68–82`, item #57): `if account.is_empty() { B256::ZERO } else { account.code_hash }`.
  * `extcodecopy` (`:84–122`, item #57): `account.code.as_ref().unwrap().original_bytes()`.
  * `balance` at `:18–53`: reads `account.balance` after
    `load_account` warming.

For `Bytecode::Eip7702`, `len()` and `original_bytes()` return the
23-byte designator (`crates/bytecode/src/bytecode/mod.rs:188–205`
`new_eip7702_raw` sets `original_len = 23`). H3 ✓. H4 ✓ via
`is_empty()`.

Cold/warm cost via `gas_params.account_access_gas`; pre-warm of the
target address at `load_account` records it as warm in the journal.
H1 ✓. H5 ✓ via `checkpoint_revert`. H6 ✓.

### ethrex

`crates/vm/levm/src/opcode_handlers/environment.rs`:

  * BALANCE at `:52–75` (`vm.db.get_account(addr).info.balance`).
  * EXTCODESIZE at `:286–308` (`vm.db.get_code_length(address)`).
  * EXTCODECOPY at `:311–360` (`vm.db.get_account_code(address).bytecode`).
  * EXTCODEHASH at `:364–396` (`account.is_empty() → 0` else `account.info.code_hash`).

None of the four resolves the 7702 designator (item #57 finding).
H3, H4 ✓.

EIP-2929 cold/warm via `gas_cost.rs:99–129, 635–685`
(`DEFAULT_STATIC = 0`, `DEFAULT_WARM_DYNAMIC = 100`,
`DEFAULT_COLD_DYNAMIC = 2600`). H1 ✓.

H5 ✓ via `revert_backup` (item #56). H6 ✓.

The BAL recorder fires after the gas check at `:67–69, 301–303,
329–331, 379–381` — a parallel concern with erigon's
`MarkAddressAccess` (which fires *before* the gas check). For
successful executions equivalent; for OOG executions ethrex would
NOT record the touch while erigon would — irrelevant to Prague but
flagged for any later EIP-7928 activation.

### nethermind

`src/Nethermind/Nethermind.Evm/Instructions/EvmInstructions.CodeCopy.cs`:

  * EXTCODESIZE at `:218–222, :345–348` →
    `CodeInfoRepository.GetCachedCodeInfo(address, followDelegation: false, spec, out _).CodeSpan.Length`.
  * EXTCODECOPY (load) at `:183` — same `followDelegation: false`.

`EvmInstructions.Environment.cs:638–647` (EXTCODEHASH):
`if (IsDeadAccount(address)) → 0; else state.GetCodeHash(address)`.
`Account.IsContract = CodeHash != KECCAK_EMPTY` is true for delegated
authorities (item #57 finding). H3, H4 ✓.

Constants in `Nethermind.Core/Specs/SpecGasCosts.cs:65–85`,
`Nethermind.Evm/GasPolicy/EthereumGasPolicy.cs:132–158`. Static = 0;
warm = 100; cold = 2600. H1 ✓. H5 ✓ via `JournalSet` snapshot/restore.

**Peephole optimization** (`EvmInstructions.CodeCopy.cs:293–342`)
fuses `EXTCODESIZE addr; ISZERO|GT|EQ` into a single
`IsContract(address)` check (item #57). Consensus-safe under EIP-7702
because `IsContract = (CodeHash != KECCAK_EMPTY)` is true for
delegated authorities (`CodeHash = keccak256(designator) ≠ KECCAK_EMPTY`)
and false for cleared authorities (`CodeHash = KECCAK_EMPTY`). The
optimization is gated `!TTracingInst.IsActive` so traced runs use the
literal path. H6 ✓.

## Cross-reference table

| Aspect | geth | besu | erigon | revm | ethrex | nethermind |
|---|---|---|---|---|---|---|
| H1 cold 2600 / warm 100 | ✓ `params.protocol_params.go:68–70` | ✓ `BerlinGasCalculator` | ✓ same | ✓ `account_access_gas` | ✓ `gas_cost.rs:99–129` | ✓ `SpecGasCosts.cs` |
| H2 EXTCODECOPY word-copy + memory expansion | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| H3 EIP-7702 non-resolution (EXTCODE* / BALANCE) | ✓ `GetBalance/GetCode/GetCodeSize/GetCodeHash` | ✓ `account.getBalance/getCode/getCodeHash` | ✓ same | ✓ `account.code/code_hash/balance` | ✓ `db.get_account(...)` | ✓ `followDelegation: false` |
| H4 EIP-1052 empty → push 0 | ✓ `Empty(address) → Clear` | ✓ `account == null \|\| isEmpty()` | ✓ `Empty(address) → Clear` | ✓ `account.is_empty()` | ✓ `account.is_empty()` | ✓ `IsDeadAccount` |
| H5 journal rollback on OOG | ✓ via `RevertToSnapshot` | ✓ via `MessageFrame.rollback()` | ✓ same | ✓ via `checkpoint_revert` | ✓ via `revert_backup` | ✓ via `JournalSet.Restore` |
| H6 Osaka unchanged | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| EIP-7928 BAL recording (consensus-inert) | n/a | n/a | ✓ `MarkAddressAccess` (pre-gas) | n/a | ✓ `record_touched_address` (post-gas) | n/a | n/a |

## Empirical tests

23 fuzzing vectors (F1–F23) catalogued in the original audit remain
in the differential seed set. Highlights:

  * **F1 / F2** — cold/warm BALANCE.
  * **F3** — BALANCE of precompile (pre-warmed → 100 gas).
  * **F4** — cold EXTCODESIZE on empty account → 2600 gas, push 0.
  * **F5** — warm EXTCODESIZE on 7702-delegated account → 100 gas,
    push 23 (NOT the delegate's code size). Item #57 cross-check.
  * **F6** — EXTCODEHASH of empty account → push 0 (NOT `keccak256("")`).
    EIP-1052 verification.
  * **F7** — EXTCODEHASH of mainnet precompile → push `keccak256("")`
    (precompiles seeded with 1 wei make them non-empty); on a
    bare devnet → push 0.
  * **F8** — EXTCODEHASH of 7702-delegated account → `keccak256(0xef0100
    || target)` (item #57 cross-check).
  * **F10** — EXTCODECOPY exceeding 23 bytes from a 7702-delegated
    account → first 23 bytes = designator, remaining = zero-pad.
    Confirms no resolution to delegate's code.
  * **F13** — OOG between warm-up and state read → access-list entry
    rolled back; parent frame sees `addr` as still cold.
  * **F17** — Nethermind peephole fuse on `EXTCODESIZE(delegated)
    ISZERO`: pushes 0 (since 23-byte designator is non-empty,
    `IsContract = true`).
  * **F22** — EIP-2930 access-list intrinsic warm-list interaction:
    first BALANCE(addr) on a tx-AL-prewarmed `addr` is warm (100).
    Item #53 cross-check.

EELS state-test fixtures cover the canonical paths under
`berlin/eip2929_*` (cold/warm), `prague/eip7702_set_code_tx/test_extcode*`
(designator non-resolution), and `byzantium/eip1052_*` (empty-hash
rule). All six clients pass on every CI run (item #25).

## Conclusion

No consensus divergence on BALANCE/EXTCODESIZE/EXTCODECOPY/EXTCODEHASH
at Prague/Osaka. All six clients land on identical totals (100 warm /
2600 cold; +`3·ceil(len/32)` + memory expansion for EXTCODECOPY),
uniformly use the *non-resolving* code accessors (so 7702 delegation
designators surface as 23-byte `0xef0100||addr` payloads — item #57),
and uniformly implement the EIP-1052 empty-account `B256::ZERO` rule.
Ordering of access-list write vs gas check differs across clients but
is unobservable due to journal rollback on OOG (items #55, #56, #58,
#65). Nethermind's `EXTCODESIZE`/`ISZERO` peephole optimization is
consensus-safe under EIP-7702 (item #57). Osaka inherits the Prague
opcode set unchanged. EIP-7928 BAL recording (erigon
`MarkAddressAccess`, ethrex `bal_recorder`) is plumbed but
consensus-inert at Fusaka EL.

### Empirical anchor (2026-05-08)

`probe/check_account_introspection.go` validates the constants, the
EXTCODECOPY word-copy formula across 9 length boundaries, and the
EIP-1052 empty-account truth table across 6 account states (untouched,
touched-all-zero, balance-only, nonce-only, code, 7702 designator):

```
$ cd vendor/go-ethereum && go run ../../items/066/probe/check_account_introspection.go

[H1] cold/warm access constants
  PASS  ColdAccountAccessCostEIP2929 = 2600
  PASS  WarmStorageReadCostEIP2929 = 100

[H2] EXTCODECOPY word-copy gas: 3 × ceil(len/32)
  PASS  CopyGas = 3
  PASS  len=0 → 0     len=1 → 3      len=31 → 3
  PASS  len=32 → 3    len=33 → 6     len=64 → 6
  PASS  len=65 → 9    len=1024 → 96  len=1025 → 99

[H4] EIP-1052 empty-account truth table (EXTCODEHASH semantics)
  PASS  untouched: Empty=true; EXTCODEHASH = 0x00...00
  PASS  touched, all-zero: Empty=true (still)
  PASS  balance != 0: Empty=false; GetCodeHash = KECCAK_EMPTY
  PASS  nonce != 0: Empty=false; GetCodeHash = KECCAK_EMPTY
  PASS  code != ∅: Empty=false; GetCodeHash = keccak256(code); Size = len(code)
  PASS  7702 designator: GetCodeSize = 23
        GetCodeHash = keccak256(designator); Empty=false (has code)
        GetCode returns raw 23-byte 0xef0100||addr designator
        EXTCODECOPY past 23 bytes → zero pad

[H1 spot] precompile pre-warming via Prepare()
  PASS  after Prepare with precompile 0x01 in list: AddressInAccessList = true

Done. Checks: 28  Failures: 0
```

H1 pins the 2600/100 cold/warm access constants. H2 validates the
EXTCODECOPY word-copy formula `3 × ceil(len/32)` across 9 length
boundaries (covering 0-word, 1-word edge, 2-word boundary at 33,
3-word boundary at 65, and 32-word/33-word at 1024/1025). H4 directly
exercises the EIP-1052 empty-account truth table on geth's StateDB:

  * Untouched and touched-all-zero accounts both have `Empty=true`,
    so EXTCODEHASH pushes zero (matches `if Empty(addr) { slot.Clear() }`
    at `core/vm/instructions.go:414-423`).
  * Any of `balance != 0`, `nonce != 0`, or `code != ∅` makes
    `Empty=false`. For balance-only / nonce-only, `GetCodeHash`
    returns `KECCAK_EMPTY = 0xc5d2460186f7233c927e7db2dcc703c0e500b653ca82273b7bfad8045d85a470`.
    For non-empty code, it returns `keccak256(code)`.
  * The 7702 designator case (cross-reference item #57) returns
    `keccak256(0xef0100 || target)` and `EXTCODECOPY` past 23 bytes
    zero-pads — none of the four opcodes resolves to the delegate.

The H1-spot test confirms `Prepare(rules, sender, coinbase, dst,
precompiles, accessList)` correctly seeds the access list with
precompiles when `rules.IsEIP2929 = true`, so first-touch BALANCE on
ECRECOVER (0x01) charges warm (100), not cold (2600).

The other five clients converge on these same constants and predicates
via their structural counterparts (besu `BerlinGasCalculator` +
`Account.isEmpty()`, erigon mirror of geth + `MarkAddressAccess`, revm
`gas_params.account_access_gas` + `is_empty()`, ethrex `gas_cost.rs`
+ `account.is_empty()`, nethermind `SpecGasCosts.cs` + `IsDeadAccount`);
EELS state-test fixtures (`berlin/eip2929_*`,
`prague/eip7702_set_code_tx/test_extcode*`, `byzantium/eip1052_*`)
provide the cross-client empirical link.

The F1-F23 fuzzing-harness items not directly covered above
(STATICCALL EXTCODE*, EXTCODEHASH on precompile-with-balance, journal
rollback on OOG between warm-up and read, peephole-fuse on delegated
account, EIP-2930 access-list intrinsic warm-list interaction) are
covered by the EELS fixtures and require a full EVM execution context
to test directly. Status promoted to `final`.
