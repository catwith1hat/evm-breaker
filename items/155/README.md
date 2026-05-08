---
status: final
impact: none
main_md_summary: EOF (EIP-7692) is not activated at Prague, Osaka, any BPO, or Amsterdam in any of the six clients, so the hypothesised EOF/EIP-7702 namespace conflict is dormant. The blanket EIP-3541 0xef-prefix deployment ban still applies uniformly; auth-written EIP-7702 designators continue to bypass it via the auth-processing write path, identical across all six.
last_update: 2026-05-08
builds_on: [44, 45, 74, 75, 82, 83, 144, 146, 148, 149]
eips: [EIP-3540, EIP-3541, EIP-3670, EIP-7692, EIP-7702]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v11.0.0-4-g3aaeae948
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee34
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 155: EOF activation versus EIP-7702 designator namespace

## Summary

Original framing: at Prague, EIP-3541 rejects all deployed runtime
code starting with `0xef`. EIP-7702 designators (`0xef0100 || target`)
bypass that ban because they are written by transaction-level auth
processing, not by `CREATE`/`CREATE2`. EOF (EIP-7692) is expected to
relax part of the `0xef` namespace for valid EOF containers
(`0xef00`-prefixed). The audit question was whether the post-EOF
namespace split preserves the EIP-7702 safety property and whether
all six clients agree on the boundary.

Finding: **EOF is not activated at any audited fork.** The six
clients' Prague → Osaka → BPO1..5 → Amsterdam fork lists contain no
`IsEofEnabled` flag, no EOF SpecId, no `0xef00`-magic constant in
production code paths. EOF source files exist only in test fixtures
(geth's `cmd/evm/testdata/eof/*`) and historical changelogs (besu,
revm). The hypothesised namespace conflict is therefore dormant in
the audited fork range, and the only `0xef` deployment rule in
scope is the blanket EIP-3541 ban — uniformly enforced.

## Question

When EOF activates, can any client create or execute runtime
bytecode that one implementation interprets as an EIP-7702
designator while another interprets it as an EOF container or
ordinary contract code?

Reframed for the audited forks: in the absence of EOF, are the
deployment-time and dispatch-time `0xef`-namespace rules uniform
across all six clients at Amsterdam?

## Hypotheses

- **H1.** All six continue rejecting deployed runtime code starting
  with `0xef0100` (and any `0xef`-prefix) post-EOF activation. At
  Amsterdam (no EOF), EIP-3541 still rejects all `0xef`-prefixed
  runtime uniformly.
- **H2.** All six accept exactly the same valid EOF container
  headers at the activation fork. **Dormant** — no activation in
  scope.
- **H3.** All six reject malformed EOF containers before code
  deposit, leaving `CREATE`/`CREATE2` soft-failure behavior
  uniform. **Dormant** — no activation in scope.
- **H4.** EIP-7702 designator code written by auth processing is
  never routed through deployment validation
  (`PrefixCodeRule` / `IsEip3541Enabled` / `process_create_message`
  prefix check). Auth processing writes directly to state.
- **H5.** CALL dispatch never treats a valid EOF contract as a 7702
  designator, and never treats a 7702 designator as deployable EOF
  code. **Dormant** half (no EOF) — but the active half (CALL never
  treats arbitrary `0xef`-bytecode as a 7702 designator unless it
  matches the canonical 23-byte `0xef0100 || addr` form) is covered
  by items #44/#45/#82/#83.

## Findings

