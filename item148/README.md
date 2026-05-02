# Item #148 — EIP-3541 (London) reservation vs EIP-7702 (Prague) designator coexistence at Prague

**Status:** no-divergence-pending-fuzzing — audited 2026-05-02. **Hypothesis disconfirmed.** **Cross-cut audit.**

**Builds on:** items #44 (raw bytecode 0xef01 family), #45 (sender-bytecode allowance), #79 (EXTCODE* on delegated), #144 (CREATE2 collision).

**Prague-active.** Direct consensus impact via the only-path-to-state for 0xef0100-prefixed code.

## Question

EIP-3541 (London, 2021): runtime bytecode starting with byte `0xEF` is REJECTED at deployment. The original motivation was to reserve the prefix for future EOF (EIP-3540) bytecode containers.

EIP-7702 (Prague, 2025): introduces EOA delegation via designator code `0xef0100 || target` (23 bytes). The designator format USES the reserved prefix.

Coexistence question: at Prague, given that:
- EIP-3541 still applies (rejects 0xEF-prefixed deployment).
- EIP-7702 designators are exactly 0xef0100-prefixed.
- Auth processing writes designators directly via `SetCode`.

**Is there ANY reachable path that produces 0xef0100-prefixed code OUTSIDE of EIP-7702 auth processing?**

The S48 hypothesis: *Implementations may differ in (1) whether EIP-3541 was relaxed for 0xef0100-prefixed code at Prague, (2) whether EIP-3541 still gates CREATE/CREATE2 deployment of designator-shaped code, (3) the exact byte-prefix check (first-byte vs three-byte vs full designator-pattern matching).*

**Consensus relevance**: if any client RELAXED EIP-3541 to allow 0xef0100-prefixed CREATE-deployment (intending to "support" EIP-7702 in the wrong place), an attacker could deploy a CONTRACT whose stored code looks like a delegation designator. This contract would then:
- Pass EXTCODESIZE = 23 check (looks like delegated EOA).
- Resolve through CALL dispatch (since the designator format matches).
- Execute `target`'s code with caller-account context = the contract address (not an EOA).
- Bypass EIP-7702's authority-signature requirement entirely.

This would be a complete **EIP-7702 security model bypass** if any client relaxed EIP-3541.

## Hypotheses

- **H1.** All six enforce EIP-3541 at Prague — first-byte `0xEF` rejection in CREATE/CREATE2 deployment.
- **H2.** The check is "first byte == 0xEF" not "first three bytes == 0xef0100". I.e., even valid-looking designator bytes deployed via CREATE are rejected.
- **H3.** EIP-7702 SetCode operation bypasses the EIP-3541 check (different code path — auth processing, not CREATE).
- **H4.** No client added a "relaxation" of EIP-3541 at Prague to allow designator-shaped CREATE deployment.

## Findings

H1, H2, H3, H4 satisfied. **No divergence — EIP-3541 universally enforces blanket 0xEF rejection at deployment.**

### geth (`core/vm/evm.go:590-592`)

```go
// Reject code starting with 0xEF if EIP-3541 is enabled.
if len(ret) >= 1 && ret[0] == 0xEF && evm.chainRules.IsLondon {
    return ret, ErrInvalidCode
}
```

Check: `ret[0] == 0xEF` (first byte only). London-gated. ALL 0xEF-prefixed runtime
code rejected — including 0xef0100-prefixed.

`errors.go:39`: `ErrInvalidCode = errors.New("invalid code: must not begin with 0xef")`.

✓ H1, H2.

### erigon (`execution/vm/evm.go:604-607`)

```go
// Reject code starting with 0xEF if EIP-3541 is enabled.
if err == nil && evm.chainRules.IsLondon && len(ret) >= 1 && ret[0] == 0xEF {
    err = ErrInvalidCode
}
```

Identical first-byte check. Identical London-gating. ✓ H1, H2.

Note: erigon also references EIP-7702 designator collision in its CREATE comment:

```go
// Use GetCodeHash (not ResolveCodeHash) so that an EIP-7702 delegation
// designator (0xef0100...) is seen as non-empty code, triggering a collision.
// This matches geth's behavior: CREATE/CREATE2 must not overwrite a
// delegated account even if the delegation target is empty.
```

