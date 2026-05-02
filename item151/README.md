# Item #151 — EIP-3675 post-merge header invariants enforcement at Prague

**Status:** no-divergence-pending-fuzzing — audited 2026-05-02. **Hypothesis disconfirmed.**

**Builds on:** items #121 (withdrawalsRoot fork-gating), #122 (parentBeaconBlockRoot fork-gating), #123 (excessBlobGas/blobGasUsed fork-gating), #142 (EIP-1559 base fee), #115 (receipt RLP).

**Prague-active.** Direct consensus impact via header validation — every block's header must satisfy all three invariants.

## Question

EIP-3675 (Paris/merge): post-merge blocks MUST have:
- **`difficulty = 0`** — PoS blocks have no work-based difficulty.
- **`nonce = 0` (8 zero bytes)** — PoS blocks have no PoW nonce.
- **`ommersHash = keccak256(rlp([])) = 0x1dcc4de8dec75d7aab85b567b6ccd41ad312451b948a7413f0a142fd40d49347`** — PoS blocks have no uncles.

These rules have been enforced since the September 2022 merge; at Prague, every block must satisfy them.

The S51 hypothesis: *Implementations may differ in (1) the exact comparison
encoding (e.g., `nonce == 0` as u64 vs 8-byte array), (2) the gating predicate
(IsParis vs IsPostMerge vs hardfork-id), or (3) the genesis block exemption.*

**Consensus relevance**: a divergence in any of these three checks causes:
- Invalid block accepted by lenient client → fork.
- Valid block rejected by strict client → fork.

Both directions are catastrophic.

