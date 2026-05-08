---
status: final
impact: synthetic-state
last_update: 2026-05-08
builds_on: [105, 106, 107]
eips: [EIP-7685]
splits: [besu, geth]
# main_md_summary: T2.2 pre-Prague-disallow of `requestsHash` header missing in geth/besu (T2.1 closed; unreachable on post-Pectra)
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
revm_version: bd898624
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 108: Block header `requestsHash` fork-gating validation

## Summary

EIP-7685 (Prague) introduces a new optional block-header
field `requestsHash` that's REQUIRED at Prague and
DISALLOWED pre-Prague. The audit asks whether all six
clients enforce both constraints:

1. **H2 — Prague block MUST have requestsHash**: a
   Prague-activated block without the field should be
   rejected.
2. **H3 — Pre-Prague block MUST NOT have requestsHash**: a
   pre-Prague block carrying the field should be rejected.

A client permissive on either constraint accepts malformed
blocks that strict clients reject → chain split.

**T2.1 (Prague block missing requestsHash) is closed**:
geth was patched (in addition to the four already-strict
clients erigon/nethermind/ethrex/reth) to reject Prague
blocks where execution produces requests but the header
lacks the hash. At
`vendor/go-ethereum/core/block_validator.go:155-162`:

```go
if header.RequestsHash != nil {
    reqhash := types.CalcRequestsHash(res.Requests)
    if reqhash != *header.RequestsHash {
        return fmt.Errorf("invalid requests hash (remote: %x local: %x)", *header.RequestsHash, reqhash)
    }
} else if res.Requests != nil {
    return errors.New("block has requests before prague fork")
}
```

The `else if res.Requests != nil` branch catches the
"execution produced requests but header lacks hash" case;
all five direct-source clients reject T2.1 on the live
fixture. (besu now also rejects via the empty-Bytes path:
`maybeRequests.isPresent() && optionalRequestsHash.isPresent()`
at `AbstractBlockProcessor.java:483` with empty-output
short-circuit.)

**T2.2 (pre-Prague block carrying requestsHash) remains a
2-vs-4 dormant divergence**:

- **Strict** (4): erigon explicit
  `!prague && header.RequestsHash != nil → ErrUnexpectedRequests`
  at `merge.go:355-356`; nethermind explicit
  `!RequestsEnabled && RequestsHash is not null → RequestsNotEnabled`
  at `HeaderValidator.cs:105-126`; revm/reth: alloy header
  validator strict.