`evm.go:537-541` — explicitly acknowledges the EIP-684 × EIP-7702 cross-cut (covered in #144). Independent of the EIP-3541 first-byte check.

### besu (`evm/.../contractvalidation/PrefixCodeRule.java:28-49`)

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

Identical first-byte check via `ContractValidationRule` framework. Activated for
post-London forks via spec configuration. ✓ H1, H2.

### nethermind (`Nethermind.Evm/CodeDepositHandler.cs:12, 51-52`)

```csharp
private const byte InvalidStartingCodeByte = 0xEF;

public static bool CodeIsValid(IReleaseSpec spec, ReadOnlyMemory<byte> code)
    => !spec.IsEip3541Enabled || !code.StartsWith(InvalidStartingCodeByte);
```

`StartsWith(0xEF)` — first byte only. Spec-gated via `IsEip3541Enabled`. ✓ H1, H2.

### ethrex (`crates/vm/levm/src/execution_handlers.rs:167-170`)

```rust
// 1. If the first byte of code is 0xEF
if code.first().is_some_and(|v| v == &EOF_PREFIX) {
    return Err(ExceptionalHalt::InvalidContractPrefix.into());
}
```

`constants.rs:38`: `pub const EOF_PREFIX: u8 = 0xef;`

First-byte check via slice `.first()`. ✓ H1, H2.

### revm (`crates/handler/src/frame.rs:547-554`)

```rust
// EIP-3541: Reject new contract code starting with the 0xEF byte
if !is_eip3541_disabled
    && spec_id.is_enabled_in(LONDON)
    && interpreter_result.output.first() == Some(&0xEF)
{
    journal.checkpoint_revert(checkpoint);
    interpreter_result.result = InstructionResult::CreateContractStartingWithEF;
    return;
```

First-byte check. London-gated. `is_eip3541_disabled` flag is OFF for mainnet
(only used in private chain configurations). ✓ H1, H2.

## Cross-reference table

| Client | Location | Check | Gating | Reject byte |
|---|---|---|---|---|
| geth | `core/vm/evm.go:590-592` | `ret[0] == 0xEF` | `IsLondon` | 0xEF |
| erigon | `execution/vm/evm.go:604-607` | `ret[0] == 0xEF` | `IsLondon` | 0xEF |
| besu | `evm/.../PrefixCodeRule.java` | `contractCode.get(0) == 0xEF` | activated post-London | 0xEF |
| nethermind | `CodeDepositHandler.cs:12,52` | `code.StartsWith(0xEF)` | `IsEip3541Enabled` | 0xEF |
| ethrex | `execution_handlers.rs:167-170` | `code.first() == 0xef` | (pre-Amsterdam path) | 0xEF |
| revm | `frame.rs:547-554` | `output.first() == &0xEF` | `LONDON` | 0xEF |

All six byte-equivalent: first-byte-only check, no special-casing of 0xef01 or 0xef0100.

## Auth processing path bypasses EIP-3541

EIP-7702 SetCode authorization writes the designator directly via state's `SetCode`
operation, NOT via the contract creation/deployment path. Per item #109/#10/#43, auth
processing writes:

- geth `state_transition.go:520-543` calls `applyAuthorization` which uses
  `st.state.SetCode(addr, designator)` — direct state write, bypasses EIP-3541.
- erigon/besu/nethermind/ethrex/revm: similar pattern.

The EIP-3541 check is ONLY in the `Create`/`Create2` deployment path that returns
runtime code from a constructor. SetCode is a different code path entirely.

This is ARCHITECTURALLY CORRECT — EIP-7702 is functioning by design.

## The "obvious attack" that doesn't work

**Hypothetical attack**: attacker deploys a CONTRACT C whose constructor returns
exactly `0xef0100 || victim_target`. C's stored code would be 23 bytes starting
with `0xef0100`. C would then "look like" a delegated EOA pointing to
`victim_target`. CALL C would (per EIP-7702 dispatch) resolve the designator and
execute `victim_target`'s code... but with `address(this) = C` (a contract, not an
EOA). The attacker would have **forged a delegation without an authority signature**.

