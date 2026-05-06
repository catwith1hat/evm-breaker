# Fusaka — Ethereum Hard Fork

**Activation:** 2025-12-03 on mainnet (the second post-Pectra fork).
**Naming:** *Fusaka* = *Fulu* (consensus layer) + *Osaka* (execution layer).
The CL is named after the star Fulu (β Cassiopeiae); the EL takes the name
of a Devcon city, following the Devcon-naming convention used for EL
upgrades.

## Theme

Fusaka's headline change is **PeerDAS** (data availability sampling), which
unlocks the next ~8x of L2 blob throughput without raising every node's
bandwidth/storage. Beyond DAS, the fork ships several L1 hardening EIPs
(MODEXP bounds, transaction gas cap, RLP block-size cap), a few targeted
EVM additions (P-256 precompile, CLZ opcode), and operational changes
(`eth_config` JSON-RPC, eth/69 protocol, default gas-limit bump,
blob-parameter-only forks).

EL clients and CL clients ship synchronized changes; the bulk of the
core-spec work is on the EL side, while the CL absorbs PeerDAS plus a
small but consequential beacon-state change for proposer lookahead.

---

## Execution Layer (Osaka) changes

### EIP-7642 — eth/69: history expiry and simpler receipts

**Type:** Standards Track / Networking — devp2p.

Updates the `eth` wire protocol to version 69. Adds a "history serving
window" so clients can serve only blocks from a known horizon (post-Merge)
without breaking sync; removes the bloom filter from receipt messages on
the wire (the on-chain receipt format is unchanged for now, only the
protocol-level message). Enables operational history pruning without
forcing every node to keep pre-Merge data.

Consensus impact: low. The receipts trie root in the block header is not
affected — this is purely a wire-format / sync-protocol change. Audits
that touch receipt RLP or sync should re-verify post-Fusaka.

### EIP-7823 — Set upper bounds for MODEXP

**Type:** Standards Track / Core. **Requires:** EIP-198.

Caps MODEXP precompile inputs: each of `base_len`, `exp_len`, `mod_len` is
restricted to **8192 bits (1024 bytes)** maximum. Inputs exceeding the cap
are rejected: gas is consumed, no result is returned, no state changes
occur (the call appears as failed, like any precompile OOG / bad-input).

Consensus impact: medium. MODEXP gas accounting and reject behavior is in
the consensus path. Worth a cross-client audit at the boundary
(8192-bit-exact accepts; 8193-bit rejects).

### EIP-7825 — Transaction Gas Limit Cap

**Type:** Standards Track / Core.