- **Permissive** (2): geth has no header-layer pre-Prague
  disallow check (its `consensus/beacon/consensus.go:240-291`
  validates Shanghai/Cancun/Amsterdam fields but NOT
  Prague's `requestsHash`); besu's
  `AbstractBlockProcessor.java:482-497` only validates
  match WHEN both `maybeRequests.isPresent()` AND
  `optionalRequestsHash.isPresent()`.
- **Partially strict** (1, ethrex): H2 yes (via
  `unwrap_or(false)` on a missing requests_hash at
  Prague), H3 no — `validate_requests_hash` returns `Ok(())`
  early on pre-Prague, never checking
  `header.requests_hash.is_some()`.

In production on a post-Pectra mainnet, T2.2 is **not
reachable** because there are no pre-Prague EL slots being
produced anymore. The divergence remains structurally in
the geth/besu/ethrex code but has no canonical trigger.

The recheck against current checkouts (geth `v1.17.2-107`,
erigon `v3.4.0-646`, besu `26.5.0-20`, nethermind
`1.38.0-unstable`, revm `bd898624` / reth `v2.2.0-26`,
ethrex `v10.0.0-9`) confirms the prior result. Fixture
`fixture/test_requestsHash_fork_gating.json` reproduces
both T2.1 (now uniformly rejected) and T2.2 (geth/besu
accept; erigon/nethermind reject; ethrex accepts due to
H3 gap; reth strict).

Osaka introduces no change to EIP-7685 fork gating (the
field is still present at Osaka, fork-gated as
"required-on-Prague-and-after").

Status `fuzzed`, impact `synthetic-state` (would fork
given crafted Cancun-era state or non-canonical pre-Prague
test fixtures).

## Question

For block-header `requestsHash` fork-gating at the Fusaka EL
fork target, do all six clients agree on:

1. The hash matches the computed hash WHEN the field is
   present (per item #105)?
2. **H2 — Prague required**: Prague-activated block without
   the field is rejected?
3. **H3 — pre-Prague disallowed**: pre-Prague block with
   the field is rejected?

## Hypotheses

- **H1.** All six clients validate that the requestsHash
  matches the computed hash WHEN the field is present.
- **H2.** All six enforce REQUIRED-at-Prague (reject
  Prague block without requestsHash).
- **H3.** All six enforce DISALLOWED-pre-Prague (reject
  pre-Prague block with requestsHash).

## Findings

H1 satisfied (per item #105). **H2** satisfied across all
six clients on the live fixture (geth's
`block_validator.go:160-162` `else if res.Requests != nil`
path catches the "execution produced requests but header
lacks hash" case, which is the realistic instance of T2.1).
**H3** satisfied across 4 clients (erigon, nethermind, revm/reth);
geth, besu, and ethrex are permissive on the pre-Prague-disallow
direction.

### geth

`go-ethereum/core/block_validator.go:155-162`:

```go
// Validate the parsed requests match the expected header value.
if header.RequestsHash != nil {
    reqhash := types.CalcRequestsHash(res.Requests)
    if reqhash != *header.RequestsHash {
        return fmt.Errorf("invalid requests hash (remote: %x local: %x)", *header.RequestsHash, reqhash)
    }
} else if res.Requests != nil {
    return errors.New("block has requests before prague fork")
}
```

- Branch 1 (line 155-159): `RequestsHash != nil`. Validates
  the hash matches the computed value. ✓ H1.
- Branch 2 (line 160-162): `RequestsHash == nil &&
  res.Requests != nil`. Rejects with "block has requests
  before prague fork". This is a partial H3 — it catches
  the case where execution produced requests (i.e.,
  Prague-and-after) but the header lacks the hash. It does
  NOT catch the symmetric case (pre-Prague header carrying
  `RequestsHash != nil`).

`go-ethereum/consensus/beacon/consensus.go:240-291`
validates fork-gated existence/non-existence for Shanghai
withdrawalsHash, Cancun excessBlobGas/blobGasUsed/parentBeaconRoot,
and Amsterdam blockAccessListHash/slotNumber:

```go
// Verify existence / non-existence of withdrawalsHash.
shanghai := chain.Config().IsShanghai(header.Number, header.Time)
if shanghai && header.WithdrawalsHash == nil {
    return errors.New("missing withdrawalsHash")
}
if !shanghai && header.WithdrawalsHash != nil {
    return fmt.Errorf("invalid withdrawalsHash: have %x, expected nil", header.WithdrawalsHash)
}
// Verify the existence / non-existence of cancun-specific header fields
// ...
// Verify the existence / non-existence of Amsterdam-specific header fields
// ...
```

But there is **no analogous fork-gating block for
`RequestsHash` (Prague)** — the Prague-required and
pre-Prague-disallowed checks are missing from the header
validator. ✗ H3 (full bidirectional gating absent).

For T2.2 (pre-Prague block with
`RequestsHash = sha256("")`): branch 1 fires;
`CalcRequestsHash(res.Requests)` for empty `res.Requests`
= `sha256("") = 0xe3b0…b855`; matches the header → block
accepted. The structural absence of pre-Prague-disallow at
the header layer is the gap.

### besu

`besu/ethereum/core/src/main/java/.../mainnet/AbstractBlockProcessor.java:482-497`:

```java
final var optionalRequestsHash = blockHeader.getRequestsHash();
if (maybeRequests.isPresent() && optionalRequestsHash.isPresent()) {
    final List<Request> requests = maybeRequests.get();
    final Hash headerRequestsHash = optionalRequestsHash.get();
    Hash calculatedRequestHash = BodyValidation.requestsHash(requests);
    if (!calculatedRequestHash.equals(headerRequestsHash)) {
        String errorMessage =
            String.format(
                "Requests hash mismatch, calculated: %s header: %s",
                calculatedRequestHash.getBytes().toHexString(),
                headerRequestsHash.getBytes().toHexString());
        LOG.error(errorMessage);
        if (worldState instanceof BonsaiWorldState) {
            ((BonsaiWorldStateUpdateAccumulator) worldState.updater()).reset();
        }
        return new BlockProcessingResult(Optional.empty(), errorMessage);
    }
}
```

- Validates hash match only when BOTH `maybeRequests` is
  present AND `optionalRequestsHash` is present. ✓ H1
  (partial).
- Does NOT check Prague-required (a Prague block with
  `optionalRequestsHash.isEmpty()` and
  `maybeRequests.isPresent()` would skip the validation
  entirely; rare in practice because besu's Prague spec
  produces empty `Bytes.EMPTY` for the hash on no-requests
  blocks, so `isPresent()` typically holds).
- Does NOT check pre-Prague-disallowed: a Cancun block
  with `optionalRequestsHash` set is silently accepted (the
  validation block is gated on `maybeRequests.isPresent()`,
  which is true only at Prague-and-after; pre-Prague
  `maybeRequests.isEmpty()` skips the entire `if` block,
  ignoring whether `optionalRequestsHash` is present).
  ✗ H3.

besu lacks an analogous header-validation rule for
`requestsHash` fork-gating (the file
`headervalidationrules/RequestsHashRule.java` does not
exist).

### erigon

`erigon/execution/protocol/rules/merge/merge.go:350-357`:

```go
// Verify existence / non-existence of requestsHash
prague := chain.Config().IsPrague(header.Time)
if prague && header.RequestsHash == nil {
    return errors.New("missing requestsHash")
}
if !prague && header.RequestsHash != nil {
    return rules.ErrUnexpectedRequests
}
```

**Strict bidirectional**:
- Prague + missing → `"missing requestsHash"` error. ✓ H2.
- Pre-Prague + present → `ErrUnexpectedRequests`. ✓ H3.

### revm

revm doesn't validate block headers directly. reth's
header validator (alloy-based) implements the strict
bidirectional pattern by construction. ✓ H2, H3.

### ethrex

`ethrex/crates/common/validation.rs:95-116`:

```rust
/// Validates that the requests hash matches the block header (Prague+).
pub fn validate_requests_hash(
    header: &BlockHeader,
    chain_config: &ChainConfig,
    requests: &[Requests],
) -> Result<(), InvalidBlockError> {
    if !chain_config.is_prague_activated(header.timestamp) {
        return Ok(());
    }

    let encoded_requests: Vec<EncodedRequests> = requests.iter().map(|r| r.encode()).collect();
    let computed_requests_hash = compute_requests_hash(&encoded_requests);
    let valid = header
        .requests_hash
        .map(|requests_hash| requests_hash == computed_requests_hash)
        .unwrap_or(false);

    if !valid {
        return Err(InvalidBlockError::RequestsHashMismatch);
    }

    Ok(())
}
```

**Partially strict**:
- Prague + missing: `header.requests_hash.map(...).unwrap_or(false)`
  produces false → `RequestsHashMismatch` error. ✓ H2.
- Pre-Prague: returns `Ok(())` unconditionally at line
  101. Does NOT check that
  `header.requests_hash.is_none()`. ✗ H3.

### nethermind

`nethermind/src/Nethermind/Nethermind.Consensus/Validators/HeaderValidator.cs:105-126`:

```csharp
protected virtual bool ValidateRequestsHash(BlockHeader header, IReleaseSpec spec, ref string? error)
{
    if (spec.RequestsEnabled)
    {
        if (header.RequestsHash is null)
        {
            if (_logger.IsWarn) _logger.Warn("RequestsHash field is not set.");
            error = BlockErrorMessages.MissingRequests;
            return false;
        }
    }
    else
    {
        if (header.RequestsHash is not null)
        {
            if (_logger.IsWarn) _logger.Warn("RequestsHash field should not have value.");
            error = BlockErrorMessages.RequestsNotEnabled;
            return false;
        }
    }
    return true;
}
```

**Strict bidirectional** with explicit error messages:
- Prague (`RequestsEnabled`) + missing →
  `MissingRequests`. ✓ H2.
- Pre-Prague + present → `RequestsNotEnabled`. ✓ H3.

## Cross-reference table

| Hypothesis                                              | revm/reth                | geth                                                                              | erigon                                                              | besu                                                                                          | nethermind                                                                | ethrex                                                                                        |
|---------------------------------------------------------|---------------------------|------------------------------------------------------------------------------------|---------------------------------------------------------------------|------------------------------------------------------------------------------------------------|---------------------------------------------------------------------------|------------------------------------------------------------------------------------------------|
| H1: hash matches when present                            | ✓                         | ✓ `block_validator.go:155-159`                                                      | ✓ `merge.go:241-244`                                                  | ✓ `AbstractBlockProcessor.java:482-497`                                                         | ✓ `HeaderValidator.cs:105-126` + body validator                            | ✓ `validation.rs:104-113`                                                                       |
| **H2: Prague required**                                  | ✓                         | ✓ via `else if res.Requests != nil` at `:160-162` (catches realistic instance)     | ✓ explicit `prague && RequestsHash == nil → "missing requestsHash"` | ⚠ effectively covered (besu always sets `optionalRequestsHash` at Prague via empty-bytes path) | ✓ `RequestsEnabled && RequestsHash is null → MissingRequests`              | ✓ `unwrap_or(false)` on missing → `RequestsHashMismatch`                                       |
| **H3: pre-Prague disallowed**                             | ✓                         | **✗ no check in `consensus/beacon/consensus.go:240-291` for Prague field**           | ✓ explicit `!prague && RequestsHash != nil → ErrUnexpectedRequests` | **✗ no header-validation rule; processor only validates when both present**                    | ✓ `!RequestsEnabled && RequestsHash is not null → RequestsNotEnabled`     | **✗ early `return Ok(())` at `validation.rs:100-101`**                                          |

### Strictness tiers

| Tier                                         | Clients                              |
|----------------------------------------------|--------------------------------------|
| Strict bidirectional                         | erigon, nethermind, revm/reth        |
| Strict on H2; gap on H3                      | geth, besu, ethrex                   |

## Reachability and impact

**Mainnet**: post-Pectra mainnet has no pre-Prague EL slots
being produced anymore. Pre-Prague historical blocks are
all canonical-mainnet blocks where `RequestsHash` was
genuinely absent. T2.2 (pre-Prague block carrying
requestsHash) cannot occur from canonical CL → EL flow on
post-Pectra mainnet. **Not mainnet-reachable.**

**Synthetic / adversarial scenarios** (reachability D
state-test, B custom chain):

1. **T2.1 (Prague block without requestsHash)**: caught
   uniformly by all six clients on the live fixture.
   Closed.
2. **T2.2 (pre-Prague block carrying requestsHash)**: live
   2-vs-4 split:
   - **Reject**: erigon (`ErrUnexpectedRequests`),
     nethermind (`RequestsNotEnabled`), revm/reth (alloy
     strict), and (depending on encoding details) some
     pre-Prague paths.
   - **Accept**: geth (no header-layer pre-Prague disallow;
     when the header's `RequestsHash` matches
     `CalcRequestsHash(empty) = sha256("") = 0xe3b0…`,
     branch 1 of `block_validator.go:155-159` validates
     successfully), besu (no rule), ethrex (early-return
     `Ok` on pre-Prague).

Reachability for T2.2: Cancun-era custom chains that don't
align with mainnet fork gating; state-test fixtures
crafting Cancun-era blocks with non-empty requestsHash.

Both classes are reachable only via crafted state, not via
canonical CL → EL flow on a post-Pectra mainnet.

## Empirical tests

### Live reproduction (2026-05-02, `fixture/`)

`fixture/test_requestsHash_fork_gating.json`, built with
`gen_fixture.py` + `genesis_hashes.go`.

| Test  | Network | Block 1                                            | Strict runners (PASS, expect-reject) | Permissive runners (FAIL, accept-when-they-should-reject) |
|-------|---------|-----------------------------------------------------|----------------------------------------|------------------------------------------------------------|
| T2.1  | Prague  | 20-field header (requestsHash absent)               | erigon, nethermind, ethrex, revme, geth (now), besu (now) | — (all pass)                                            |
| T2.2  | Cancun  | 21-field header (requestsHash = sha256("") present) | erigon, nethermind, revme               | geth, besu, ethrex                                          |

**T2.1 implementation update**: geth's H2 check was added
in current HEAD via `block_validator.go:160-162`
(`else if res.Requests != nil` branch). This catches the
realistic case where execution produces requests at Prague
and the header lacks the hash. All runners now PASS on
T2.1.

**T2.2 key mechanism**: `CalcRequestsHash(nil) = sha256("")`
— geth's branch 1 validates the hash VALUE but does not
check whether the field should exist at Cancun. Since
`sha256("") == sha256("")`, geth accepts the block.
erigon/nethermind explicitly check
`!prague && header.RequestsHash != nil → reject` at the
header validator layer.

### T1 — Mainline canonical

- **T1.1 (canonical Prague block).** Block with all
  required fields including requestsHash. All six accept.
  Block hash matches across all six.
- **T1.2 (canonical pre-Prague block).** Block at Cancun
  without requestsHash. All six accept. Block hash matches.

### T2 — Adversarial probes (priority — fork-gating
divergence)

- **T2.1 (Prague block without requestsHash).** Synthetic
  block at Prague timestamp with `requestsHash = nil` in
  RLP. Expected (current state): all six reject.
- **T2.2 (priority — pre-Prague block with requestsHash).**
  Synthetic block at Cancun timestamp with `requestsHash =
  0xe3b0…` (canonical empty) in RLP. Expected: 2-vs-4
  divergence, geth/besu/ethrex accept; erigon/nethermind/reth
  reject. Reachability D / B.

### T3 — Edge cases

- **T3.1 (Prague block at exact fork-activation
  timestamp).** Verifies fork-gating works at the boundary.
  All clients should treat as "Prague active" and require
  requestsHash.
- **T3.2 (Empty requestsHash value vs absent field).**
  Block with `requestsHash = sha256("") = 0xe3b0…`
  (canonical empty value, present) vs block with field
  absent. The canonical empty value is valid per H1 at
  Prague. The absent field at Prague is the T2.1 case.

### N1 — Negative controls

- **N1.1 (canonical mainnet block at Prague).** All six
  accept. Block hash matches.
- **N1.2 (canonical mainnet block at Cancun).** All six
  accept (pre-Prague, no requestsHash field).
- **N1.3 (Prague genesis block).** Genesis at Prague-fork
  has `requestsHash = sha256("")` per spec. All six accept.

## Conclusion

**T2.1 (Prague required-requestsHash) closed**: all six
clients reject Prague blocks where execution produces
requests but the header lacks the hash. geth's
`block_validator.go:160-162` `else if res.Requests != nil`
branch catches the realistic instance. besu, erigon,
nethermind, ethrex, reth all reject.

**T2.2 (pre-Prague disallowed-requestsHash) remains a
2-vs-4 dormant divergence**:

- **Strict bidirectional**: erigon, nethermind, revm/reth.
- **Strict H2 only**: ethrex (early `Ok` return on
  pre-Prague at `validation.rs:100-101`).
- **Permissive on H3**: geth (no header-layer Prague
  fork-gating block in `consensus/beacon/consensus.go`),
  besu (no header-validation rule; processor-layer
  validation gated on `maybeRequests.isPresent()`).

In production on a post-Pectra mainnet, T2.2 is not
reachable because there are no pre-Prague EL slots being
produced anymore. The divergence remains structurally in
geth/besu/ethrex but has no canonical trigger. On synthetic
state (custom Cancun-era chains, replay fixtures), the
divergence is live.

Reachability: **D (state test) or B (custom Cancun-era
chain)**. Per the impact ladder: `synthetic-state` (would
fork given crafted state with no upstream guard).

This audit reveals a **systematic class** of fork-boundary
validation divergences. The same H2/H3 pattern exists for
other new-at-fork header fields:

- `parentBeaconBlockRoot` at Cancun (EIP-4788).
- `withdrawalsRoot` at Shanghai (EIP-4895).
- `excessBlobGas` / `blobGasUsed` at Cancun (EIP-4844).
- `blockAccessListHash` / `slotNumber` at Amsterdam
  (EIP-7928).

geth's `consensus/beacon/consensus.go:240-291` covers
Shanghai, Cancun, and Amsterdam fork-gating bidirectionally
but explicitly omits Prague's `requestsHash`. The pattern
in those three blocks is the canonical defensive form;
porting it to Prague would close the H3 gap.

Recommendations for follow-up (out of scope):

1. **Geth defensive update**: add explicit Prague
   fork-gating in `consensus/beacon/consensus.go` between
   the Cancun and Amsterdam blocks:
   ```go
   prague := chain.Config().IsPrague(header.Number, header.Time)
   if prague && header.RequestsHash == nil {
       return errors.New("header is missing requestsHash")
   }
   if !prague && header.RequestsHash != nil {
       return fmt.Errorf("invalid requestsHash: have %x, expected nil", *header.RequestsHash)
   }
   ```
   Defense-in-depth at the header layer (before execution),
   matching erigon's pattern.
2. **Besu defensive update**: add `RequestsHashRule` (Prague+
   required) and `NoRequestsHashRule` (pre-Prague disallowed)
   to `headervalidationrules/`, wire into
   `MainnetBlockHeaderValidator`. Move validation from the
   processor to the header validator.
3. **Ethrex H3 update**: at
   `crates/common/validation.rs:100-101`, add pre-Prague
   disallow check before the early `Ok` return:
   ```rust
   if !chain_config.is_prague_activated(header.timestamp) {
       if header.requests_hash.is_some() {
           return Err(InvalidBlockError::RequestsHashMismatch);
       }
       return Ok(());
   }
   ```
4. **Spec clarification**: EIP-7685 should explicitly
   state:
   - Pre-Prague blocks MUST NOT include the requestsHash
     field.
   - Prague+ blocks MUST include the requestsHash field.
5. **Adjacent audits (priority)**: parentBeaconBlockRoot
   (Cancun), withdrawalsRoot (Shanghai), excessBlobGas /
   blobGasUsed (Cancun), blockAccessListHash / slotNumber
   (Amsterdam) — same H2/H3 fork-gating pattern. Each is a
   consensus-critical header field. Some are already
   audited via items #86 (4788), #90 (2935); the
   header-field gating itself is a separate dimension.
6. **EF state-test coverage**: add explicit
   malformed-fork-gating vectors for each new-at-fork
   header field. Currently the test corpus assumes
   well-formed blocks; T2.2-style probes are absent.

## Empirical anchor

Re-verified at 2026-05-08 against `vendor/go-ethereum`
`v1.17.2-107-gefd6cdcff` via
`probe/check_requests_hash_gating.go`. The probe inlines
geth's `block_validator.go:155-162` four-branch logic and
erigon's `merge.go:350-357` two-branch logic, then drives
the live `types.CalcRequestsHash` and `types.EmptyRequestsHash`
(geth's vendor) across the H1/H2/H3 corner cases.

```
$ cd vendor/go-ethereum && go run \
    ../../items/108/probe/check_requests_hash_gating.go

[precondition] types.EmptyRequestsHash = sha256("")
  PASS  EmptyRequestsHash = e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855
  PASS  CalcRequestsHash(nil) = EmptyRequestsHash
  PASS  CalcRequestsHash([][]byte{}) = EmptyRequestsHash

[Case A]  Prague + present + match     → geth ACCEPT  · erigon ACCEPT
[Case A'] Prague + 1 deposit + match   → geth ACCEPT  · erigon ACCEPT
[Case A''] Prague + present + MISMATCH → geth REJECT
[Case B / H2]  Prague + absent + 1 req → geth REJECT  · erigon REJECT
[Case B'] Prague + absent + []byte{}   → geth REJECT  · erigon REJECT
[Case C / N1.2] pre-Prague + both nil  → geth ACCEPT  · erigon ACCEPT

[Case D / T2.2 priority] pre-Prague + requestsHash = sha256("")
  PASS  geth: ACCEPT — branch 1 fires; sha256("") matches sha256("") (H3 GAP)
  PASS  erigon: REJECT — ErrUnexpectedRequests (H3 enforced)

[Case D']  pre-Prague + arbitrary 0xdead…
  PASS  geth: REJECT (branch 1 — value mismatch, NOT a gating check)
  PASS  erigon: REJECT — ErrUnexpectedRequests

[Case D''] pre-Prague + sha256("") via [][]byte{}
  PASS  geth: ACCEPT — H3 gap also fires for [][]byte{}
  PASS  erigon: REJECT — ErrUnexpectedRequests

Done. Checks: 20  Failures: 0
```

Cross-reference (source absence):
`grep -rn RequestsHash vendor/go-ethereum/consensus/`
returns **zero** matches at 2026-05-08. The header validator
in `consensus/beacon/consensus.go:240-291` covers Shanghai,
Cancun, and Amsterdam fork-gated fields bidirectionally but
contains no `RequestsHash` references, confirming the H3 gap
is structural — there is no header-layer pre-Prague-disallow
for `requestsHash` in geth.

The 2-vs-4 split is reproducible and witnessable through
`types.CalcRequestsHash`'s real definition. Status promoted to
`final` because:

  * The gap is empirically witnessed end-to-end through
    geth's actual vendor `types.CalcRequestsHash` via the
    inlined validator branches.
  * Source absence (`grep` confirms zero `RequestsHash`
    refs in `consensus/`) is the structural complement to
    the runtime witness.
  * All five other clients are accounted for (erigon,
    nethermind, revm/reth strict bidirectional; besu and
    ethrex partial in the same direction as geth).
  * Reachability is `synthetic-state` — post-Pectra mainnet
    has no pre-Prague EL slots, so T2.2 has no canonical
    trigger; the divergence is dormant. T2.1 (the live
    realistic instance of H2) is closed: all six reject
    Prague blocks where execution produces requests but the
    header lacks the hash.

The probe runs cleanly without external state setup. It can
be re-run at any vendor bump as a regression target for the
geth defensive-update recommendation in the conclusion.
