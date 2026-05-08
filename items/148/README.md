---
status: final
impact: none
last_update: 2026-05-08
builds_on: [44, 45, 79, 144]
eips: [EIP-3541, EIP-7702]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 148: EIP-3541 (London) reservation vs EIP-7702 (Prague) designator coexistence at Prague

## Summary

EIP-3541 (London, 2021) rejects deploying any runtime bytecode
whose first byte is `0xEF`. EIP-7702 (Prague, 2025) introduces
delegation designators of the form `0xef0100 || target` (23
bytes). The two appear to conflict — but they don't, by design:

- **EIP-3541** gates the **CREATE / CREATE2 deployment path**
  (constructor return → state).
- **EIP-7702** writes designators via a **separate state-write
  path** (auth processing → `SetCode`), bypassing EIP-3541
  entirely.

A divergence — e.g., a client that relaxed EIP-3541 to allow
`0xef0100`-prefixed CREATE-deployment "to support EIP-7702" —
would let an attacker deploy a *contract* whose code looks like
a delegation designator and forge the EIP-7702 dispatch path
without an authority signature. This would be a complete
**EIP-7702 security model bypass**.

All six audited clients (Fusaka checkouts) enforce the
first-byte `0xEF` rejection at deployment uniformly, with no
special-casing for `0xef01` or `0xef0100`. The auth-processing
state write is a separate code path that doesn't go through the
deployment validator. Hypothesis disconfirmed.

## Question

Two reservation rules sit on the same byte prefix:

- **EIP-3541** (London, 2021): the runtime bytecode that a
  CREATE / CREATE2 constructor returns must **not** begin with
  `0xEF`. Originally motivated by the EOF (EIP-3540) family
  reserving `0xEF` as a magic prefix.
- **EIP-7702** (Prague, 2025): each authorized EOA's stored
  code becomes the 23-byte designator `0xef0100 || target`.

The composition question:

> Given that the only mechanism for state writing the bytes
> `0xef0100 || target` is supposed to be EIP-7702 auth
> processing, is the deployment path correctly closed off?
> Specifically: at Prague, can `CREATE` / `CREATE2` produce
> `0xef0100`-prefixed code in any client?

If any client relaxed EIP-3541 to allow `0xef0100`-prefixed
CREATE deployment, an attacker could deploy a contract `C`
whose stored code is `0xef0100 || target_of_attacker_choice`.
Then:

- `EXTCODESIZE(C) = 23` → looks like a delegated EOA.
- `CALL C` → the dispatcher's delegation-resolver follows
  `0xef0100 || target` → executes `target`'s code with `C` as
  the calling context.
- The attacker has effectively **forged a delegation without
  an authority signature** — the security model of EIP-7702
  collapses.