A protocol-level cap of **2^24 = 16,777,216 gas** on any individual
transaction's `gasLimit`. Caller-side: any tx submitted with `gasLimit >
2^24` is invalid (rejected at admission and at block validation).

Motivation: as block gas limits rise (EIP-7935 raises the default to 60M;
research indicates pathologies don't bind below ~150M), a single tx
should never be able to consume an entire block. The cap is roughly the
average pre-Fusaka block size.

Consensus impact: high. Tx admission logic in every client must enforce
this. Block-level: a block containing a tx with `gasLimit > 2^24` is
invalid. Cross-cuts EIP-7623 floor (item #93/#136 in this project) and
intrinsic gas (item #64) audits — the cap is applied independently of
floor/intrinsic.

### EIP-7883 — MODEXP Gas Cost Increase

**Type:** Standards Track / Core. **Requires:** EIP-2565.

Raises MODEXP gas pricing:
- **Minimum gas: 200 → 500.**
- Increased multiplier for long exponents and large inputs.
- Removes the 1/3 discount introduced by EIP-2565.

The intent is to bring MODEXP gas cost in line with actual computation
cost; modern hardware makes EIP-2565's discount under-priced.

Consensus impact: medium. Gas accounting in the consensus path. Cross-cut
fuzz target: MODEXP at the 1024-bit boundary (with EIP-7823) where both
the cap and the new pricing apply.

### EIP-7918 — Blob base fee bounded by execution cost

**Type:** Standards Track / Core. **Requires:** EIP-4844, EIP-7840.

Imposes a proportional reserve price under blob fees, preventing the blob
fee market from collapsing to 1 wei when blob demand is sparse. The fee
adjustment algorithm now treats blocks as "over-target" when the
execution-cost reserve exceeds the nominal blob base fee.

Consensus impact: medium. Modifies `excess_blob_gas` accounting in block
validation. Cross-cuts items #45b, #89, #124 (excessBlobGas / fake_exponential)
and #136 (per-tx blob fee) — re-audit needed at Fusaka activation.

### EIP-7892 — Blob Parameter Only Hardforks

**Type:** Informational. **Requires:** EIP-7840.

Defines a mechanism for "BPO" forks: lightweight hard forks that adjust
**only** blob parameters (`MAX_BLOBS_PER_BLOCK`, `TARGET_BLOBS_PER_BLOCK`,
the EIP-4844 update fraction). Lets the network coordinate blob-count
increases (e.g., 6 → 9 → 12) without bundling them into multi-EIP forks.

Consensus impact: process / informational. Each future BPO is itself a
fork-gated change to constants; the EIP just standardizes how those
mini-forks are described and rolled out.

### EIP-7910 — `eth_config` JSON-RPC Method

**Type:** Standards Track / Interface.

Adds a JSON-RPC method that returns the client's current/next/last fork
configuration as a snapshot — fork name, block/timestamp, EIPs activated,
key parameters. Used by tooling to detect misconfigured clients before a
fork activation.

Consensus impact: none directly. But severe operational impact: if two
clients disagree on `eth_config`, they will fork at the next activation.
Worth a cross-client diff-audit on the structure of the response.

### EIP-7934 — RLP Execution Block Size Limit

**Type:** Standards Track / Core.

A 10 MiB cap on RLP-encoded block size, with a 2 MiB margin reserved for
beacon-block envelope on the CL side. Aligns the EL with the CL's gossip
limits (the libp2p gossipsub message size is ~10 MiB).

Consensus impact: medium. Block-level invariant, must be enforced at
validation. Pathological blocks just under 10 MiB become a fuzzing target
post-Fusaka. Cross-cut with EIP-7825 (per-tx cap) — both bound resource
consumption from different angles.

### EIP-7935 — Set default gas limit to 60M

**Type:** Informational.

Coordinates client teams to set the default gas-limit value to 60M
(previously ~45M typical default). Devnet stress testing targets 60M;
proposer behavior under sustained 60M load is the validated point.

Consensus impact: none directly (validators set their own limits via the
beacon-attribute `gas_limit` field). Operational: validators should
upgrade defaults, but block-level enforcement is just `gasUsed ≤ gasLimit`
which is unchanged.

### EIP-7939 — Count leading zeros (CLZ) opcode

**Type:** Standards Track / Core.

Adds a new EVM opcode `CLZ` (proposed at `0x1e`) that returns the count
of leading zero bits in the 256-bit stack-top value. Constant gas cost,
similar to `ADD` (3 gas).

Consensus impact: medium. New opcode → new dispatch table entry in every
client. Worth a fuzz audit on edge cases:
- `CLZ(0) = 256`.
- `CLZ(1) = 255`.
- `CLZ(2^255) = 0`.
- Boundary values across u256 alignment.
Pre-fork: opcode `0x1e` is INVALID (existing UNDEFINED behavior). Fork
boundary: must transition cleanly.

### EIP-7951 — secp256r1 (P-256) precompile

**Type:** Standards Track / Core.

Adds a precompiled contract at address **`0x100`** for ECDSA signature
verification on the secp256r1 curve (NIST P-256). Input layout: 160 bytes
(`hash || r || s || qx || qy`). Output: 32 bytes (`0x...01` for valid,
empty for invalid).

Motivation: enables device-native signing — Apple Secure Enclave, Android
Keystore, FIDO2/WebAuthn passkeys all use P-256. Smart-contract wallets
can verify these signatures cheaply, unlocking passkey-based account UX
without depending on RIP-7212 L2-only adoption.

Consensus impact: high. New precompile, new dispatch entry, library
choice (every client picks an ECDSA-P256 implementation — divergence
risk: subgroup checks, low-s rule, malleability handling, edge cases on
identity / point-at-infinity). Cross-cut with EIP-2 (low-s on tx sigs)
and item #143 (ECRECOVER three-way asymmetry) — this audit's
secp256k1-vs-EIP-7702 model now extends to a secp256r1 surface.

Worth a dedicated audit suite:
1. Library choice per client (likely splits across at least 3 families).
2. Subgroup check enforcement.
3. Low-s rule (or not — does P-256 verify accept high-s like ECRECOVER?).
4. Identity-point handling.
5. 160-byte input format edge cases (truncation, padding).

---

## Consensus Layer (Fulu) changes

### EIP-7594 — PeerDAS (Peer Data Availability Sampling)

**Type:** Standards Track / Core. **Requires:** EIP-4844.

The flagship CL change of Fusaka. Replaces "every node downloads every
blob" with "every node samples a small, deterministic subset of blob
data." Theoretical scaling: ~8x more blobs at the same per-node bandwidth.

**Mechanics:**
- Blobs are 1D-erasure-coded along the row axis, then split into "cells"
  (the smallest authenticatable unit, paired with cell KZG proofs).
- The blob/cell matrix is partitioned into **128 column subnets**.
- Each node deterministically custodies a subset of columns based on its
  node ID (full nodes: small custody; validators: scaled by validator
  count).
- Per-slot DAS: each node samples columns from peers; any 50% of columns
  reconstructs the full data matrix.

**Wire format change:**
- Blob-tx pool wrapper format updated: `tx_payload_body, wrapper_version,
  blobs, commitments, cell_proofs` (replaces the EIP-4844 wrapper).
- Senders pre-compute `cell_proofs` (otherwise block production would
  bottleneck on cell-proof generation).
- A new limit: **6 blobs per transaction** (enforced at submission, on
  receive, and during block production/validation).

**Consensus impact:** maximum. New gossip topology, new validation rules
on column subnets, new networking stack, new state-of-availability
predicate that determines block validity. Anything touching blob handling
in the CL needs re-audit at activation. Cross-cuts item #127 (blob
versioned-hash version byte), #129–#132 (BLS12-381 precompiles which
handle KZG verification), and #136 (per-tx blob fee — now applies to up
to 6 blobs/tx).

**Audit surfaces (CL side):**
- Cell KZG proof verification (`verify_cell_kzg_proof_batch`).
- Custody schedule determinism (per node-ID).
- Reconstruction logic (rebuilding a column from any 50% of cells).
- Block validity under partial sampling success.
- Peer scoring and ban thresholds for missing samples.
- Forking behavior when DAS check fails on a chain tip.

### EIP-7917 — Deterministic proposer lookahead

**Type:** Standards Track / Core.

Pre-calculates and stores the next-epoch proposer schedule in
`BeaconState.proposer_lookahead` at every epoch boundary. Length:
`(MIN_SEED_LOOKAHEAD + 1) * SLOTS_PER_EPOCH = 64` validator indices.

**Why this is needed:** before EIP-7917, the proposer schedule for epoch
N+1 was *not* fully predictable from state at epoch N — effective-balance
changes (slashings, penalties accumulating ≥ 1 ETH) within epoch N could
shift the schedule. After EIP-7251 (Pectra: MAX_EFFECTIVE_BALANCE 32 →
2048 ETH), this got worse: rewards, consolidations, and deposits can grow
EBs beyond 32 ETH within an epoch, creating more opportunities for
schedule manipulation ("EB grinding").

**Effect:**
- `get_beacon_proposer_index(state)` now reads from
  `state.proposer_lookahead[state.slot % SLOTS_PER_EPOCH]` instead of
  recomputing from the validator set on demand.
- At each epoch transition, `process_proposer_lookahead` shifts out the
  past epoch and appends the next epoch's pre-computed indices.
- The lookahead becomes provable via Merkle proof against the beacon
  block root → enables based preconfirmation protocols at L1.

**Consensus impact:** high. Beacon state schema change (new field,
state-root divergence on every block from activation onward). Per-epoch
processing function added. Every CL client must agree on the
`proposer_lookahead` content at every state.

**Audit surfaces (CL side):**
- Initialization at fork boundary (lookahead populated for current and
  next epoch from the pre-Fusaka state).
- Edge case at `get_beacon_proposer_indices(state, epoch=N+MIN_SEED_LOOKAHEAD+1)`
  when the validator set has churned.
- EB-grinding closure: verify the schedule is now genuinely deterministic
  (no EB-change input in epoch N affects N+1's lookahead).
- Off-by-one on the shift-and-append in `process_proposer_lookahead`.

### EIP-7594 networking-side consequences for the CL

Beyond the EIP-7594 spec text, the CL side absorbs:
- **`MAX_BLOBS_PER_BLOCK`** is decoupled from per-tx blob count via
  EIP-7594's 6-blobs/tx cap; the block-level cap is set independently and
  is the future BPO-fork knob.
- **Beacon block size** must stay under ~10 MiB gossip limit (paired
  with EIP-7934 on the EL side, which reserves 2 MiB for the beacon
  envelope).
- **Custody-schedule subscription** at startup: validators must
  subscribe to their custody column subnets before attesting; missing
  this means their attestations may be ignored/penalized.

---

## Cross-layer / informational summary

| EIP | Layer | Type | Consensus impact | Audit priority |
|-----|-------|------|------------------|---------------|
| 7594 | CL | Core | **High** — DAS, new blob distribution | High (PeerDAS) |
| 7642 | EL | Networking | Low — wire protocol | Low |
| 7823 | EL | Core | Medium — MODEXP bounds | Medium |
| 7825 | EL | Core | **High** — per-tx gas cap | High |
| 7883 | EL | Core | Medium — MODEXP gas | Medium |
| 7892 | EL | Informational | Process — BPO forks | Low |
| 7910 | Both | Interface | None directly | Low (operational) |
| 7917 | CL | Core | **High** — beacon-state schema change | High |
| 7918 | EL | Core | Medium — blob fee mechanics | Medium |
| 7934 | EL | Core | Medium — block-size cap | Medium |
| 7935 | EL | Informational | None — default gas-limit | Low |
| 7939 | EL | Core | Medium — new opcode | Medium |
| 7951 | EL | Core | **High** — new precompile (P-256) | High |

---

## Audit implications for this project

This project (`evm-breaker`) targets the EL. Fusaka adds the following
audit fronts to the existing Pectra/Prague backlog:

1. **EIP-7825 transaction gas-limit cap** — straightforward consensus
   constant. Cross-cut with #93 (EIP-7623 floor) and #64 (intrinsic
   pipeline). Mainline T1 vector: a tx with `gasLimit = 16_777_216` is
   accepted; `16_777_217` is rejected. Re-audit #64 / #93 with this cap
   in scope.
2. **EIP-7951 secp256r1 precompile (`0x100`)** — high priority. New
   precompile, new library choice per client. The audit pattern from
   #129–#132 (BLS12-381 across BLST/gnark-crypto/bls12_381) applies
   directly: identify each client's P-256 library, audit subgroup checks,
   identity handling, low-s rule, 160-byte input format.
3. **EIP-7939 CLZ opcode** — new dispatch entry. Standard opcode-audit
   recipe: source-to-source comparison of dispatch tables, gas constant,
   stack effects, edge cases (`CLZ(0) = 256`).
4. **EIP-7823 MODEXP upper bounds** — boundary-condition audit. The
   1024-byte cap composes with item #3 (Nethermind ModExp gas
   exponent=0/BitLen) and #22 (ModExp review). Pre/post boundary
   behaviour at 1024.0 and 1024.1 bytes.
5. **EIP-7883 MODEXP gas pricing** — re-pricing audit. Cross-cut with
   #3, #7 (EIP-7823 bounded), #22.
6. **EIP-7918 blob base fee floor** — new clamp on blob-fee mechanics.
   Cross-cut with item #45b (blob tx base-fee), #89 (fake_exponential
   overflow), #124 (cross-fork excessBlobGas), #136 (per-tx blob fee).
   Re-run those probes with the new reserve clamp active.
7. **EIP-7934 RLP block-size cap** — block-level validation. A new
   block-validity invariant alongside #114 (per-tx gasUsed) and #151
   (post-merge header invariants).
8. **EIP-7910 `eth_config`** — cross-client diff audit on JSON-RPC
   response shape. Not a chain-split risk per se, but an operational
   misconfiguration source.

For the CL audit project (see `BEACONBREAKER.md`), Fusaka's primary
targets are:
1. **EIP-7594 PeerDAS** — flagship audit surface. Cell KZG proof
   verification, custody-schedule determinism, reconstruction logic,
   wire-format change, 6-blob-per-tx cap enforcement.
2. **EIP-7917 proposer lookahead** — beacon-state schema change. Per-epoch
   processing function, fork-boundary initialization, EB-grinding closure
   verification, off-by-one on shift-and-append.

Both EL and CL audits should re-validate any item that touches blob
handling, MODEXP, or block-level invariants at Fusaka activation.

---

## References

- ethereum.org Fusaka roadmap: https://ethereum.org/roadmap/fusaka/
- Forkcast Fusaka tracker: https://forkcast.org/upgrade/fusaka
- Local EIP texts: `vendor/EIPs/EIPS/eip-{7594,7642,7823,7825,7883,7892,7910,7917,7918,7934,7935,7939,7951}.md`
- Consensus-spec Fulu directory: `consensus-specs/specs/fulu/` (when
  cloned for the BeaconBreaker project)