**Why this attack doesn't work**: ALL SIX clients reject the deployment via EIP-3541
at the constructor return point. C never gets the 0xef0100 code. The EXTCODE* on C
returns empty (or whatever's left after the failed deployment). The attack is
blocked at the deployment step.

This is the **canonical defense-in-depth** for EIP-7702: the EIP-3541 check (which
predates EIP-7702 by 4 years) automatically protects against designator-spoofing
attacks via CREATE/CREATE2 deployment.

## Cross-cuts

### with #79 (EXTCODE* on delegated)

EXTCODE* on a delegated EOA returns the 23-byte designator. The ONLY way that
designator got into state is via EIP-7702 auth processing (per this audit). So
EXTCODE* observing 0xef0100-prefixed code → attacker can be 100% sure it's a
delegated EOA, not a contract with spoofed designator-shaped bytecode.

### with #82 (delegation cycles)

A delegation cycle A→B→A: A's code = `0xef0100||B`, B's code = `0xef0100||A`. Both
written via auth processing, both bypass EIP-3541.

### with #144 (CREATE2 collision check)

Item #144 audited the EIP-684 collision check on CREATE2 to a delegated EOA's
address. The collision check fires (nonce non-zero OR codeHash non-empty) BEFORE
the EIP-3541 first-byte check. So even if the constructor returns 0xef0100-prefixed
code, the deployment fails at the EARLIER collision check.

Defense layers (in order):
1. EIP-684 collision check (fires first if address occupied by delegated EOA).
2. EIP-3541 first-byte check (fires if address is fresh but constructor returns 0xEF-prefixed code).
3. EIP-170 max code size (24576 bytes — designator is 23 bytes, well under limit).

### with #44/#45 (raw bytecode 0xef01 family)

Item #44 audited revm's raw bytecode decoding reserves the full `0xef01` prefix
family. Item #45 audited transaction validation differences with malformed `0xef01`
sender bytecode. Both are pre-Prague concerns; #148 confirms post-Prague the
deployment-path enforcement is uniform.

### with #109 (CREATE-as-type-4)

Type-4 transactions cannot do CREATE (rejected at admission). So the attack path
is via CREATE/CREATE2 inside an existing contract's execution, not via type-4 tx.
But this contract-internal CREATE path ALSO enforces EIP-3541, blocking the attack.

## Fuzzing vectors

### T1 — Mainline canonical

- **T1.1 (priority — CREATE returning 0xef0100-prefixed code).** Constructor
  returns exactly `0xef0100||arbitrary_target`. ALL SIX REJECT with InvalidCode.
- **T1.2 (priority — CREATE2 returning 0xef0100-prefixed code).** Same with
  CREATE2. ALL SIX REJECT.
- **T1.3 (CREATE returning 0xef00-prefixed code).** Per EIP-3540 reservation,
  also rejected. ALL SIX REJECT.
- **T1.4 (CREATE returning code starting with non-EF byte).** Standard deployment.
  All six accept.

### T2 — Adversarial probes

- **T2.1 (priority — designator-spoof attack).** Try to deploy 0xef0100||victim
  via CREATE. Expected: deployment fails. C's slot has zero balance, zero code,
  zero nonce. CALL C returns empty. EXTCODE* on C returns empty. ALL SIX uniform.
- **T2.2 (priority — same address as auth-target).** Compute CREATE2 salt → A
  where A is currently a delegated EOA. Constructor returns `0xef0100||other_target`.
  Expected: EIP-684 collision check fires FIRST (A has nonce/code) before EIP-3541
  has a chance. ALL SIX reject with collision error, not with InvalidCode.
- **T2.3 (CREATE returning empty bytecode).** No bytes returned. Per EIP-3541,
  empty is allowed (no first byte to check). All six accept; contract has no code.
- **T2.4 (CREATE returning single byte 0xEF).** Edge case: 1-byte deployment with
  byte 0xEF. ALL SIX REJECT.
- **T2.5 (CREATE returning 0xef but no further bytes — "naked EF").** Same as T2.4.
  ALL SIX REJECT.

### T3 — Pre-fork / synthetic

- **T3.1 (CREATE returning 0xef-prefix at synthetic pre-London block).** EIP-3541
  inactive. All six accept (legacy behavior). Verify gating behavior preserved.

## Conclusion

**Hypothesis disconfirmed.** All six clients implement EIP-3541 (London) uniformly:
first-byte `0xEF` rejection at deployment, regardless of whether the bytes look
like a valid EIP-7702 designator (`0xef0100...`).

EIP-7702's design correctly composes with EIP-3541: the auth processing path
writes designators via direct state SetCode (not deployment), bypassing EIP-3541's
deployment check. The blanket 0xEF rejection at deployment automatically prevents
designator-spoofing attacks without any EIP-7702-specific code.

**Architecturally elegant**: an EIP from 2021 (London) provides exact
defense-in-depth for an EIP from 2025 (Prague), without either EIP referencing the
other in its enforcement logic. The composition is implicit — EIP-7702's
designator format relies on the fact that no contract can ever have such code.

The "obvious attack" (deploy a contract with designator-shaped code via CREATE2 to
forge a delegation without an authority signature) is blocked by EIP-3541's
deployment check across all six clients.

No code changes warranted.

## Adjacent untouched Prague-active consensus paths

1. **EIP-3675 difficulty=0 nonce=0 ommers-empty enforcement** — header-level.
2. **Tx-pool blob admission cap** — proposer-side.
3. **secp256k1 curve edge cases** — out of pure consensus.
4. **EOF (EIP-3540 family)** — currently still reserved by EIP-3541; will need a
   re-audit of this composition if EOF activates at a future fork. EOF's
   `0xEF00...` magic would conflict with EIP-3541's blanket `0xEF` rejection,
   so EOF activation would require explicit relaxation of EIP-3541 for the
   `0xEF00`-specific prefix. EIP-7702's `0xEF01` (specifically `0xef0100`) is
   designed to coexist with future EOF activation.