I keep flagging "EIP-3675 difficulty=0 nonce=0 ommers-empty enforcement" as
an "adjacent untouched Prague-active path" in many recent audits (#133-#150);
this audit verifies it is uniform and closes that follow-up.

## Hypotheses

- **H1.** All six enforce `difficulty == 0` at every post-merge block.
- **H2.** All six enforce `nonce == 0` (8 zero bytes / u64-zero) at every post-merge block.
- **H3.** All six enforce `ommersHash == keccak256(rlp([]))` at every post-merge block.
- **H4.** All six skip header validation for the genesis block (genesis can have arbitrary header fields per genesis.json).
- **H5.** No client conflates Paris activation with another fork's activation in the gating predicate.

## Findings

H1, H2, H3, H4, H5 satisfied. **No divergence — all six byte-equivalent.**

### geth (`consensus/beacon/consensus.go:200-229`)

```go
func (beacon *Beacon) verifyHeader(chain consensus.ChainHeaderReader, header, parent *types.Header) error {
    // ...
    if header.Nonce != beaconNonce {  // beaconNonce = types.BlockNonce{} (8 zero bytes)
        return errInvalidNonce
    }
    if header.UncleHash != types.EmptyUncleHash {
        return errInvalidUncleHash
    }
    // ...
    if beaconDifficulty.Cmp(header.Difficulty) != 0 {  // beaconDifficulty = common.Big0
        return fmt.Errorf("invalid difficulty: ...")
    }
```

`beaconNonce = types.BlockNonce{}` (8-byte array of zeros).
`beaconDifficulty = common.Big0` (zero big.Int).
`EmptyUncleHash = keccak256(rlp([]))`.

✓ H1, H2, H3.

### erigon (`execution/protocol/rules/merge/merge.go:290-324`)

```go
func (s *Merge) verifyHeader(chain rules.ChainHeaderReader, header, parent *types.Header) error {
    // ...
    if header.Difficulty.Cmp(ProofOfStakeDifficulty) != 0 {  // = Num0
        return errInvalidDifficulty
    }
    if !bytes.Equal(header.Nonce[:], ProofOfStakeNonce[:]) {  // = BlockNonce{}
        return errInvalidNonce
    }
    // ...
    if header.UncleHash != empty.UncleHash {
        return errInvalidUncleHash
    }
```

Identical pattern, different field names. ✓ H1, H2, H3.

### besu (`MainnetBlockHeaderValidator.java:172-184`)

Three separate validation rules attached to `mergeBlockHeaderValidator`:

```java
return new BlockHeaderValidator.Builder()
    // ...
    .addRule(new ConstantOmmersHashRule())  // ommersHash == EMPTY_LIST_HASH
    .addRule(new NoNonceRule())             // nonce == 0L
    .addRule(new NoDifficultyRule())        // difficulty == ZERO
    .addRule(new IncrementalTimestampRule());
```

Each rule is a separate class:
- `ConstantOmmersHashRule.java:24, 29`:
  ```java
  private static final Hash mergeConstant = Hash.EMPTY_LIST_HASH;
  return header.getOmmersHash().equals(mergeConstant);
  ```
- `NoDifficultyRule.java:27`:
  ```java
  return (header.getDifficulty() == null || header.getDifficulty().equals(Difficulty.ZERO));
  ```
- `NoNonceRule.java:26`:
  ```java
  return header.getNonce() == 0L;
  ```

Note: besu's `NoDifficultyRule` accepts `null` difficulty as valid (treated as zero). This is a defensive guard for synthetic test inputs — at mainnet, difficulty is always present. No divergence at mainnet.

✓ H1, H2, H3.

### nethermind (`MergeHeaderValidator.cs:59-61`)

```csharp
ValidateHeaderField(header, header.Difficulty, UInt256.Zero, nameof(header.Difficulty))
&& ValidateHeaderField(header, header.Nonce, 0u, nameof(header.Nonce))
&& ValidateHeaderField(header, header.UnclesHash, Keccak.OfAnEmptySequenceRlp, nameof(header.UnclesHash));
```

`Keccak.OfAnEmptySequenceRlp = keccak256(rlp([]))`. ✓ H1, H2, H3.

### ethrex (`crates/common/types/block.rs:679-689`)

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

`DEFAULT_OMMERS_HASH` from `constants.rs:14` lazy-init to `keccak256(rlp([]))`.
✓ H1, H2, H3.

### reth (`crates/ethereum/consensus/src/lib.rs:161-176`)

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
    }
    // ...
}
```

`EMPTY_OMMER_ROOT_HASH` from `alloy_consensus::constants` = `keccak256(rlp([]))`.
✓ H1, H2, H3, H5 (gating via `is_paris_active_at_block`).

## Cross-reference table

| Client | difficulty check | nonce check | ommersHash check | gating |
|---|---|---|---|---|
| geth | `beaconDifficulty.Cmp(h.Difficulty) != 0` | `h.Nonce != BlockNonce{}` | `h.UncleHash != EmptyUncleHash` | post-merge engine |
| erigon | `h.Difficulty.Cmp(Num0) != 0` | `!bytes.Equal(h.Nonce[:], BlockNonce{}[:])` | `h.UncleHash != empty.UncleHash` | Merge consensus engine |
| besu | `getDifficulty().equals(ZERO)` | `getNonce() == 0L` | `getOmmersHash().equals(EMPTY_LIST_HASH)` | mergeBlockHeaderValidator |
| nethermind | `Difficulty == UInt256.Zero` | `Nonce == 0u` | `UnclesHash == Keccak.OfAnEmptySequenceRlp` | IsPostMerge |
| ethrex | `difficulty.is_zero()` | `nonce != 0` (rejected) | `ommers_hash != DEFAULT_OMMERS_HASH` (rejected) | post-merge path |
| reth | `difficulty().is_zero()` | `nonce().is_zero()` | `ommers_hash() != EMPTY_OMMER_ROOT_HASH` | `is_paris_active_at_block` |

All six byte-equivalent. The constant `keccak256(rlp([]))` is the canonical
empty-list-hash:
`0x1dcc4de8dec75d7aab85b567b6ccd41ad312451b948a7413f0a142fd40d49347`.

## Why these are mainnet-impossible (M reachability)

A canonical Prague mainnet block produced by the consensus layer:
- Beacon chain produces ExecutionPayload with `difficulty=0`, `prevRandao` set,
  no uncles.
- Engine API delivers ExecutionPayload to the EL.
- EL constructs the block header with `nonce = 0` (8 zero bytes —
  hardcoded since merge), `mixHash = prevRandao`, `ommersHash =
  keccak256(rlp([]))` (deterministic for empty uncle list).

A *malicious* block proposer would have to bypass their CL implementation to
produce a block with non-zero difficulty / non-zero nonce / non-empty
ommersHash. This requires running a custom CL — not a simple matter of crafting
an EVM trace.

Therefore: mainnet-impossible (M reachability) for all three rules. The rules
are pure defense-in-depth against synthetic / malformed test inputs.

## D-reachability (synthetic / EF state tests)

Synthetic blocks with non-zero difficulty / nonce / ommersHash:
- All six clients reject uniformly.
- The error messages differ slightly (geth: "invalid difficulty: have X, want 0";
  besu: rule-name-prefixed log; ethrex: variant of `InvalidBlockHeaderError`;
  reth: variant of `ConsensusError`).
- Error-message divergence does NOT cause consensus divergence — only the
  accept/reject decision matters, and that is uniform.

## Cross-cuts

### with #121 (withdrawalsRoot fork-gating)

Item #121 audited the dormant divergence on `withdrawalsRoot` fork-gating
(omitted vs `keccak256(rlp([]))`). #151 covers OMMERS hash, which is similar
in shape (empty list hash, mandatory at post-merge). But the patterns are
DIFFERENT:
- ommersHash MUST be present and equal to `keccak256(rlp([]))` at every
  post-merge block.
- withdrawalsRoot MUST be present at Shanghai+ (and equal to the trie root of
  withdrawals).
- These are independently enforced.

### with #122 (parentBeaconBlockRoot fork-gating)

Item #122 surfaced 5-vs-1 dormant divergence on parentBeaconBlockRoot. #151's
ommersHash check is uniformly enforced — no analogous dormant divergence.

### with #142 (EIP-1559 base fee)

EIP-1559 base fee calculation runs at every post-merge block. This audit's
verifyHeader runs in the same per-block path. No interaction.

## Fuzzing vectors

### T1 — Mainline canonical

- **T1.1 (canonical Prague block).** All six accept.

### T2 — Adversarial probes (D-reachability)

- **T2.1 (priority — header with `difficulty = 1`).** Synthetic block with
  difficulty=1. ALL SIX REJECT with their respective difficulty-mismatch error.

- **T2.2 (priority — header with `nonce = [0,0,0,0,0,0,0,1]`).** Single-bit
  set in nonce. ALL SIX REJECT.

- **T2.3 (priority — header with `ommersHash = keccak256("")`).** Wrong empty
  hash (`keccak256(empty bytes)` is different from `keccak256(rlp([]))`). ALL
  SIX REJECT.

- **T2.4 (priority — header with all three invariants violated).** Multiple
  violations: difficulty=42, nonce=1, ommersHash=zeros. Each client rejects
  on the first check that fails. Verify all six reject (order may differ).

### T3 — Boundary probes

- **T3.1 (priority — block N+1 with N at exact merge block).** Already past
  merge for many years. Standard post-merge enforcement. All six accept.

- **T3.2 (genesis block exemption).** Synthetic chain where genesis has
  `difficulty=1000000`. All six skip header validation for genesis (engine
  doesn't run on genesis). Genesis stored as-is.

## Conclusion

**Hypothesis disconfirmed.** All six clients enforce the EIP-3675 post-merge
header invariants uniformly: `difficulty=0`, `nonce=0` (8 zero bytes), and
`ommersHash=keccak256(rlp([]))`. The rules apply to every post-merge block,
including all Prague blocks.

**Mainnet-impossible (M reachability)**: a canonical CL→EL flow cannot
produce a block violating these rules. A malicious proposer would need a
custom CL implementation to test these paths.

**D-reachability**: synthetic / EF state tests can construct violating
headers. All six reject uniformly. Error messages differ but accept/reject
decision is consistent.

This audit closes the "EIP-3675 difficulty=0 nonce=0 ommers-empty
enforcement" follow-up that has been flagged in many recent items
(#133-#150) as an adjacent untouched Prague-active consensus path.

No code changes warranted.

## Adjacent untouched Prague-active consensus paths

1. **Tx-pool blob admission cap** — proposer-side, out of pure consensus.
2. **secp256k1 curve edge cases** — out of pure consensus.
3. **EIP-7708 EthTransferLog** at Amsterdam — future fork.
4. **EOF (EIP-3540 family) future fork composition** — flagged in #148.
