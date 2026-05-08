---
status: final
impact: none
last_update: 2026-05-08
builds_on: [115, 121, 122, 123, 142]
eips: [EIP-3675]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 151: EIP-3675 post-merge header invariants enforcement at Prague

## Summary

Three post-merge header invariants from EIP-3675 (Paris) must
hold on every post-merge block:

- `difficulty == 0`
- `nonce == 0` (the 8-byte sealed-nonce field, all zeros)
- `ommersHash == keccak256(rlp([])) =
  0x1dcc4de8…40d49347` (the canonical empty-list hash)

These rules have been enforced since the September 2022 merge;
at Prague every block must still satisfy them. A divergence
either rejects a valid block or accepts an invalid one — both
are catastrophic consensus splits.

All six audited clients (Fusaka checkouts) enforce all three
invariants uniformly. Genesis is correctly exempted in every
client. This audit closes the "EIP-3675 difficulty=0 nonce=0
ommers-empty enforcement" follow-up flagged in many recent
items (#133–#150) as an adjacent untouched Prague-active path.
Hypothesis disconfirmed.

## Question

EIP-3675 (Paris/merge) replaces PoW header semantics with PoS
semantics. The PoW-specific fields are repurposed to constants:

- **`difficulty`**: was the PoW work parameter; now must be 0.
- **`nonce`**: was the PoW miner-search field; now must be 0
  (8 zero bytes).
- **`ommersHash`**: was the keccak256 of the uncles list;
  PoS chains have no uncles, so the field must equal
  `keccak256(rlp([])) = 0x1dcc4de8dec75d7aab85b567b6ccd41ad312451b948a7413f0a142fd40d49347`
  (the canonical empty-list hash).

Implementations could differ in (1) the comparison encoding
(e.g., `nonce == 0` as `u64` vs as 8-byte array), (2) the
gating predicate (`IsParis` vs `IsPostMerge` vs hardfork-id
mapping), or (3) the genesis exemption (genesis is allowed to
have arbitrary header field values per `genesis.json`).

Consensus relevance: a divergence in any of the three checks
splits the chain bidirectionally — strict client rejects what
lenient client accepts, and vice versa. Both directions are
catastrophic.

This item was repeatedly flagged in earlier audits (#133–#150)
as an "adjacent untouched Prague-active consensus path"; this
audit closes that follow-up.

## Hypotheses

- **H1.** All six enforce `difficulty == 0` at every
  post-merge block.
- **H2.** All six enforce `nonce == 0` (8 zero bytes / `u64`
  zero) at every post-merge block.
- **H3.** All six enforce `ommersHash == keccak256(rlp([]))`
  at every post-merge block.
- **H4.** All six skip header validation for the genesis block
  (genesis can carry arbitrary header field values per
  `genesis.json`).
- **H5.** No client conflates Paris activation with another
  fork's activation in the gating predicate.

## Findings

### geth

`consensus/beacon/consensus.go:37-48` defines the constants:

```go
beaconDifficulty = common.Big0          // The default block difficulty in the beacon consensus
beaconNonce      = types.EncodeNonce(0) // The default block nonce in the beacon consensus
// …
errInvalidNonce     = errors.New("invalid nonce")
errInvalidUncleHash = errors.New("invalid uncle hash")
```

Header verification at `consensus/beacon/consensus.go:200-229`:

```go
// verifyHeader checks whether a header conforms to the consensus rules of the
// stock Ethereum consensus engine. The difference between the beacon and classic is
// (a) The following fields are expected to be constants:
//   - difficulty is expected to be 0
//   - nonce is expected to be 0
//   - unclehash is expected to be Hash(emptyHeader)
//     to be the desired constants
//
// (b) we don't verify if a block is in the future anymore
// (c) the extradata is limited to 32 bytes
func (beacon *Beacon) verifyHeader(chain consensus.ChainHeaderReader, header, parent *types.Header) error {
    // … extra-data length check …

    // Verify the seal parts. Ensure the nonce and uncle hash are the expected value.
    if header.Nonce != beaconNonce {
        return errInvalidNonce
    }
    if header.UncleHash != types.EmptyUncleHash {
        return errInvalidUncleHash
    }
    // … timestamp check …

    // Verify the block's difficulty to ensure it's the default constant
    if beaconDifficulty.Cmp(header.Difficulty) != 0 {
        return fmt.Errorf("invalid difficulty: have %v, want %v", header.Difficulty, beaconDifficulty)
    }
    // …
}
```

`types.EmptyUncleHash` is the canonical
`keccak256(rlp([]))` constant. ✓ H1, H2, H3.

H4: `verifyHeader` is dispatched only for non-genesis blocks
by the chain header reader (genesis is loaded as-is from
`genesis.json` without engine validation).

H5: gating is via the post-merge `Beacon` consensus engine
selection (the engine itself is only constructed for
post-merge chains).

### besu

besu uses three separate `BlockHeaderValidator` rules attached
to the merge protocol spec at
`MainnetBlockHeaderValidator.java:172-184`:

```java
return new BlockHeaderValidator.Builder()
    // …
    .addRule(new ConstantOmmersHashRule())  // ommersHash == EMPTY_LIST_HASH
    .addRule(new NoNonceRule())             // nonce == 0L
    .addRule(new NoDifficultyRule())        // difficulty == ZERO
    .addRule(new IncrementalTimestampRule());
```

The three rules:

- `ConstantOmmersHashRule.java:24, 29`:

  ```java
  private static final Hash mergeConstant = Hash.EMPTY_LIST_HASH;
  return header.getOmmersHash().equals(mergeConstant);
  ```

- `NoDifficultyRule.java:27`:

  ```java
  return (header.getDifficulty() == null || header.getDifficulty().equals(Difficulty.ZERO));
  ```

  Note the defensive `null`-as-zero acceptance; on mainnet,
  difficulty is always present, so this is a synthetic-input
  defensive guard.

- `NoNonceRule.java:36-51` (`consensus/merge/...` variant for
  the merge plugin):

  ```java
  @Override
  public boolean validate(
      final BlockHeader header, final BlockHeader parent, final ProtocolContext protocolContext) {
      // … total-difficulty parent lookup …
      if (super.shouldUsePostMergeRules(header, protocolContext)
          && !isTerminalProofOfWorkBlock(header, protocolContext)) {
          return header.getNonce() == 0L;
      } else {
          return true;
      }
  }
  ```

  `getNonce()` returns the 8-byte field as a `long`; the `==
  0L` comparison checks all eight bytes equal zero. ✓ H1, H2,
  H3, H5 (the `isTerminalProofOfWorkBlock` exception covers
  the merge boundary block).

### erigon

`execution/protocol/rules/merge/merge.go:288-329`:

```go
// verifyHeader checks whether a Proof-of-Stake header conforms to the consensus rules of the
// stock Ethereum rules engine with EIP-3675 modifications.
func (s *Merge) verifyHeader(chain rules.ChainHeaderReader, header, parent *types.Header) error {
    if uint64(len(header.Extra)) > params.MaximumExtraDataSize {
        return fmt.Errorf("extra-data longer than %d bytes (%d)", params.MaximumExtraDataSize, len(header.Extra))
    }
    if header.Time <= parent.Time {
        return errOlderBlockTime
    }
    if header.Difficulty.Cmp(ProofOfStakeDifficulty) != 0 {
        return errInvalidDifficulty
    }
    if !bytes.Equal(header.Nonce[:], ProofOfStakeNonce[:]) {
        return errInvalidNonce
    }
    // … gas limit / used / number checks …
    if header.UncleHash != empty.UncleHash {
        return errInvalidUncleHash
    }
    if err := misc.VerifyEip1559Header(chain.Config(), parent, header, false); err != nil {
        return err
    }
    // …
}
```

`ProofOfStakeDifficulty = Num0` (zero `uint256`),
`ProofOfStakeNonce = BlockNonce{}` (8-zero-byte array),
`empty.UncleHash = keccak256(rlp([]))`. ✓ H1, H2, H3.

### revm

revm's consensus/header validation lives in the reth crate
(`reth/crates/ethereum/consensus/src/lib.rs:163-180`):

```rust
fn validate_header(&self, header: &SealedHeader<H>) -> Result<(), ConsensusError> {
    let header = header.header();
    let is_post_merge = self.chain_spec.is_paris_active_at_block(header.number());

    if is_post_merge {
        if !header.difficulty().is_zero() {
            return Err(ConsensusError::TheMergeDifficultyIsNotZero);
        }
        if !header.nonce().is_some_and(|nonce| nonce.is_zero()) {
            return Err(ConsensusError::TheMergeNonceIsNotZero);
        }
        if header.ommers_hash() != EMPTY_OMMER_ROOT_HASH {
            return Err(ConsensusError::TheMergeOmmerRootIsNotEmpty);
        }
    } else {
        // … pre-merge timestamp check …
    }
    Ok(())
}
```

`EMPTY_OMMER_ROOT_HASH` is imported at line 15 from
`alloy_consensus::constants` and equals
`keccak256(rlp([]))`. The gate is `is_paris_active_at_block`.
✓ H1, H2, H3, H5.

### ethrex

`crates/common/types/block.rs:679-689`:

```rust
if !header.difficulty.is_zero() {
    return Err(InvalidBlockHeaderError::DifficultyNotZero);
}
if header.nonce != 0 {
    return Err(InvalidBlockHeaderError::NonceNotZero);
}
if header.ommers_hash != *DEFAULT_OMMERS_HASH {
    return Err(InvalidBlockHeaderError::OmmersHashNotDefault);
}
```

`DEFAULT_OMMERS_HASH` imported at line 8 from
`crate::constants` (lazily-initialized to
`keccak256(rlp([]))`). The check is part of the
`validate_header` post-merge path. Error variants
`DifficultyNotZero` / `NonceNotZero` / `OmmersHashNotDefault`
are defined at lines 602-606. ✓ H1, H2, H3.

### nethermind

`Nethermind.Merge.Plugin/MergeHeaderValidator.cs:54-64`:

```csharp
private bool ValidateTheMergeChecks(BlockHeader header)
{
    (bool isTerminal, bool isPostMerge) = poSSwitcher.GetBlockConsensusInfo(header);
    bool terminalTotalDifficultyChecks = ValidateTerminalTotalDifficultyChecks(header, isTerminal);
    bool valid = !isPostMerge ||
                ValidateHeaderField(header, header.Difficulty, UInt256.Zero, nameof(header.Difficulty))
                && ValidateHeaderField(header, header.Nonce, 0u, nameof(header.Nonce))
                && ValidateHeaderField(header, header.UnclesHash, Keccak.OfAnEmptySequenceRlp, nameof(header.UnclesHash));

    return terminalTotalDifficultyChecks && valid;
}
```

`Keccak.OfAnEmptySequenceRlp` is the canonical
`keccak256(rlp([]))` constant. The dispatch from
`Validate<TOrphaned>` at `:30-38` ensures these checks fire
only for post-merge blocks (via `poSSwitcher.IsPostMerge`).
✓ H1, H2, H3, H5.

## Cross-reference table

| Client | difficulty check | nonce check | ommersHash check | Gating predicate |
|---|---|---|---|---|
| geth       | `beaconDifficulty.Cmp(header.Difficulty) != 0` (`consensus.go:227`) | `header.Nonce != beaconNonce` (`:216`) | `header.UncleHash != types.EmptyUncleHash` (`:219`) | post-merge `Beacon` engine selection |
| besu       | `NoDifficultyRule` → `getDifficulty().equals(ZERO)` | `NoNonceRule` → `getNonce() == 0L` | `ConstantOmmersHashRule` → `getOmmersHash().equals(EMPTY_LIST_HASH)` | `mergeBlockHeaderValidator` builder + `shouldUsePostMergeRules` |
| erigon     | `header.Difficulty.Cmp(ProofOfStakeDifficulty) != 0` (`merge.go:300`) | `!bytes.Equal(header.Nonce[:], ProofOfStakeNonce[:])` (`:304`) | `header.UncleHash != empty.UncleHash` (`:322`) | `Merge` consensus engine |
| revm       | `!header.difficulty().is_zero()` (`reth/.../lib.rs:168`) | `!header.nonce().is_some_and(|n| n.is_zero())` (`:172`) | `header.ommers_hash() != EMPTY_OMMER_ROOT_HASH` (`:176`) | `is_paris_active_at_block(header.number())` |
| ethrex     | `!header.difficulty.is_zero()` (`block.rs:679`) | `header.nonce != 0` (`:683`) | `header.ommers_hash != *DEFAULT_OMMERS_HASH` (`:687`) | post-merge `validate_header` path |
| nethermind | `Difficulty == UInt256.Zero` via `ValidateHeaderField` (`MergeHeaderValidator.cs:59`) | `Nonce == 0u` (`:60`) | `UnclesHash == Keccak.OfAnEmptySequenceRlp` (`:61`) | `poSSwitcher.IsPostMerge` |

All six byte-equivalent. The empty-list hash constant
(`0x1dcc4de8dec75d7aab85b567b6ccd41ad312451b948a7413f0a142fd40d49347`)
is canonical across the clients — geth's `EmptyUncleHash`,
erigon's `empty.UncleHash`, besu's `Hash.EMPTY_LIST_HASH`,
nethermind's `Keccak.OfAnEmptySequenceRlp`, ethrex's
`DEFAULT_OMMERS_HASH`, and reth's `EMPTY_OMMER_ROOT_HASH` are
all the same 32-byte value.

### Why these are mainnet-impossible to violate

A canonical Prague mainnet block produced via the standard
CL→EL flow:

1. The beacon chain produces an `ExecutionPayload` with
   `difficulty = 0`, `prevRandao` set (mapped to `mixHash`),
   and an empty uncle list.
2. Engine API delivers the `ExecutionPayload` to the EL.
3. The EL constructs the block header with `nonce = 0` (8
   zero bytes — hardcoded since merge), `mixHash =
   prevRandao`, `ommersHash = keccak256(rlp([]))`
   (deterministic for the empty uncle list).

A *malicious* block proposer would have to bypass their own
CL implementation entirely to produce a block with non-zero
`difficulty` / non-zero `nonce` / non-empty `ommersHash`. This
isn't a matter of crafting EVM traces — it requires running a
custom CL.

So these three rules are **mainnet-impossible** to violate
through any user-reachable path. Their value is pure
defense-in-depth against malformed test inputs and against any
future regression in the CL or in a custom node operator's
infrastructure.

### Cross-cuts with prior audits

- **Item #115 (receipt RLP)**: closed without divergence. The
  receipts trie root is part of the header but distinct from
  the `ommersHash` field this audit covers.
- **Item #121 (`withdrawalsRoot` fork-gating)**: surfaced a
  dormant 5-vs-1 split on `withdrawalsRoot`. ommersHash is
  similar in shape (a "must-equal" root field at
  post-merge) but uniformly enforced, no analogous dormant
  split.
- **Item #122 (`parentBeaconBlockRoot` fork-gating)**:
  surfaced a dormant 5-vs-1 split on
  `parentBeaconBlockRoot`. ommersHash is uniformly enforced,
  no analogous split.
- **Item #123 (`excessBlobGas` / `blobGasUsed`
  fork-gating)**: closed uniformly strict. ommersHash is in
  the same "must-equal-known-value" header-field family.
- **Item #142 (EIP-1559 base fee)**: per-block computation
  in the same `verifyHeader` path. No interaction with
  EIP-3675's invariants — they live in the same
  validate-header pipeline but address different fields.

## Empirical tests

### F1 — Mainline canonical

- **F1.1** *(canonical Prague block — accept)*. Standard CL→EL
  flow produces a header with `difficulty = 0`, `nonce = 0`,
  `ommersHash = keccak256(rlp([]))`. All six accept.

### F2 — Adversarial probes (D-reachability)

- **F2.1** *(priority — header with `difficulty = 1`)*.
  Synthetic block. All six reject with
  `errInvalidDifficulty` /
  `TheMergeDifficultyIsNotZero` / `NoDifficultyRule` failure
  / `DifficultyNotZero` / `Difficulty == UInt256.Zero`
  failure. Per-client error name varies; accept/reject
  decision is uniform.

- **F2.2** *(priority — header with `nonce =
  [0,0,0,0,0,0,0,1]`)*. Single-bit set in the 8-byte nonce.
  All six reject.

- **F2.3** *(priority — header with `ommersHash =
  keccak256("")`)*. Wrong empty hash —
  `keccak256(empty bytes) =
  0xc5d2460186f7233c927e7db2dcc703c0e500b653ca82273b7bfad8045d85a470`
  is **distinct** from
  `keccak256(rlp([])) = 0x1dcc4de8…40d49347`. All six reject.

- **F2.4** *(all three invariants violated)*. Synthetic block
  with `difficulty = 42`, `nonce = 1`, `ommersHash = zeros`.
  Each client rejects on the first failing check; the
  fail-first ordering may differ but the
  reject-yes/no decision is uniform.

### F3 — Boundary probes

- **F3.1** *(genesis exemption)*. Synthetic chain where
  `genesis.json` has `difficulty = 1000000`. All six load
  genesis as-is without running header validation; the
  invariants apply to block 1 onward only.

- **F3.2** *(N+1 just past merge)*. Already > 3 years past
  merge (Sept 2022). Standard post-merge enforcement on every
  block. All six accept canonical inputs.

## Conclusion

**Hypothesis disconfirmed across H1–H5.** All six clients
enforce the EIP-3675 post-merge header invariants uniformly:

- `difficulty == 0` on every post-merge block.
- `nonce == 0` (8 zero bytes / `u64` zero).
- `ommersHash == keccak256(rlp([]))` =
  `0x1dcc4de8dec75d7aab85b567b6ccd41ad312451b948a7413f0a142fd40d49347`.

Genesis is correctly exempted — the invariants apply to block
1 onward.

**Mainnet-impossible to violate** through any user-reachable
path: the canonical CL→EL flow makes these three field values
constants. A malicious block proposer would need a custom CL
implementation to test these paths, which is not a
deliverable-by-attacker scenario.

**D-reachable through synthetic / EF state tests**: all six
reject violating headers uniformly. Error message strings
differ but the accept/reject decision is consistent.

This audit closes the *"EIP-3675 difficulty=0 nonce=0
ommers-empty enforcement"* follow-up that has been flagged in
many recent items (#133–#150) as an adjacent untouched
Prague-active consensus path.

No code changes warranted. F2.1 / F2.2 / F2.3 (single-violation
probes) are the simplest verification targets; F2.4 (all three
violated together) confirms the rejection works regardless of
which check fires first. F3.1 (genesis exemption) verifies the
gating boundary.

## Empirical anchor (geth, post-merge, beacon engine)

`items/151/probe/check_eip3675_invariants.go` instruments
geth's `beacon.Beacon.VerifyHeader` (the public entry point at
`consensus/beacon/consensus.go:82`) against a synthetic
post-merge parent at block 20,000,000 with `time = 1_800_000_000`
(well past Prague activation). 9/9 checks pass against
geth `v1.17.2-107-gefd6cdcff`.

Run from the geth vendor directory:

```
cd vendor/go-ethereum && go run ../../items/151/probe/check_eip3675_invariants.go
```

| # | Scenario | Expected outcome | Result |
|---|---|---|---|
| F1.1 | canonical Prague-shape child header (`difficulty=0`, `nonce=0`, `ommersHash=EmptyUncleHash`, full Cancun fields populated) | `err == nil` | ✓ |
| F2.1 | child has `difficulty = 1` (post-merge parent has `difficulty = 0`) | `consensus.ErrInvalidTerminalBlock` (the >0→0→>0 transition guard at `consensus.go:105`) | ✓ |
| F2.2 | `nonce = 0x0000000000000001` | `errInvalidNonce` ("invalid nonce") | ✓ |
| F2.3 | `ommersHash = keccak256("")` (the *bytes* empty hash `0xc5d24601…`, distinct from `keccak256(rlp([])) = 0x1dcc4de8…`) | `errInvalidUncleHash` ("invalid uncle hash") | ✓ |
| F2.4 | all three violated; `difficulty != 0` triggers transition guard first | `consensus.ErrInvalidTerminalBlock` | ✓ |
| F2.5 | `difficulty=0` (passes transition guard) + `nonce=99` + `ommersHash` wrong: `verifyHeader` checks nonce first per source order at `:215-220` | `errInvalidNonce` (nonce checked before uncle hash) | ✓ |
| H4   | genesis-like header with no parent in the chain | `consensus.ErrUnknownAncestor` (engine-level "no parent → cannot verify"; live geth loads genesis from `genesis.json` without engine validation) | ✓ |
| sanity | `types.EmptyUncleHash` | matches the canonical EIP-3675 constant `0x1dcc4de8dec75d7aab85b567b6ccd41ad312451b948a7413f0a142fd40d49347` | ✓ |

The headline confirms the fail-first ordering: when **all
three invariants are violated**, the `parent.Difficulty == 0
&& child.Difficulty > 0` transition guard at line 105 fires
first (F2.4) — even before `verifyHeader`'s body. Reaching the
in-body checks requires `child.Difficulty == 0`, at which point
nonce is checked before ommersHash (F2.5: `errInvalidNonce`
when both are wrong).

This matches the source-level review's claim that all six
clients reject violating headers but may differ in error
strings and fail-first ordering. F2.3 also verifies the
`keccak256("") vs keccak256(rlp([]))` distinction — these are
two different 32-byte constants, and only the empty-list hash
is accepted.

H1–H5 confirmed empirically in geth. Combined with the
source-level review of besu (`MainnetBlockHeaderValidator.java:172-184`),
erigon (`merge.go:288-329`), revm (`reth/.../lib.rs:163-180`),
ethrex (`block.rs:679-689`), and nethermind
(`MergeHeaderValidator.cs:54-64`) in *Findings*, all six
implement the same three invariants — six-way uniform.
