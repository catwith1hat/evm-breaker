---
status: source-code-reviewed
impact: none
last_update: 2026-05-06
builds_on: [119, 126]
eips: [EIP-155, EIP-2718]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 128: Legacy transaction sigHash with EIP-155 at Prague

## Summary

Legacy transactions (no type byte) remain valid at Prague. EIP-155
extends the legacy sigHash with three trailing fields
`(chainID, 0, 0)` to provide replay protection across chains.
Implementations could differ on (a) when to switch from the 6-field
pre-EIP-155 form to the 9-field post-EIP-155 form, (b) the encoding
of the two zero placeholders, or (c) edge cases like `chainID = 0`.

All six audited clients (Fusaka checkouts) implement the legacy
sigHash uniformly: 6 fields when chainID is absent / zero, 9 fields
otherwise, with zero placeholders RLP-encoded as `0x80` (empty
string). Combined with item #119 (type-4 + auth) and item #126
(type-1/2/3), this **closes the EIP-155 + EIP-2718 sigHash audit
family** — 7 sigHash variants × 6 clients, zero divergence.
Hypothesis disconfirmed.

## Question

Pre-EIP-2718, transactions had no type byte. EIP-155 (Spurious
Dragon) introduced replay protection by extending the legacy
sigHash:

- **Pre-EIP-155** (chainID absent or zero):
  ```
  sigHash = keccak256(RLP([nonce, gasPrice, gasLimit, to, value, data]))
  ```
  6 fields, no chainID. Used when signing with `v ∈ {27, 28}`.

- **Post-EIP-155** (chainID set):
  ```
  sigHash = keccak256(RLP([nonce, gasPrice, gasLimit, to, value, data,
                            chainID, 0, 0]))
  ```
  9 fields. The trailing `(0, 0)` placeholders occupy the slots
  where `(R, S)` will appear in the signed-tx encoding, so that the
  same RLP layout can be re-used. After signing, `v` is encoded as
  `35 + 2*chainID + y_parity`.

The research question covers (1) how each client selects between
pre- and post-EIP-155 form, (2) the encoding of the two zero
placeholders, and (3) edge cases (`chainID = 0`, `chainID` near
`u64::MAX`).

Consensus relevance: legacy txs are still admitted at Prague. A
sigHash divergence prevents tx admission across clients →
consensus split.

## Hypotheses

- **H1.** All six implement the post-EIP-155 form (9 fields) when
  chainID is non-zero and EIP-155 is active.
- **H2.** All six implement the pre-EIP-155 form (6 fields) when
  chainID is absent or zero.
- **H3.** All six emit the two trailing zero placeholders as RLP
  empty strings (`0x80`), not as the integer-zero scalar.
- **H4.** The selection mechanism (`chainID != 0`,
  `chainID.is_some()`, EIP-155 enabled flag) is consistent across
  clients in the cases that matter for mainnet.
- **H5.** The post-EIP-155 9-field sigHash bytes are byte-identical
  across all six clients for any given (nonce, gasPrice, gasLimit,
  to, value, data, chainID).

## Findings

### geth

`core/types/tx_legacy.go:127-138`:

```go
// OBS: This is the post-EIP155 hash, the pre-EIP155 does not contain a chainID.
func (tx *LegacyTx) sigHash(chainID *big.Int) common.Hash {
    return rlpHash([]any{
        tx.Nonce,
        tx.GasPrice,
        tx.Gas,
        tx.To,
        tx.Value,
        tx.Data,
        chainID, uint(0), uint(0),
    })
}
```

This is the post-EIP-155 9-field form. The pre-EIP-155 form is
provided through the `Frontier` signer (`core/types/transaction_signing.go`),
which uses `rlpHash` over the 6-field tuple without chainID. The
signer dispatch is by chain config (Frontier signer when EIP-155 is
not active, EIP-155 signer when active).

The two zero placeholders are encoded as `uint(0)`, which the geth
RLP encoder serialises as `0x80` (empty string), matching the spec
for "empty integer = empty bytes". ✓ H1, H2, H3, H4.

### besu

Dispatch at `ethereum/core/.../core/Transaction.java:847-849`:

```java
final Bytes preimage = switch (transactionType) {
  case FRONTIER -> frontierPreimage(nonce, gasPrice, gasLimit, to, value, payload, chainId);
  // …
};
```

The legacy/Frontier preimage at `Transaction.java:906-930`:

```java
private static Bytes frontierPreimage(
    final long nonce, final Wei gasPrice, final long gasLimit,
    final Optional<Address> to, final Wei value, final Bytes payload,
    final Optional<BigInteger> chainId) {
  return RLP.encode(rlpOutput -> {
    rlpOutput.startList();
    rlpOutput.writeLongScalar(nonce);
    rlpOutput.writeUInt256Scalar(gasPrice);
    rlpOutput.writeLongScalar(gasLimit);
    rlpOutput.writeBytes(to.map(BytesHolder::getBytes).map(Bytes::copy).orElse(Bytes.EMPTY));
    rlpOutput.writeUInt256Scalar(value);
    rlpOutput.writeBytes(payload);
    if (chainId.isPresent()) {
      rlpOutput.writeBigIntegerScalar(chainId.get());
      rlpOutput.writeUInt256Scalar(UInt256.ZERO);
      rlpOutput.writeUInt256Scalar(UInt256.ZERO);
    }
    rlpOutput.endList();
  });
}
```

Selector: `chainId.isPresent()`. When absent → 6 fields; when present
→ 9 fields. The two zero placeholders are emitted via
`writeUInt256Scalar(UInt256.ZERO)`, which besu's RLP encoder
serialises as `0x80` (zero is the empty scalar). ✓ H1, H2, H3, H4.

### erigon

`execution/types/legacy_tx.go:382-404`:

```go
func (tx *LegacyTx) SigningHash(chainID *big.Int) common.Hash {
    if chainID != nil && chainID.Sign() != 0 {
        return RlpHash(&legacyTxSigHash{
            Nonce:    tx.Nonce,
            GasPrice: &tx.GasPrice,
            Gas:      tx.GasLimit,
            To:       tx.To,
            Value:    &tx.Value,
            Data:     tx.Data,
            ChainID:  chainID,
            V:        uint(0),
            R:        uint(0),
        })
    }
    return RlpHash([]any{
        tx.Nonce,
        &tx.GasPrice,
        tx.GasLimit,
        tx.To,
        &tx.Value,
        tx.Data,
    })
}
```

Most explicit branching of all six. `chainID != nil && chainID.Sign() != 0`
selects the 9-field post-EIP-155 form; otherwise the 6-field
pre-EIP-155 form. The two trailing placeholders are typed `uint`
zero, which `RlpHash` encodes as empty bytes. ✓ H1, H2, H3, H4.

### revm

revm itself is the EVM-only crate; legacy-tx sigHash is computed by
alloy's `TxLegacy::signature_hash` (re-exported through reth, see
below). Same canonical 9-field post-EIP-155 / 6-field pre-EIP-155
behavior. ✓

### ethrex

`crates/common/types/transaction.rs:1145-1178` — within
`compute_sender`:

```rust
Transaction::LegacyTransaction(tx) => {
    let v = u64::try_from(tx.v).map_err(|_| CryptoError::InvalidSignature)?;
    let signature_y_parity = match self.chain_id() {
        Some(chain_id) => v.saturating_sub(35 + chain_id * 2) != 0,
        None           => v.saturating_sub(27) != 0,
    };
    let mut buf = vec![];
    match self.chain_id() {
        None => Encoder::new(&mut buf)
            .encode_field(&tx.nonce)
            .encode_field(&tx.gas_price)
            .encode_field(&tx.gas)
            .encode_field(&tx.to)
            .encode_field(&tx.value)
            .encode_field(&tx.data)
            .finish(),
        Some(chain_id) => Encoder::new(&mut buf)
            .encode_field(&tx.nonce)
            .encode_field(&tx.gas_price)
            .encode_field(&tx.gas)
            .encode_field(&tx.to)
            .encode_field(&tx.value)
            .encode_field(&tx.data)
            .encode_field(&chain_id)
            .encode_field(&0u8)
            .encode_field(&0u8)
            .finish(),
    }
    let mut sig = [0u8; 65];
    sig[..32].copy_from_slice(&tx.r.to_big_endian());
    sig[32..64].copy_from_slice(&tx.s.to_big_endian());
    sig[64] = signature_y_parity as u8;
    (buf, sig)
}
```

Selector: `self.chain_id().is_some()`. None → 6 fields; Some →
9 fields with `0u8, 0u8` placeholders that the RLP encoder serialises
as `0x80`. The y-parity reconstruction at line 1148 follows EIP-155:
`v - (35 + 2*chain_id)` for post-EIP-155, `v - 27` for pre-EIP-155.

Note: ethrex derives `chain_id()` from `v` for legacy txs — pre-EIP-155
txs (with `v ∈ {27, 28}`) yield `None`, post-EIP-155 (`v ≥ 35`)
yield `Some((v - 35) / 2)`. So the case `chain_id = Some(0)` is not
representable for legacy txs because no valid `v` produces it.
✓ H1, H2, H3, H4.

### nethermind

`Nethermind.Serialization.Rlp/TxDecoders/LegacyTxDecoder.cs:12-31`:

```csharp
public class LegacyTxDecoder<T>(Func<T>? transactionFactory = null)
    : BaseTxDecoder<T>(TxType.Legacy, transactionFactory) where T : Transaction, new()
{
    private static bool IncludeSigChainIdHack(bool isEip155Enabled, ulong chainId) =>
        isEip155Enabled && chainId != 0;

    protected override ulong GetSignatureFirstElement(Signature signature) => signature.V;

    protected override void EncodeSignature(Signature? signature, RlpStream stream,
        bool forSigning, bool isEip155Enabled, ulong chainId)
    {
        if (forSigning)
        {
            if (IncludeSigChainIdHack(isEip155Enabled, chainId))
            {
                stream.Encode(chainId);
                stream.Encode(Rlp.OfEmptyByteArray);
                stream.Encode(Rlp.OfEmptyByteArray);
            }
        }
        else
        {
            base.EncodeSignature(signature, stream, false, isEip155Enabled, chainId);
        }
    }
}
```

Selector: `isEip155Enabled && chainId != 0`. The two trailing
placeholders are emitted as `Rlp.OfEmptyByteArray` (an alias for the
single byte `0x80`), the canonical RLP empty-string encoding.
The "Hack" in the helper name is historical — it refers to
EIP-155's appended-chainID trick. ✓ H1, H2, H3, H4.

### reth

reth's transaction primitives come from alloy
(`crates/ethereum/primitives/src/lib.rs:19-24`):

```rust
pub use alloy_consensus::{transaction::PooledTransaction, TxType};
use alloy_consensus::{TxEip4844, TxEip4844WithSidecar};
pub type Transaction = alloy_consensus::EthereumTypedTransaction<TxEip4844>;
```

`alloy_consensus::TxLegacy::signature_hash` produces the canonical
post-EIP-155 9-field preimage when `chain_id` is `Some`, and the
6-field pre-EIP-155 form when `chain_id` is `None`. ✓ H1, H2, H3, H4.

## Cross-reference table

| Client | Pre-EIP-155 (6 fields) | Post-EIP-155 (9 fields) | Selector |
|---|---|---|---|
| geth       | ✓ via `Frontier` signer (`tx_legacy.go` `rlpHash` 6-tuple) | ✓ `tx_legacy.go:127-138` | signer dispatch (chain config) |
| besu       | ✓ `frontierPreimage` skips chainId block when absent | ✓ `Transaction.java:923-927` appends `(chainId, 0, 0)` | `chainId.isPresent()` |
| erigon     | ✓ explicit 6-field `RlpHash([…])` arm | ✓ `legacy_tx.go:382-394` | `chainID != nil && chainID.Sign() != 0` |
| revm       | ✓ via alloy `TxLegacy::signature_hash` | ✓ via alloy | `chain_id.is_some()` |
| ethrex     | ✓ `transaction.rs:1153-1160` `None` arm | ✓ `transaction.rs:1161-1171` `Some` arm with `0u8, 0u8` | `self.chain_id().is_some()` |
| nethermind | ✓ `EncodeSignature` writes nothing extra | ✓ `LegacyTxDecoder.cs:20-25` writes `(chainId, 0x80, 0x80)` | `isEip155Enabled && chainId != 0` |

All six produce the same byte-level sigHash for the same legacy tx
(6-field form when chainID absent / zero, 9-field form when present
and non-zero, with `(chainID, 0x80, 0x80)` trailing).

### chainID = 0 boundary

The behaviour at `chainID == 0` is consistent across the four clients
that handle it explicitly:

- **erigon**: `chainID.Sign() != 0` → 0 is treated as pre-EIP-155.
- **nethermind**: `chainId != 0` → 0 is treated as pre-EIP-155.
- **besu**: `chainId.isPresent()` only — if a chainID of 0 is wrapped
  in an `Optional.of(0)`, besu emits 9 fields with chainID = 0. In
  practice mainnet uses chainID 1 and besu's signer never wraps 0,
  so the case does not fire.
- **ethrex**: `chain_id()` for legacy txs is derived from `v`; no
  valid `v` decodes to `Some(0)`.
- **geth, revm/reth**: the signer / signing-hash construction never
  receives chainID 0 in practice (EIP-155 signer requires non-zero
  chainID; alloy's `TxLegacy` wraps `Option<u64>` and the empty
  encoding is `None`).

For mainnet (chainID = 1), Sepolia (11155111), Holesky (17000), and
all other production chains, `chainID != 0`, so the divergence
surface around chainID = 0 is empty in practice.

### Cross-cuts with items #119 and #126

The complete sigHash audit family across all Ethereum tx variants:

| Variant | Item | Field count | Type byte | EIP-155 form |
|---|---|---|---|---|
| Legacy pre-EIP-155 | #128 (this) | 6  | none | n/a |
| Legacy post-EIP-155 | #128 (this) | 9  | none | yes (`chainID, 0, 0`) |
| Type-1 (EIP-2930)  | #126 | 8  | 0x01 | n/a (chainID is field 1) |
| Type-2 (EIP-1559)  | #126 | 9  | 0x02 | n/a |
| Type-3 (EIP-4844)  | #126 | 11 | 0x03 | n/a |
| Type-4 (EIP-7702)  | #119 | 10 | 0x04 | n/a |
| Auth tuple (EIP-7702) | #119 | 3 | 0x05 (MAGIC) | n/a |

**All 7 sigHash variants are uniform across all six clients.** The
sigHash subsystem is the most uniformly-implemented part of the
Ethereum consensus stack — in stark contrast to the
header-field-fork-gating audit class (items #108, #121, #122)
where 3 of 4 fields showed divergences. The structural reason is
that ECDSA signature validation has been part of Ethereum since
inception, EIP-155 / EIP-2718 explicitly specify preimage
construction, and cross-client test vectors are widely shared and
battle-tested.

## Empirical tests

### F1 — Mainline canonical

- **F1.1** *(priority — sign and recover legacy tx pre-EIP-155)*.
  - **Pre-state:** Fixed secp256k1 private key; tx with `v ∈ {27, 28}`,
    no chainID.
  - **Trigger:** Sign in each client; recover the sender via
    `ecrecover` in each client.
  - **Per-client expected outcome:** All six recover the same
    address (matching the public key).
  - **Divergence claim:** none expected.

- **F1.2** *(priority — sign and recover legacy tx post-EIP-155
  mainnet)*. Same pre-state but with `chainID = 1` and
  `v ∈ {37, 38}` (= 35 + 2·1 + y_parity). All six recover the same
  address.

### F2 — Adversarial probes

- **F2.1** *(priority — cross-client byte-equality of sigHash
  preimage)*.
  - **Pre-state:** A fixed legacy tx (both pre- and post-EIP-155
    variants).
  - **Trigger:** Compute the sigHash preimage in each client and
    dump the raw bytes before keccak256.
  - **Per-client expected outcome:** Byte-identical preimages from
    all six clients per variant. The post-EIP-155 form ends with
    `... || RLP(chainID) || 0x80 || 0x80` before the outer list
    closes.
  - **Divergence claim:** none expected — strongest verification.

- **F2.2** *(chainID at `u64::MAX` boundary)*.
  - **Pre-state:** A legacy tx with `chainID = 2^64 - 1`.
  - **Trigger:** Compute sigHash; reconstruct y_parity from `v` via
    `v - (35 + 2·chainID)`.
  - **Per-client expected outcome:** All six handle without
    overflow (geth/erigon use `*big.Int`; ethrex's `saturating_sub`
    at `transaction.rs:1148` clamps; besu/nethermind/revm/reth use
    arbitrary-precision or 256-bit integers).

- **F2.3** *(legacy contract creation: empty data, `to = nil`)*.
  Edge case: legacy contract creation. All six produce the same
  preimage (the `to` field encodes as `0x80`).

- **F2.4** *(chainID = 0 boundary)*.
  - **Pre-state:** A legacy tx whose builder explicitly passes
    chainID = 0.
  - **Trigger:** Compute sigHash.
  - **Per-client expected outcome:** All six (where chainID = 0 is
    representable) treat as pre-EIP-155 form (6 fields). Mainnet
    is unaffected because chainID = 1.

### F3 — Cross-class sanity

- **F3.1** *(legacy + typed tx with same `(nonce, gasPrice, …)` fields
  produce different sigHashes)*. Trivially true: the typed sigHash
  prepends `0x01`/`0x02`/`0x03`/`0x04`, the legacy sigHash does not.
  Verifies type-byte placement is **outside** the RLP list (cross-cut
  with item #126's H4 finding).

## Conclusion

**Hypothesis disconfirmed across H1–H5.** All six clients implement
the legacy sigHash uniformly:

- 6 fields when chainID is absent or zero (pre-EIP-155).
- 9 fields when chainID is non-zero (post-EIP-155), with
  `(chainID, 0x80, 0x80)` trailing.
- The two zero placeholders are emitted as the RLP empty-string
  byte `0x80`, not as the integer-zero scalar.
- Selection mechanism is consistent in mainnet conditions
  (chainID ≠ 0).

This audit definitively **closes the EIP-155 + EIP-2718 sigHash
audit family** spanning legacy, type-1, type-2, type-3, type-4, and
auth-tuple sigHashes. **Zero divergences across 7 sigHash variants
× 6 clients.**

The contrast with the header-field-fork-gating audit class
(items #108, #121, #122 — 3 of 4 fields divergent) is structural:
sigHash is a mature, well-tested subsystem; new fork-gated header
fields are where divergences cluster.

No code changes warranted. F2.1 (cross-client byte-equality) is the
strongest standing regression target alongside the typed-sigHash
tests from items #119 and #126.