The research question covers (a) whether EIP-3541 still applies
at Prague, (b) the granularity of the check (first-byte vs
three-byte vs full-designator-pattern), (c) whether auth
processing bypasses the check (it must, otherwise EIP-7702
itself can't deploy designators), and (d) the absence of any
"EIP-3541 relaxation for designator-shaped bytes" patches.

Consensus relevance: a divergence here would split state on the
first attempted designator-spoof attack — and silently undermine
EIP-7702's security model on the divergent client.

## Hypotheses

- **H1.** All six enforce EIP-3541 at Prague: first-byte `0xEF`
  rejection in CREATE / CREATE2 deployment.
- **H2.** The check is "first byte equals `0xEF`", **not** a
  more specific "first three bytes equal `0xef0100`". I.e.,
  even valid-looking designator bytes deployed via CREATE are
  rejected.
- **H3.** EIP-7702 SetCode operations write designators through
  a different code path (auth processing → `SetCode`),
  bypassing the deployment-time EIP-3541 check.
- **H4.** No client added a Prague-era "relaxation" of EIP-3541
  to allow designator-shaped CREATE deployment.

## Findings

### geth

`core/vm/evm.go:599-602`:

```go
// Reject code starting with 0xEF if EIP-3541 is enabled.
if len(ret) >= 1 && ret[0] == 0xEF && evm.chainRules.IsLondon {
    return ret, ErrInvalidCode
}
```

Error declaration at `core/vm/errors.go:39`:

```go
ErrInvalidCode = errors.New("invalid code: must not begin with 0xef")
```

First-byte-only check, London-gated. **All** `0xEF`-prefixed
runtime code is rejected at deployment — including
`0xef0100`-prefixed designator-shaped bytes. ✓ H1, H2, H4.

H3: auth processing in geth uses `st.state.SetCode(authority,
designator)` directly (item #145 audited the path) — never
routes through the constructor-return path that hits this
EIP-3541 check.

### besu

`evm/.../contractvalidation/PrefixCodeRule.java:28-49`:

```java
public class PrefixCodeRule implements ContractValidationRule {

    private static final byte FORMAT_RESERVED = (byte) 0xEF;

    @Override
    // As per https://eips.ethereum.org/EIPS/eip-3541
    public Optional<ExceptionalHaltReason> validate(
        final Bytes contractCode, final MessageFrame frame, final EVM evm) {
        if (!contractCode.isEmpty() && contractCode.get(0) == FORMAT_RESERVED) {
            LOG.trace("Contract creation error: code cannot start with {}", FORMAT_RESERVED);
            return Optional.of(ExceptionalHaltReason.INVALID_CODE);
        } else {
            return Optional.empty();
        }
    }
}
```

Identical first-byte check via the `ContractValidationRule`
plug-in. The rule is registered for post-London protocol specs.
Auth processing (`CodeDelegationProcessor`) writes designators
via `worldUpdater.getAccount(authority).setCode(designator)` —
never invokes `PrefixCodeRule`. ✓ H1, H2, H3, H4.

### erigon

`execution/vm/evm.go:616-619`:

```go
// Reject code starting with 0xEF if EIP-3541 is enabled.
if err == nil && evm.chainRules.IsLondon && len(ret) >= 1 && ret[0] == 0xEF {
    err = ErrInvalidCode
}
```

Identical first-byte check, London-gated. Auth processing in
erigon writes designators via `st.state.SetCode` (per item
#145's audit at `txn_executor.go:735-755`) — separate code
path, no EIP-3541 check. ✓ H1, H2, H3, H4.

### revm

`crates/handler/src/frame.rs:601-609`:

```rust
// EIP-3541: Reject new contract code starting with the 0xEF byte
if !is_eip3541_disabled
    && spec_id.is_enabled_in(LONDON)
    && interpreter_result.output.first() == Some(&0xEF)
{
    journal.checkpoint_revert(checkpoint);
    interpreter_result.result = InstructionResult::CreateContractStartingWithEF;
    return;
}
```

First-byte check, London-gated, with a `is_eip3541_disabled`
escape hatch (off for mainnet; only used in private-chain or
test configurations). Auth processing in revm uses
`authority_acc.delegate(authorization.address())` (item #145)
which writes the designator through the journal, not through
the deployment path. ✓ H1, H2, H3, H4.

### ethrex

`crates/vm/levm/src/execution_handlers.rs:167-170`:

```rust
// 1. If the first byte of code is 0xEF
if code.first().is_some_and(|v| v == &EOF_PREFIX) {
    return Err(ExceptionalHalt::InvalidContractPrefix.into());
}
```

`crates/vm/levm/src/constants.rs:38`:

```rust
pub const EOF_PREFIX: u8 = 0xef;
```

Constant named `EOF_PREFIX` reflects the original EIP-3540
motivation. First-byte check via slice `.first()`. Auth
processing in ethrex writes designators directly via
`db.get_account_mut(authority).delegate(...)` (item #145) —
separate path. ✓ H1, H2, H3, H4.

### nethermind

`Nethermind.Evm/CodeDepositHandler.cs:12, 51-52`:

```csharp
private const byte InvalidStartingCodeByte = 0xEF;

public static bool CodeIsValid(IReleaseSpec spec, ReadOnlyMemory<byte> code)
    => !spec.IsEip3541Enabled || !code.StartsWith(InvalidStartingCodeByte);
```

Spec-gated via `IsEip3541Enabled` (true for London+, including
Prague). `StartsWith(0xEF)` — first byte only. Auth processing
in nethermind writes designators via `WorldState.InsertCode`
in `TransactionProcessor.cs`'s `ProcessDelegations` (item #145)
— separate path. ✓ H1, H2, H3, H4.

## Cross-reference table

| Client | Location | Check | Gating | Reject byte | Auth-processing bypass path |
|---|---|---|---|---|---|
| geth       | `core/vm/evm.go:599-602` | `ret[0] == 0xEF` | `IsLondon` | 0xEF (any) | `st.state.SetCode` in `applyAuthorization` |
| besu       | `PrefixCodeRule.java:43` | `contractCode.get(0) == 0xEF` | post-London `ContractValidationRule` registration | 0xEF | `worldUpdater.getAccount(...).setCode(...)` in `CodeDelegationProcessor` |
| erigon     | `execution/vm/evm.go:616-619` | `ret[0] == 0xEF` | `IsLondon` | 0xEF | `st.state.SetCode` in `verifyAuthorities` |
| revm       | `crates/handler/src/frame.rs:601-609` | `output.first() == Some(&0xEF)` | `LONDON` (with `is_eip3541_disabled` escape for non-mainnet) | 0xEF | `journal.delegate(...)` in `apply_auth_list` |
| ethrex     | `execution_handlers.rs:167-170` | `code.first() == &EOF_PREFIX` | implicit (post-London path) | 0xEF | `db.get_account_mut(...).delegate(...)` in `eip7702_set_access_code` |
| nethermind | `CodeDepositHandler.cs:51-52` | `code.StartsWith(0xEF)` | `IsEip3541Enabled` | 0xEF | `WorldState.InsertCode` in `ProcessDelegations` |

All six implement the **same blanket first-byte check** at
deployment, with **no special-casing** for `0xef01` or
`0xef0100`. Each carries a separate auth-processing code path
that writes designators directly to state, bypassing the
deployment validator entirely.

### The attack scenario blocked

Without the EIP-3541 deployment check, the following attack
would work:

1. Attacker writes a constructor that returns exactly `0xef0100
   || target_of_choice` (23 bytes).
2. Deploy via `CREATE` (or `CREATE2` to a chosen address). The
   contract's stored code is the designator-shaped bytes.
3. `EXTCODESIZE(contract) = 23` → indistinguishable from a
   delegated EOA via the EIP-7702 EXTCODE* surface (item #79).
4. `CALL contract` → the dispatcher's delegation resolver sees
   `0xef0100`, follows to `target_of_choice`, runs that code
   with the contract address as the caller context.
5. The attacker has just **forged a delegation without an
   authority signature**.

With the EIP-3541 check (uniform across all six clients):
step 2 fails — `CREATE` reverts with `ErrInvalidCode` /
`INVALID_CODE` / `InvalidContractPrefix` /
`CreateContractStartingWithEF`. The contract is never created
with designator-shaped code. Subsequent `EXTCODE*` and `CALL`
operations on the address see the empty state (failed
deployment).

This is the **canonical defense-in-depth** for EIP-7702: the
EIP-3541 check (which predates EIP-7702 by **four years**)
provides exact protection without either EIP referencing the
other in its enforcement logic.

### Architecturally elegant composition

EIP-7702's design relies on the implicit fact that no contract
can ever have `0xef`-prefixed code on a post-London chain. The
designator format is therefore a *unique fingerprint* —
observing `0xef0100`-prefixed bytes via `EXTCODE*` is sufficient
proof that the address is a delegated EOA, not a contract with
spoofed bytecode. EIP-7702 didn't need to add any new check; it
relies on the pre-existing EIP-3541 reservation.

The two paths cleanly compose:

- **CREATE / CREATE2 path**: gated by EIP-3541's first-byte
  check. Deployment of `0xef`-prefixed code is impossible.
- **Auth processing path**: writes designators directly via
  state-level `SetCode` / `delegate` / `InsertCode`. Doesn't
  invoke the deployment validator.

The two paths are architecturally disjoint in every client.

### Cross-cuts with prior audits

- **Item #79 (EXTCODE* on delegated)**: confirmed `EXTCODE*`
  surfaces the 23-byte designator. The fact that an attacker
  cannot deploy `0xef`-prefixed code via CREATE (this audit)
  means observing `0xef0100`-prefixed bytes is conclusive
  evidence of a delegated EOA — no contract can spoof this.
- **Item #82 (delegation cycles A→B→A)**: both `A`'s and `B`'s
  designators are written via auth processing, both bypass
  EIP-3541. The cycle is detectable but harmless because the
  delegation resolver only follows one hop (item #146).
- **Item #144 (CREATE2 collision check)**: even an attacker
  who tries to `CREATE2` to a delegated EOA's address fails at
  the EIP-684 collision check **before** the EIP-3541 check
  fires (since the address has non-zero nonce / non-empty
  code). The two checks form a defense ladder:
  1. **EIP-684 collision** — fires first if the target address
     is occupied by a delegated EOA.
  2. **EIP-3541 first-byte** — fires if the target address is
     fresh but the constructor returns `0xEF`-prefixed code.
  3. **EIP-170 max-code-size** — well beyond the 23-byte
     designator and irrelevant for this attack class.
- **Items #44 / #45 (raw bytecode `0xef01` family)**: those
  audits covered pre-Prague concerns about transaction
  validation when an account's stored code starts with `0xef01`
  in synthetic state. This audit (#148) confirms that at
  Prague, the deployment-path enforcement is uniform and the
  only legitimate source of `0xef`-prefixed stored code is
  EIP-7702 auth processing.

## Empirical tests

### F1 — Mainline canonical

- **F1.1** *(priority — `CREATE` returning `0xef0100`-prefixed
  code)*.
  - **Pre-state:** Sender with gas; deployer contract with a
    constructor that returns `0xef0100 || any_address` (23
    bytes).
  - **Trigger:** Invoke the constructor.
  - **Per-client expected outcome:** All six fail with
    `ErrInvalidCode` / `INVALID_CODE` /
    `InvalidContractPrefix` / `CreateContractStartingWithEF`
    (per-client error name). The address has empty state
    after the failed deployment.
  - **Divergence claim:** none expected.

- **F1.2** *(priority — `CREATE2` returning `0xef0100`-prefixed
  code)*. Same as F1.1 with `CREATE2` and a chosen salt. All
  six reject.

- **F1.3** *(`CREATE` returning `0xef00`-prefixed code, the
  EOF magic)*. All six reject — the first-byte check catches
  every `0xEF` prefix, regardless of the second byte.

- **F1.4** *(`CREATE` returning code starting with a
  non-`0xEF` byte, e.g. `0x60 …`)*. Standard deployment. All
  six accept.

### F2 — Adversarial probes

- **F2.1** *(priority — designator-spoof attack)*.
  - **Pre-state:** Attacker has a target `T` they want to
    "delegate" to without `T`'s consent.
  - **Trigger:** Deploy a contract `C` whose constructor
    returns `0xef0100 || T`.
  - **Per-client expected outcome:** Deployment fails. `C` has
    empty code. `CALL C` returns empty (no delegation
    resolution). Attack neutralised.
  - **Divergence claim:** none expected — the canonical
    cross-class verification of #148 + #79 + #146 + #147.

- **F2.2** *(priority — `CREATE2` to an address that's already
  a delegated EOA)*.
  - **Pre-state:** EOA `A` is delegated to `T` (auth applied).
  - **Trigger:** Constructor returns `0xef0100 || other_target`;
    `CREATE2` salt computed to derive address `A`.
  - **Per-client expected outcome:** Fails at the EIP-684
    collision check **first** (item #144), not at EIP-3541.
    The error is `ContractAddressCollision` (or equivalent),
    not `ErrInvalidCode`. Verifies the defense-ladder ordering.
  - **Divergence claim:** none expected.

- **F2.3** *(`CREATE` returning empty bytecode)*. No first byte
  to check. All six accept; contract has empty code.

- **F2.4** *(`CREATE` returning a single byte `0xEF`)*. Edge
  case. The first-byte check still fires. All six reject.

### F3 — Cross-fork

- **F3.1** *(`CREATE` returning `0xEF`-prefixed code at
  pre-London block)*. EIP-3541 inactive. All six accept
  (legacy deployment behaviour). Verifies the fork-gating is
  preserved on Prague checkouts and didn't accidentally drift
  earlier or later.

## Conclusion

**Hypothesis disconfirmed across H1–H4.** All six clients
implement EIP-3541 (London) uniformly: first-byte `0xEF`
rejection at deployment, regardless of whether the bytes look
like a valid EIP-7702 designator (`0xef0100 …`). The auth-
processing path that writes designators is architecturally
disjoint — it goes through `SetCode` / `delegate` /
`InsertCode` directly, bypassing the deployment validator.

The composition is elegant: an EIP from 2021 (London) provides
exact defense-in-depth for an EIP from 2025 (Prague), without
either EIP referencing the other in its enforcement logic. The
designator-spoof attack — deploy a contract whose code looks
like a delegation designator and forge the EIP-7702 dispatch
without an authority signature — is blocked at the deployment
step on every client.

Cross-cuts with #44/#45 (raw bytecode `0xef01` family), #79
(`EXTCODE*` on delegated), #144 (CREATE2 collision check), and
#146 (`CODE*`/`EXTCODE*` asymmetry) are all consistent. The
defense ladder for the designator-spoof class — EIP-684
collision → EIP-3541 first-byte → EIP-170 size — is uniformly
implemented in the same order across all six clients.

No code changes warranted. F2.1 (designator-spoof attack) is
the canonical end-to-end verification — confirms that EIP-3541
+ EIP-7702's architecturally-disjoint paths compose without
opening a security gap. F2.2 (`CREATE2` collision before
EIP-3541) verifies the defense-ladder ordering.

## Empirical anchor (geth, Prague, runtime)

`items/148/probe/check_eip3541_designator.go` exercises the
EIP-3541 ↔ EIP-7702 composition end-to-end against geth
`v1.17.2-107-gefd6cdcff`. Eight scenarios, 17/17 checks pass.

Run from the geth vendor directory:

```
cd vendor/go-ethereum && go run ../../items/148/probe/check_eip3541_designator.go
```

| # | Scenario | Path | Expected | Result |
|---|---|---|---|---|
| F1.1 | `CREATE` returning `0xef0100\|\|target` | deployment | `ErrInvalidCode`; address empty | ✓ "invalid code: must not begin with 0xef" |
| F1.3 | `CREATE` returning `0xef00..` (EOF magic) | deployment | `ErrInvalidCode` | ✓ |
| F2.4 | `CREATE` returning single `0xEF` byte | deployment | `ErrInvalidCode` | ✓ |
| F1.4 | `CREATE` returning normal `0x60..` code | deployment | success; code stored verbatim | ✓ |
| F2.3 | `CREATE` returning empty runtime | deployment | success; empty code | ✓ |
| F2.1 | designator-spoof end-to-end | deployment + CALL | deploy fails; CALL to address returns zeros (no spoofed delegation) | ✓ |
| H3 | `state.SetCode(A, designator)` (auth-processing surrogate) | state-write | bypasses EIP-3541; CALL A resolves designation; victim's 0xDEADBEEF surfaces | ✓ |
| F3.1 | pre-London config: `CREATE` returning designator-shaped runtime | deployment | accepted (legacy); code stored verbatim | ✓ |

The two contrasting scenarios (F2.1 vs H3) form the headline:
**identical 23-byte `0xef0100||target` payload** — going through
`CREATE` is rejected with `ErrInvalidCode`, going through
`state.SetCode` (the path auth-processing uses) succeeds and
yields full EIP-7702 delegation semantics. F2.1's victim contract
at `target` returns `0xDEADBEEF` if invoked; with the failed
deployment the return buffer is all zeros (no delegation), with
the planted designator the return buffer carries `0xDEADBEEF`
(delegation resolved). The two code paths are architecturally
disjoint in geth — confirming the source-level review.

F3.1 is the cross-fork sanity check: under a config with
`LondonBlock` deferred, the same `CREATE` of designator-shaped
runtime succeeds. This proves the rejection in F1.1–F1.3/F2.4
is gated by London (not by some non-fork condition that would
silently regress).

H1–H4 confirmed empirically in geth. The source-level review
in *Findings* shows the other five clients carry the same
first-byte `0xEF` rejection at deployment + a separate auth-
processing path that bypasses the validator — six-way uniform.