The audited fork range is EOF-free in every implementation: no
client has `IsEofEnabled`/`Eip7692Enabled` in any spec, no EOF
SpecId, no `0xef00` magic in production code paths. EOF source
files exist only in test data and historical changelogs. EIP-3541
remains the sole deployment-time `0xef` rule, uniformly enforced.
EIP-7702 designator code is written by auth processing direct to
state, bypassing the deployment gate in all six clients (covered
in items #143/#144 and prior).

### geth

EOF activation: none. `params/config.go` chain config exposes
`IsLondon`, `IsShanghai`, `IsCancun`, `IsPrague`, `IsOsaka`,
`IsAmsterdam` — no `IsEof`. EOF appears only under
`cmd/evm/testdata/eof/*` (test corpora) and `runtime_test.go`.

EIP-3541 deploy-time gate at `core/vm/evm.go:599-602`:

```go
// Reject code starting with 0xEF if EIP-3541 is enabled.
if len(ret) >= 1 && ret[0] == 0xEF && evm.chainRules.IsLondon {
    return ret, ErrInvalidCode
}
```

Unconditional on first-byte == `0xEF`; the `0xef0100` shape is
rejected the same way as `0xef`/`0xef02`/etc.

EIP-7702 designator install: `core/state_transition.go` auth
processing calls `state.SetCode(authority, ...)` directly with the
canonical `0xef0100 || addr` bytes (covered in #82/#83/#144). No
`process_create_message` call site, no `PrefixCodeRule`
consultation.

CALL dispatch: 23-byte exact-match designator detection (covered
in #82/#83/#146). Anything else `0xef`-prefixed is treated as
legacy code — unreachable post-London because of the deploy gate
above, except via genesis pre-allocation.

Verdicts: H1 ✓, H4 ✓, H5 active half ✓; H2/H3/H5-dormant N/A.

### besu

EOF activation: none. `evm/.../contractvalidation/` contains
`PrefixCodeRule.java`, `MaxCodeSizeRule.java`,
`ContractValidationRule.java` — no `EOFContainerValidationRule`.
Registered for forks ≥ London in `MainnetProtocolSpecs`. (besu had
an EOF prototype on earlier release branches, archived in
`docs/CHANGELOG_ARCHIVE.md`; not present in the audited checkout.)

EIP-3541 gate at `PrefixCodeRule.java:43-45`:

```java
if (!contractCode.isEmpty() && contractCode.get(0) == FORMAT_RESERVED) {
    // FORMAT_RESERVED = (byte) 0xEF
    return Optional.of(ExceptionalHaltReason.INVALID_CODE);
}
```

EIP-7702 designator install:
`CodeDelegationProcessor.processCodeDelegation` (covered in #143)
calls `worldUpdater.set` to install the designator — does not go
through `ContractCreationProcessor`, so `PrefixCodeRule` is never
consulted.

CALL dispatch: 23-byte exact-match in
`org.hyperledger.besu.evm.code.CodeDelegationHelper`
(prior items).

Verdicts: H1 ✓, H4 ✓, H5 active half ✓.

### erigon

EOF activation: none. No `IsEof` in `execution/protocol/rules/` or
`execution/chain/`. No `*eof*` source files in `execution/`.

EIP-3541 gate at `execution/vm/evm.go:616-619`:

```go
// Reject code starting with 0xEF if EIP-3541 is enabled.
if err == nil && evm.chainRules.IsLondon && len(ret) >= 1 && ret[0] == 0xEF {
    err = ErrInvalidCode
}
```

Byte-for-byte equivalent to geth.

EIP-7702 designator install: erigon's auth processor (covered in
#143) writes via `IntraBlockState.SetCode` directly — no CREATE
path involvement.

CALL dispatch: 23-byte exact-match designator detection mirroring
geth (prior items).

Verdicts: H1 ✓, H4 ✓, H5 active half ✓.

### revm

EOF activation: none. `crates/primitives/src/hardfork.rs:15-80`
enumerates `SpecId` from FRONTIER through `AMSTERDAM` (the `NEXT`
marker). No EOF SpecId. `crates/interpreter/CHANGELOG.md`
documents the prior EOF removal; current `crates/interpreter` has
no `Eof*` types beyond a single dormant enum variant. No `0xef00`
magic constant in production paths.

EIP-3541 deploy gate: enforced post-deploy in handler code paths
parallel to geth's (`evm.go:599-602`-equivalent). Additionally
revm's bytecode decoder
(`Bytecode::new_raw_checked` /`Bytecode::new_raw`) treats malformed
`0xef01...` shapes (length ≠ 23 or version byte ≠ `0x00`) as decode
errors at state-load time — covered as a custom-chain split in
items #44/#45 (`splits: [reth]`). At Amsterdam mainnet the split
is unreachable because EIP-3541 prevents any `0xef`-prefixed
runtime from being deployed post-London.

EIP-7702 designator install: alloy's `apply_auth_list` calls into
`Journal::set_code` to install the canonical designator (covered
in prior items). No CREATE path involvement.

CALL dispatch: bytecode decoder enforces canonical shape at
load-time, so any non-canonical `0xef01...` never even
materialises in revm's `Bytecode` view of state — diverges from
the other five at the `Bytecode` layer (#44).

Verdicts: H1 ✓ (with #44 split documented), H4 ✓, H5 active half ✓
(Amsterdam-reachable behaviour matches the others; #44 split is
not Amsterdam-reachable on mainnet).

### ethrex

EOF activation: none. `crates/vm/levm/src/constants.rs:37-38`
defines

```rust
// https://eips.ethereum.org/EIPS/eip-3541
pub const EOF_PREFIX: u8 = 0xef;
```

named `EOF_PREFIX` but used only by the EIP-3541 deploy gate. No
EOF container parser, no `0xef00` magic, no EOF SpecId equivalent.

EIP-3541 gate at `crates/vm/levm/src/execution_handlers.rs:167-170`:

```rust
// 1. If the first byte of code is 0xEF
if code.first().is_some_and(|v| v == &EOF_PREFIX) {
    return Err(ExceptionalHalt::InvalidContractPrefix.into());
}
```

Not gated on a fork flag — LEVM is London-onwards by construction.

EIP-7702 designator install: `eip7702_set_access_code` (covered
in #143) writes the 23-byte designator via account update —
bypasses the contract creation path.

CALL dispatch: 23-byte exact-match
(`crates/vm/levm/src/utils.rs` constants
`SET_CODE_DELEGATION_BYTES = [0xef, 0x01, 0x00]`).

Verdicts: H1 ✓, H4 ✓, H5 active half ✓.

### nethermind

EOF activation: none. `IReleaseSpec.cs` has 97 `IsEip*` flags;
surveying them yields no `IsEofEnabled` / `IsEip7692Enabled` /
similar. `src/Nethermind/Nethermind.Specs/Forks/` enumerates
`18_Prague.cs`, `19_Osaka.cs`, `20_BPO1.cs` … `24_BPO5.cs`,
`25_Amsterdam.cs` — no EOF fork.

EIP-3541 gate at
`src/Nethermind/Nethermind.Evm/CodeDepositHandler.cs:12,51-52`:

```csharp
private const byte InvalidStartingCodeByte = 0xEF;
...
public static bool CodeIsValid(IReleaseSpec spec, ReadOnlyMemory<byte> code)
    => !spec.IsEip3541Enabled || !code.StartsWith(InvalidStartingCodeByte);
```

EIP-7702 designator install: covered in #143 via
`AuthorizationTuple` processing in
`Nethermind.Evm/TransactionProcessing/`; writes via
`WorldState.InsertCode` direct — no
`InstructionCreate`/`InstructionCreate2` path, so
`CodeDepositHandler.CodeIsValid` is not consulted.

CALL dispatch: 23-byte exact-match in
`Nethermind.Evm/CodeInfoRepository` delegation resolution.

Verdicts: H1 ✓, H4 ✓, H5 active half ✓.

## Cross-reference table

| Surface | At Amsterdam | At hypothetical EOF fork |
|---|---|---|
| Deployment of `0xef..` runtime | rejected by all six (EIP-3541) | unknown — would depend on EOF spec |
| Deployment of valid EOF container | rejected by all six (EIP-3541) | dormant — no activation |
| EIP-7702 auth-installed `0xef0100\|\|addr` | accepted by all six (bypasses CREATE) | dormant |
| CALL on canonical 23-byte `0xef0100\|\|addr` | resolves as 7702 delegation in all six | dormant |
| CALL on malformed `0xef01...` (≠ 23 bytes / ≠ `0xef0100`) | five clients: legacy code (no callable code post-London on mainnet); revm/reth: refuses to load (#44 split) | dormant |

| Prior coverage | Item | Status |
|---|---|---|
| Raw `0xef01` bytecode classification | #44 | final, custom-chain split (revm/reth stricter) |
| Tx-level consequence of #44 | #45 | final, custom-chain split |
| EIP-3541 deploy-ban | #148 | covered |
| CALL/CODE behavior under 7702 | #82, #83, #146 | covered |
| CREATE/CREATE2 collision with 7702 | #144, #149 | covered |
| EOF-era namespace split | this item | dormant |

## Empirical tests

- **F1 (active)**: at Amsterdam, `CREATE` returning a runtime
  starting with `0xef`. Expected: all six reject as
  `INVALID_CODE` / `ErrInvalidCode` / `InvalidContractPrefix` /
  `INVALID_CODE`. Already covered by EEST EIP-3541 fixtures and
  by item #148; no new run needed.
- **F2 (dormant)**: at the EOF activation fork, valid EOF
  container deployment. **Not testable** — no activation in
  scope.
- **F3 (dormant)**: at the EOF activation fork, deployment of
  `0xef0100 || target`. **Not testable**.
- **F4 (dormant)**: malformed EOF headers near `0xef00` /
  `0xef01` boundaries. **Not testable**.
- **F5 (active)**: account set by EIP-7702 auth to the canonical
  `0xef0100 || target`, then `CALL` under Amsterdam rules.
  Expected: all six resolve as 7702 delegation. Covered by EEST
  EIP-7702 fixtures and items #82/#83/#146.

## Conclusion

The original framing of #155 assumed an EOF activation in scope.
There is none in any of the six clients at any audited fork
(Prague through Amsterdam). EOF source files exist only in test
data and historical changelogs.

In the active scope, every `0xef`-namespace rule is uniform:

- EIP-3541 rejects all `0xef`-prefixed runtime at deployment in
  all six (geth/erigon `chainRules.IsLondon`, besu `PrefixCodeRule`,
  nethermind `IsEip3541Enabled`, ethrex unconditional, revm with the
  additional pre-deploy `0xef01...` strictness covered separately
  by #44/#45 as a custom-chain split).
- EIP-7702 auth processing writes the canonical 23-byte
  designator directly to state, bypassing the deployment gate in
  all six. This is by design and the design is identical across
  implementations.
- CALL dispatch only resolves a designator when the bytecode
  matches exactly: `0xef0100 || 20-byte address`, total 23 bytes.
  Five clients treat any other `0xef`-prefix at the CALL site as
  legacy code (which is unreachable on Amsterdam mainnet because
  EIP-3541 prevents fresh deployment); revm/reth refuses to load
  such state at all — split tracked in #44.

Closing this item at `status: final`,
`impact: none`. The dormant half (H2/H3/H5-dormant) should be
revisited if and when EOF lands in a future fork; until then,
the audit question reduces to the already-tracked items
#44/#45/#82/#83/#143/#144/#148/#149.

## Empirical anchor (geth, Amsterdam, runtime)

`items/155/probe/check_eof_namespace_dormant.go` exercises the
active scope of this audit at Amsterdam (`PragueTime = 0`,
`AmsterdamTime = 0`). 20/20 checks pass against
`v1.17.2-107-gefd6cdcff`.

Run from the geth vendor directory:

```
cd vendor/go-ethereum && go run ../../items/155/probe/check_eof_namespace_dormant.go
```

| # | Surface | Verifies | Result |
|---|---|---|---|
| Structural | `params.ChainConfig` reflection | no method or field name contains `eof` or `eip7692` (the dormant-half headline) | ✓ |
| F1 active | `CREATE` returning `0xef00..` (EOF magic shape) | `vm.ErrInvalidCode` ("invalid code: must not begin with 0xef") — EIP-3541 not relaxed by EOF | ✓ |
| F1 active | `CREATE` returning `0xef0100\|\|target` (designator-shaped) | `vm.ErrInvalidCode` — same blanket ban applies | ✓ |
| `ParseDelegation` | unit checks | accepts canonical 23-byte; rejects 22-byte short, wrong version `0xef0102`, EOF-magic-shape `0xef0000`, single byte | ✓ |
| F5 active | A auth-set to canonical `0xef0100\|\|target`; `CALL A` | resolves to target's code; inner CALL returns 1 (designation works at Amsterdam) | ✓ |
| Malformed-1 | A.code = `0xef0100 \|\| 19-byte` (22 total) | `ParseDelegation` fails → A.code runs raw → `0xef` opcode is INVALID → frame aborts → success flag = 0 | ✓ |
| Malformed-2 | A.code = `0xef0102 \|\| 20-byte` (wrong version byte) | same — not recognised as designator, INVALID opcode | ✓ |
| Malformed-3 | A.code = `0xef00..`-prefixed (EOF magic shape) | same — EOF magic is *not* parsed as anything special; just an INVALID opcode at Amsterdam | ✓ |
| Malformed-4 | A.code = single `0xef` byte | same — single-byte 0xef hits INVALID | ✓ |
| Malformed-5 | A.code = `0xef0100 \|\| 21-byte` (24 total, too long) | same — 23-byte exact-match required | ✓ |

The headline finding has two parts:

1. **Structural**: `params.ChainConfig`'s reflection surface
   has no EOF or EIP-7692 method or field. EOF-related code
   exists only in `cmd/evm/testdata/eof/*` and historical test
   fixtures — never reached by mainnet / Amsterdam dispatch.

2. **Behavioral**: at Amsterdam, EIP-3541 still rejects
   any `0xef`-prefixed CREATE (F1), and `ParseDelegation`'s
   `len == 23 && hasPrefix(0xef, 0x01, 0x00)` strict match in
   `core/types/tx_setcode.go:38` is the *only* path that treats
   `0xef`-prefixed bytes as something other than legacy code.
   Five malformed shapes (short, wrong-version, EOF-magic,
   single-byte, too-long) all fall through to the legacy-code
   branch where `0xef` is INVALID — the inner CALL returns
   success flag 0 in every case.

This empirically establishes that EOF's would-be `0xef00`
namespace is not carved out at Amsterdam, that the EIP-7702
designator namespace is exactly the canonical 23-byte form, and
that the only `0xef`-stored-code path that survives is the one
auth processing writes via `state.SetCode` (per item #148).
H1, H4, and the active half of H5 confirmed in geth.

H2, H3, and the dormant half of H5 require an EOF activation
to test; none exists in the audited fork range. Source-level
review across besu (`PrefixCodeRule.java:43-45`), erigon
(`evm.go:616-619`), revm (`Bytecode::new_raw_checked`), ethrex
(`execution_handlers.rs:167-170`), and nethermind
(`CodeDepositHandler.cs:51-52`) shows the same blanket
`0xef`-prefix deployment rejection — six-way uniform on the
active surface.
