# Bug Report — ethrex accepts blob versioned hash with 0x02 prefix (EIP-4844)

**Severity:** High  
**Component:** ethrex execution client (lambdaclass/ethrex)  
**Affected commit:** `7f263ba161` (latest `main` as of 2026-05-04)  
**Fork scope:** Cancun, Prague, and all subsequent forks  

---

## Summary

ethrex accepts type-3 (blob) transactions whose `blob_versioned_hashes` entries
have a first byte of `0x02`, violating [EIP-4844 §3](https://eips.ethereum.org/EIPS/eip-4844#blob-transaction):

> `versioned_hash = VERSIONED_HASH_VERSION_KZG || sha256(commitment)[1:]`
> where `VERSIONED_HASH_VERSION_KZG = 0x01`.

All other production clients (geth, erigon, besu, nethermind, reth) reject the
transaction. A validator running ethrex can propose a block containing such a
transaction; ethrex accepts the block while every other client rejects it —
causing a **consensus split**.

---

## Vulnerable code

**File:** `crates/vm/levm/src/constants.rs`, line 69

```rust
pub const VALID_BLOB_PREFIXES: [u8; 2] = [0x01, 0x02];
```

**File:** `crates/vm/levm/src/hooks/default_hook.rs`, lines 393-399

```rust
// (13) TYPE_3_TX_INVALID_BLOB_VERSIONED_HASH
for blob_hash in blob_hashes {
    let blob_hash = blob_hash.as_bytes();
    if blob_hash
        .first()
        .is_some_and(|first_byte| !VALID_BLOB_PREFIXES.contains(first_byte))
    {
        return Err(TxValidationError::Type3TxInvalidBlobVersionedHash.into());
    }
}
```

`VALID_BLOB_PREFIXES` includes `0x02`, which is not defined by any current or
planned EIP as a valid on-chain blob version byte. EIP-7594 (PeerDAS, Osaka)
introduces cell-level proofs at the network layer but does **not** change the
on-chain `versioned_hash` format — blobs still use `0x01`.

Note: `crates/common/types/constants.rs:11` separately defines the correct constant:

```rust
pub const VERSIONED_HASH_VERSION_KZG: u8 = 0x01;
```

but the LEVM validation does not use it.

---

## How all other clients handle this

| Client | Check | Verdict for 0x02 |
|---|---|---|
| geth | `IsValidVersionedHash: h[0] == 0x01` (`crypto/kzg4844/kzg4844.go:188`) | Reject |
| erigon | `h[0] != BlobCommitmentVersionKZG` (`kzg.go:32`) | Reject |
| besu | `versionId != SHA256_VERSION_ID` (`VersionedHash.java:25`) | Reject |
| nethermind | `[0] != KzgBlobHashVersionV1` (`TxValidator.cs:226`) | Reject |
| reth | `blob[0] != VERSIONED_HASH_VERSION_KZG` (`validation.rs:99`) | Reject |
| **ethrex** | `!VALID_BLOB_PREFIXES.contains(first_byte)` — includes `0x02` | **Accept** |

---

## Attack scenario

A validator with 32 ETH staked running ethrex as their execution client can:

1. Craft a type-3 transaction with a `blob_versioned_hash` whose first byte is
   `0x02` (and sign it with their own key).
2. Include it in a block they propose.
3. Broadcast the block to the network.

Result:
- ethrex nodes: **accept** the block (VALID_BLOB_PREFIXES permits 0x02).
- All other nodes: **reject** the block ("blob N has invalid hash version").

The network splits. Any ethrex-running validator is subject to this regardless
of user intent — a malicious blob transaction sender who knows the bug can
trigger it by targeting an ethrex proposer's mempool via the engine API (the
standard mempool also rejects 0x02 at the RPC level, but the same code path
is exercised during block import via `engine_newPayloadV4`).

---

## Proof of concept

A two-node Prague devnet (ethrex + geth) was run with Kurtosis. The following
was demonstrated:

1. A type-3 blob transaction with versioned hash prefix `0x02` was constructed
   and re-signed over the modified tx body.
2. The block containing this transaction was submitted to both ELs via
   `engine_newPayloadV4`.

**Output:**

```
Modified block hash: 0x15ccb0beffd1398bb75b9282e553d13180e1b73e1dba9e5329763e710743bcb8
Modified versioned hash (0x02-prefix):
  0x020657f37554c781402a22917dee2f75def7ab966d7b770905398eba3c444014

  ethrex → VALID
  geth   → INVALID: "blob 0 has invalid hash version"
```

The `stateRoot` in the payload is consistent because the demonstration
transaction is a simple self-send (no BLOBHASH opcode invocation), so the
execution result — nonce increment and gas deduction — is identical for 0x01
and 0x02 prefixes.

**Reproduction** (requires Kurtosis and Docker):

```bash
# Prerequisites: kurtosis CLI, docker, python3 with eth-account/ckzg/trie packages

cd items/127/kurtosis/
bash run.sh            # start ethrex+geth Prague devnet
python3 prove_fork.py  # demonstrate the split
```

See `kurtosis/prove_fork.py` for the full script.

---

## Impact

- **Consensus split**: any block proposed by an ethrex validator containing a
  `0x02`-prefix blob transaction is accepted by ethrex and rejected by all
  other clients.
- **Chain reorganisation / liveness failure**: the ethrex minority chain
  diverges; ethrex validators lose their block rewards; the attack is
  repeatable every slot a vulnerable ethrex validator proposes.
- **No patch needed on the attacker side**: the attacker only needs to submit a
  single malformed blob transaction and have it land in the block of an ethrex
  validator.

---

## Fix

Restrict `VALID_BLOB_PREFIXES` to the single spec-mandated value:

```rust
// crates/vm/levm/src/constants.rs
pub const VALID_BLOB_PREFIXES: [u8; 1] = [0x01];
```

Or, equivalently, inline the existing canonical constant:

```rust
// in default_hook.rs check:
if blob_hash.first() != Some(&VERSIONED_HASH_VERSION_KZG) {
    return Err(TxValidationError::Type3TxInvalidBlobVersionedHash.into());
}
```

If `0x02` is intended for a future fork (none currently planned), add a
fork-gate so it is only accepted after the relevant activation epoch.

---

## Timeline

- 2026-05-02: vulnerability identified via cross-client source audit.
- 2026-05-04: live consensus split confirmed on Kurtosis devnet (ethrex v11.0.0-rc.1 / geth).
- 2026-05-04: this report prepared.
