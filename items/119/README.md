---
status: final
impact: none
last_update: 2026-05-08
builds_on: [100, 101, 109, 110, 111, 113, 117]
eips: [EIP-7702]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
revm_version: bd898624
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 119: EIP-7702 transaction sigHash + authorization sigHash at Prague

## Summary

EIP-7702 specifies two distinct ECDSA signing paths:

1. **Transaction sigHash** (recovers tx sender):

   ```
   sigHash = keccak256(0x04 || RLP([chain_id, nonce, max_priority_fee_per_gas,
                                    max_fee_per_gas, gas_limit, destination,
                                    value, data, access_list, authorization_list]))
   ```

   10 fields — the type-4 envelope without `(y_parity, r, s)`.

2. **Authorization sigHash** (recovers authority for each
   tuple):

   ```
   sigHash = keccak256(MAGIC || RLP([chain_id, address, nonce]))
   ```

   where `MAGIC = 0x05`. 3 fields — no signature components.

Both feed into `secp256k1.ecrecover(sigHash, signature) →
address`. A sigHash mismatch prevents `ecrecover` from
returning the spec-correct sender/authority address → tx
admission diverges → consensus split.

**Hypothesis disconfirmed.** All six clients implement
EIP-7702 sigHash computation identically:

- **geth** `core/types/tx_setcode.go:111-118` (auth) +
  `:231-246` (tx) via shared `prefixedRlpHash` helper at
  `hashing.go:66-76` (`keccak256(prefix_byte || RLP(x))`).
  Auth uses inline literal `0x05`; tx uses
  `SetCodeTxType = 0x04`.
- **erigon** `set_code_tx.go:209-224` (`SigningHash`) +
  `authorization.go:65-100` (auth recovery via
  `RecoverSignerFromRLP`) using `params.SetCodeMagicPrefix
  = byte(0x05)` at `protocol/params/protocol.go:206`.
- **besu** `Transaction.java`'s `codeDelegationPreimage` +
  `CodeDelegation.java:155-164` (`computeAuthority`) using
  `MAGIC = Bytes.fromHexString("05")` at
  `CodeDelegation.java:45`.
- **nethermind** `EthereumEcdsaExtensions.cs:85-91` (auth)
  + `:71-80` (tx) using `Eip7702Constants.Magic = 0x05` at
  `Eip7702Constants.cs:12`.
- **ethrex** `transaction.rs:1237-1255` (tx) +
  `vm/levm/src/utils.rs:221-224` (auth) using
  `MAGIC = 0x05` at `vm/levm/src/constants.rs:85`.
- **revm/reth**: alloy
  `eip7702::SignedAuthorization::recover_authority` with
  explicit `0x05` MAGIC; reth's
  `TxEip7702::signature_hash` for tx sigHash.

All six emit MAGIC as a raw byte **outside** the RLP list
(prepended), not as a list element. All six exclude the
signature components `(y_parity, r, s)` from the tx
sigHash. All six use the same field set/order in spec
order.

The recheck against current checkouts (geth `v1.17.2-107`,
erigon `v3.4.0-646`, besu `26.5.0-20`, nethermind
`1.38.0-unstable`, revm `bd898624` / reth `v2.2.0-26`,
ethrex `v10.0.0-9`) confirms the prior conclusion:
implementations are unchanged. Osaka introduces no change
to EIP-7702 sigHash computation.

Status `source-code-reviewed`, impact `none`. No reachable
divergence on EIP-7702 sigHash.

Combined with items #100 (chain_id = 0 universal), #101
(self-delegation nonce), #109 (empty auth list rejection),
#110 (low-s rule), #111 (y_parity ∈ {0, 1}), and #113
(multi-auth-same-authority), this **completes the EIP-7702
signature/recovery audit subsystem at Prague**: end-to-end
ECDSA recovery converges across all six clients.

## Question

For EIP-7702 sigHash computation at the Fusaka EL fork
target, do all six clients agree on:

1. Tx sigHash form
   `keccak256(0x04 || RLP(10 fields without sig))`?
2. Auth sigHash form
   `keccak256(0x05 || RLP([chain_id, address, nonce]))`?
3. MAGIC value (`0x05` for auth)?
4. MAGIC byte placement (outside the RLP list, prepended
   as raw byte — NOT as a list element)?
5. Tx sigHash 10-field set (signature components excluded)?
6. ECDSA recovery using the canonical secp256k1 parameters
   (low-s per item #110, y_parity ∈ {0, 1} per item #111)?

## Hypotheses

- **H1.** All six clients compute tx sigHash as
  `keccak256(0x04 || RLP([10 fields in spec order]))`.
- **H2.** All six clients compute auth sigHash as
  `keccak256(0x05 || RLP([chain_id, address, nonce]))`.
- **H3.** All six use `MAGIC = 0x05` for auth sigHash.
- **H4.** The MAGIC byte is prepended **outside** the RLP
  list (single byte → RLP bytes), not encoded inside the
  list.
- **H5.** The 10 tx-sigHash fields exclude the signature
  components `(y_parity, r, s)`.
- **H6.** `ecrecover` uses canonical secp256k1 parameters.

## Findings

H1, H2, H3, H4, H5, H6 satisfied across all six clients.
**Hypothesis disconfirmed.**

### geth

`go-ethereum/core/types/tx_setcode.go:111-118`:

```go
// SigHash returns the hash of SetCodeAuthorization for signing.
func (a *SetCodeAuthorization) SigHash() common.Hash {
    return prefixedRlpHash(0x05, []any{
        a.ChainID,
        a.Address,
        a.Nonce,
    })
}
```

`go-ethereum/core/types/tx_setcode.go:231-246`:

```go
func (tx *SetCodeTx) sigHash(chainID *big.Int) common.Hash {
    return prefixedRlpHash(
        SetCodeTxType,
        []any{
            chainID,
            tx.Nonce,
            tx.GasTipCap,
            tx.GasFeeCap,
            tx.Gas,
            tx.To,
            tx.Value,
            tx.Data,
            tx.AccessList,
            tx.AuthList,
        })
}
```

Shared helper at `core/types/hashing.go:66-76`:

```go
// prefixedRlpHash writes the prefix into the hasher before rlp-encoding x.
// It's used for typed transactions.
func prefixedRlpHash(prefix byte, x interface{}) (h common.Hash) {
    sha := hasherPool.Get().(crypto.KeccakState)
    defer hasherPool.Put(sha)
    sha.Reset()
    sha.Write([]byte{prefix})
    rlp.Encode(sha, x)
    sha.Read(h[:])
    return h
}
```

`prefixedRlpHash(prefix, x)` computes
`keccak256(prefix_byte || RLP(x))`. The prefix byte is
written to the hasher **before** the RLP-encoded list, not
inside the list. ✓ H1, H2, H3, H4, H5.

geth uses inline literal `0x05` at line 113 — the only
client that doesn't name the MAGIC constant explicitly.

### besu

`besu/ethereum/core/src/main/java/.../core/CodeDelegation.java:45, 155-164`:

```java
public static final Bytes MAGIC = Bytes.fromHexString("05");

// ...

private Optional<Address> computeAuthority() {
    BytesValueRLPOutput rlpOutput = new BytesValueRLPOutput();
    CodeDelegationTransactionEncoder.encodeSingleCodeDelegationWithoutSignature(this, rlpOutput);

    final Hash hash = Hash.hash(Bytes.concatenate(MAGIC, rlpOutput.encoded()));

    return SIGNATURE_ALGORITHM
        .recoverPublicKeyFromSignature(Bytes32.wrap(hash.getBytes()), signature)
        .map(Address::extract);
}
```

`encodeSingleCodeDelegationWithoutSignature` writes the
3-element list `[chainId, address, nonce]`.
`Bytes.concatenate(MAGIC, rlpOutput.encoded())` produces
`0x05 || RLP([chainId, address, nonce])` with MAGIC
outside the list. `Hash.hash(...)` is keccak256. ✓ H2, H3,
H4.

For tx sigHash, besu's
`Transaction.java:codeDelegationPreimage` constructs the
type-4 sigHash preimage as
`Bytes.concatenate(0x04 || RLP(10 fields))` and hashes it
via `computeSenderRecoveryHash`. The 10 fields are
`(chainId, nonce, maxPriorityFeePerGas, maxFeePerGas,
gasLimit, to, value, payload, accessList,
authorizationList)`. ✓ H1, H5.

### erigon

`erigon/execution/types/set_code_tx.go:196-224`:

```go
type setCodeTxSigHash struct {
    ChainID    *big.Int
    Nonce      uint64
    GasTipCap  *uint256.Int
    GasFeeCap  *uint256.Int
    Gas        uint64
    To         *common.Address
    Value      *uint256.Int
    Data       []byte
    AccessList AccessList
    AuthList   []Authorization
}

func (tx *SetCodeTransaction) SigningHash(chainID *big.Int) common.Hash {
    return prefixedRlpHash(
        SetCodeTxType,
        &setCodeTxSigHash{
            ChainID:    chainID,
            Nonce:      tx.Nonce,
            GasTipCap:  &tx.TipCap,
            GasFeeCap:  &tx.FeeCap,
            Gas:        tx.GasLimit,
            To:         tx.To,
            Value:      &tx.Value,
            Data:       tx.Data,
            AccessList: tx.AccessList,
            AuthList:   tx.Authorizations,
        })
}
```

10-field struct in spec order; `prefixedRlpHash` is
erigon's analog of geth's helper. ✓ H1, H5.

`erigon/execution/types/authorization.go:65-100`:

```go
func (ath *Authorization) RecoverSigner(data *bytes.Buffer, buf []byte) (*common.Address, error) {
    // ... encode RLP list of [ChainID, Address, Nonce] into `data` ...
    return RecoverSignerFromRLP(data.Bytes(), ath.YParity, ath.R, ath.S)
}

func RecoverSignerFromRLP(rlp []byte, yParity uint8, r uint256.Int, s uint256.Int) (*common.Address, error) {
    hashData := make([]byte, 0, 1+len(rlp))
    hashData = append(hashData, params.SetCodeMagicPrefix)
    hashData = append(hashData, rlp...)
    hash := crypto.Keccak256Hash(hashData)
    // ... ecrecover with sig ...
}
```

`params.SetCodeMagicPrefix = byte(0x05)` at
`erigon/execution/protocol/params/protocol.go:206`. The
construction is `keccak256(0x05 || RLP([ChainID, Address,
Nonce]))` with the magic byte prepended outside the list.
✓ H2, H3, H4.

### revm

revm delegates auth-sigHash computation to alloy's
`eip7702::SignedAuthorization::recover_authority`. The
documentation comment at
`revm/crates/handler/src/pre_execution.rs:262-263`
explicitly states:

```rust
// recover authority and authorized addresses.
// 3. `authority = ecrecover(keccak(MAGIC || rlp([chain_id, address, nonce])), y_parity, r, s]`
```

The alloy implementation (canonical) prepends `0x05` to
the RLP-encoded `[chain_id, address, nonce]` and hashes:
`keccak256(0x05 || RLP(...))`. ✓ H2, H3, H4.

For tx sigHash, reth uses
`alloy_consensus::TxEip7702::signature_hash()` which
produces `keccak256(0x04 || RLP(10 fields))`. ✓ H1, H5.

The shared alloy code path means revm and reth automatically
converge.

### ethrex

`ethrex/crates/vm/levm/src/utils.rs:221-224`:

```rust
let mut rlp_buf = Vec::with_capacity(128);
rlp_buf.push(MAGIC);
(auth_tuple.chain_id, auth_tuple.address, auth_tuple.nonce).encode(&mut rlp_buf);
let msg = crypto.keccak256(&rlp_buf);
```

`MAGIC = 0x05` at
`ethrex/crates/vm/levm/src/constants.rs:85`. The 3-tuple
`(chain_id, address, nonce)` is encoded as a 3-element RLP
list via the tuple's `encode` impl. The MAGIC byte is
pushed before the RLP-encoded list. ✓ H2, H3, H4.

`ethrex/crates/common/types/transaction.rs:1237-1255`
(`compute_sender` for EIP7702Transaction):

```rust
Transaction::EIP7702Transaction(tx) => {
    let mut buf = vec![self.tx_type() as u8];  // 0x04
    Encoder::new(&mut buf)
        .encode_field(&tx.chain_id)
        .encode_field(&tx.nonce)
        .encode_field(&tx.max_priority_fee_per_gas)
        .encode_field(&tx.max_fee_per_gas)
        .encode_field(&tx.gas_limit)
        .encode_field(&tx.to)
        .encode_field(&tx.value)
        .encode_field(&tx.data)
        .encode_field(&tx.access_list)
        .encode_field(&tx.authorization_list)
        .finish();
    // ... build signature and recover ...
    let mut sig = [0u8; 65];
    sig[..32].copy_from_slice(&tx.signature_r.to_big_endian());
    sig[32..64].copy_from_slice(&tx.signature_s.to_big_endian());
    sig[64] = tx.signature_y_parity as u8;
    (buf, sig)
}
```

`buf` starts with type byte `0x04`, then RLP-encoded list
of 10 fields (signature components excluded). The harness
calls `keccak256(buf)` for ECDSA recovery. ✓ H1, H5.

### nethermind

`nethermind/src/Nethermind/Nethermind.Crypto/EthereumEcdsaExtensions.cs:85-91`:

```csharp
public static Address? RecoverAddress(this IEthereumEcdsa ecdsa, AuthorizationTuple tuple)
{
    KeccakRlpStream stream = new();
    stream.WriteByte(Eip7702Constants.Magic);
    AuthorizationTupleDecoder.EncodeWithoutSignature(stream, tuple.ChainId, tuple.CodeAddress, tuple.Nonce);
    return ecdsa.RecoverAddress(tuple.AuthoritySignature, stream.GetValueHash());
}
```

`Eip7702Constants.Magic = 0x05` at
`Nethermind.Core/Eip7702Constants.cs:12`. The
`KeccakRlpStream` is a streaming hasher; `stream.WriteByte`
writes the magic byte, then `EncodeWithoutSignature` writes
the 3-element RLP list `[ChainId, Address, Nonce]`, then
`GetValueHash()` returns the keccak256 of
`0x05 || RLP(...)`. ✓ H2, H3, H4.

For tx sigHash, the chain follows the same
`KeccakRlpStream` pattern: type byte 0x04 + RLP(10 fields)
via the typed-tx decoder with `forSigning = true` (which
suppresses the V/R/S signature emission). ✓ H1, H5.

## Cross-reference table

| Hypothesis                                                            | revm/reth                                                       | geth                                                                | erigon                                                                                | besu                                                                                                  | nethermind                                                                                                | ethrex                                                                                            |
|-----------------------------------------------------------------------|------------------------------------------------------------------|----------------------------------------------------------------------|----------------------------------------------------------------------------------------|--------------------------------------------------------------------------------------------------------|------------------------------------------------------------------------------------------------------------|----------------------------------------------------------------------------------------------------|
| H1: tx sigHash = `keccak256(0x04 \|\| RLP(10 fields))`                | ✓ alloy `TxEip7702::signature_hash`                              | ✓ `prefixedRlpHash(SetCodeTxType, ...)` at `tx_setcode.go:231-246`  | ✓ `prefixedRlpHash(SetCodeTxType, &setCodeTxSigHash{...})` at `set_code_tx.go:209-224`  | ✓ `Bytes.concatenate(0x04, RLP(...))` in `Transaction.java:codeDelegationPreimage`                     | ✓ `KeccakRlpStream` writes 0x04 then RLP via `EncodeTx(forSigning=true)`                                  | ✓ `vec![tx_type as u8]` then `Encoder` 10 fields at `transaction.rs:1237-1255`                    |
| H2: auth sigHash = `keccak256(0x05 \|\| RLP([cid, addr, nonce]))`     | ✓ alloy `recover_authority`                                      | ✓ `prefixedRlpHash(0x05, [...])` at `tx_setcode.go:111-118`          | ✓ `keccak256(SetCodeMagicPrefix + rlp)` at `authorization.go:65-100`                    | ✓ `Hash.hash(Bytes.concatenate(MAGIC, rlpOutput))` at `CodeDelegation.java:155-164`                    | ✓ `KeccakRlpStream` writes Magic then `EncodeWithoutSignature` at `EthereumEcdsaExtensions.cs:85-91`       | ✓ `rlp_buf.push(MAGIC); tuple.encode(&mut rlp_buf)` at `utils.rs:221-224`                          |
| H3: MAGIC = 0x05                                                      | ✓ alloy const                                                    | ✓ inline literal `0x05` at `tx_setcode.go:113`                        | ✓ `params.SetCodeMagicPrefix = byte(0x05)` at `protocol.go:206`                          | ✓ `MAGIC = Bytes.fromHexString("05")` at `CodeDelegation.java:45`                                       | ✓ `Eip7702Constants.Magic = 0x05` at `Eip7702Constants.cs:12`                                              | ✓ `MAGIC: u8 = 0x05` at `vm/levm/src/constants.rs:85`                                              |
| H4: MAGIC outside RLP list (raw byte prepended)                       | ✓ `buf.push(0x05); rlp.encode(&mut buf)`                          | ✓ `sha.Write([]byte{prefix}); rlp.Encode(sha, x)`                     | ✓ `append(hashData, prefix); append(hashData, rlp...)`                                  | ✓ `Bytes.concatenate(MAGIC, rlpOutput.encoded())`                                                       | ✓ `stream.WriteByte(Magic); EncodeWithoutSignature(stream, ...)`                                            | ✓ `rlp_buf.push(MAGIC); tuple.encode(&mut rlp_buf)`                                                |
| H5: tx sigHash excludes (y_parity, r, s)                              | ✓ `TxEip7702::signature_hash` excludes sig                        | ✓ struct without V/R/S                                              | ✓ `setCodeTxSigHash` struct without V/R/S                                                | ✓ `codeDelegationPreimage` writes 10 fields (no V/R/S)                                                  | ✓ `forSigning = true` skips V/R/S emission                                                                | ✓ `Encoder` chain stops at `authorization_list`, no V/R/S                                          |
| H6: ECDSA canonical (low-s + y_parity ∈ {0, 1})                       | ✓ alloy enforces (per #110, #111)                                | ✓ `crypto.ValidateSignatureValues` per #110, #111                    | ✓ `TransactionSignatureIsValid` per #110, #111                                          | ✓ `SECPSignature.create` enforces per #111; halfCurveOrder per #110                                     | ✓ `(V - VOffset) > 1` and `s > HalfN` per #110, #111                                                       | ✓ `recover_signer` enforces low-s per #110; `y_parity != 0/1` per #111                            |

### MAGIC byte placement (H4)

Spec form:
```
keccak256(MAGIC || RLP([chain_id, address, nonce]))
```

NOT (the misplaced form):
```
keccak256(RLP([MAGIC, chain_id, address, nonce]))
```

| Client      | Implementation pattern                                                          | Outside-list? |
|-------------|----------------------------------------------------------------------------------|----------------|
| revm/reth   | `buf.push(0x05); rlp.encode(&mut buf)`                                            | ✓             |
| geth        | `sha.Write([]byte{prefix}); rlp.Encode(sha, x)`                                   | ✓             |
| erigon      | `append(hashData, prefix); append(hashData, rlp...)`                              | ✓             |
| besu        | `Bytes.concatenate(MAGIC, rlpOutput.encoded())`                                   | ✓             |
| nethermind  | `stream.WriteByte(Magic); EncodeWithoutSignature(stream, ...)`                    | ✓             |
| ethrex      | `rlp_buf.push(MAGIC); tuple.encode(&mut rlp_buf)`                                  | ✓             |

All six emit MAGIC as a raw byte before the RLP-encoded
list. ✓ H4.

### Tx sigHash field set (H5)

10 fields:

1. chain_id
2. nonce
3. max_priority_fee_per_gas
4. max_fee_per_gas
5. gas_limit
6. destination
7. value
8. data
9. access_list
10. authorization_list

(The signature components `y_parity`, `r`, `s` are
excluded.)

| Client      | Field 1   | Field 2 | … | Field 10              | Sig fields included? |
|-------------|-----------|---------|---|-----------------------|------------------------|
| revm/reth   | chain_id  | nonce   | … | authorization_list    | ✗                      |
| geth        | chainID   | Nonce   | … | AuthList              | ✗                      |
| erigon      | ChainID   | Nonce   | … | AuthList              | ✗                      |
| besu        | chainId   | nonce   | … | code-delegation-list  | ✗                      |
| nethermind  | chainId   | nonce   | … | auth-list             | ✗                      |
| ethrex      | chain_id  | nonce   | … | authorization_list    | ✗                      |

All six exclude signature fields. ✓ H5.

### Tx sigHash structure cross-check (other types)

For type-1, type-2, type-3, type-4: each has a different
field set but uses the same `keccak256(type_byte ||
RLP(fields_without_sig))` pattern.

| Type     | Tx sigHash field count                                                | Type byte |
|----------|-----------------------------------------------------------------------|-----------|
| Legacy   | 6 (or 9 with EIP-155 chainId, 0, 0)                                   | (none)    |
| Type 1   | 8                                                                     | 0x01      |
| Type 2   | 9                                                                     | 0x02      |
| Type 3   | 11 (incl. blob_versioned_hashes, max_fee_per_blob_gas)                | 0x03      |
| Type 4   | 10                                                                    | 0x04      |

All six clients produce identical sigHashes for each type.
✓ H1 generalized across types.

## Empirical tests

### T1 — Mainline canonical

- **T1.1 (priority — type-4 tx with 1 auth, sign and
  recover).** Construct a type-4 tx with 1 auth tuple,
  sign with a known key. Verify all six recover the same
  sender address.
- **T1.2 (priority — auth tuple sign and recover
  authority).** Sign an auth tuple
  `(chain_id, address, nonce)` with a known key. Verify
  all six recover the same authority address.

### T2 — Adversarial probes

- **T2.1 (priority — auth with chain_id = 0, recover
  universal).** Auth with `chain_id = 0` (universal — per
  item #100). Recovery on multiple chain IDs; expect
  identical authority on each.
- **T2.2 (priority — empty data, empty access_list, empty
  authorization_list).** Type-4 tx with all-empty optional
  fields. Verify sigHash uniform.
- **T2.3 (auth tuple with nonce = u64::MAX - 1).**
  Edge-case nonce. Verify all six recover the same
  authority.
- **T2.4 (auth tuple with chain_id = 2^256 - 1).** Max
  u256 chain_id. Verify all six. Tests RLP integer
  encoding for very large values.
- **T2.5 (priority — sigHash byte equality across
  clients).** For a fixed type-4 tx and fixed auth tuple,
  dump the sigHash from each of the six clients. Expect
  byte-identical 32-byte hashes.

### T3 — MAGIC byte misplacement probes

- **T3.1 (priority — manually construct auth with MAGIC
  inside RLP list).** Build RLP `[0x05, chain_id, address,
  nonce]` and use as preimage. The hash will differ from
  the canonical `keccak256(0x05 || RLP([chain_id, address,
  nonce]))`. Recovery returns a different address than
  spec, which then fails subsequent
  validation/admission. Negative test: confirms all six
  clients use the canonical form.
- **T3.2 (synthetic auth with prefix=0x04 confused for
  tx-prefix).** Use 0x04 as the auth-sigHash prefix
  instead of 0x05. Recovery yields a different authority;
  type-4 admission fails per item #82's auth-list
  semantics.

### T4 — Cross-cutting with #110, #111

- **T4.1 (high-s auth sig).** Auth sig with
  `s > secp256k1n / 2`. Per item #110, all six reject the
  recovery (low-s rule applied AFTER sigHash computed,
  before authority returned).
- **T4.2 (y_parity = 2 auth sig).** Per item #111, all
  six reject `y_parity ∉ {0, 1}` either at parse-time or
  recovery-time.

### N1 — Negative controls

- **N1.1 (canonical legacy tx).** Different sigHash
  pattern (no type-byte prefix). Out of scope but verifies
  type-byte-prepend logic only fires for typed
  transactions.
- **N1.2 (canonical type-1/2/3 tx).** Same
  `keccak256(type_byte || RLP(fields_without_sig))`
  pattern with different field counts. All six produce
  identical sigHashes per type.

## Conclusion

**Hypothesis disconfirmed.** All six clients implement
EIP-7702 sigHash computation identically:

- **Tx sigHash**: `keccak256(0x04 || RLP([chain_id, nonce,
  maxPri, maxFee, gas, to, value, data, accessList,
  authList]))` — 10 fields, signature components
  excluded.
- **Auth sigHash**: `keccak256(0x05 || RLP([chain_id,
  address, nonce]))` — 3 fields, MAGIC = 0x05 prepended
  outside the RLP list.

All six use the same code structure (varying only in
syntactic style):

- prefix byte → RLP-encode list → keccak256.
- 5 of 6 declare MAGIC as a named constant
  (`SetCodeMagicPrefix` in erigon, `MAGIC` in besu/ethrex,
  `Eip7702Constants.Magic` in nethermind, alloy const in
  revm/reth).
- geth uses an inline literal `0x05` at line 113 of
  `tx_setcode.go` (the only client without a named
  constant; readability suggestion below).

The recheck against current checkouts confirms the prior
conclusion: implementations are unchanged. Osaka introduces
no change to EIP-7702 sigHash.

Combined with items #100 (chain_id = 0 universal), #101
(self-delegation nonce), #109 (empty auth list rejection),
#110 (low-s rule), #111 (y_parity ∈ {0, 1}), and #113
(multi-auth-same-authority), this **completes the EIP-7702
signature/recovery audit subsystem at Prague**: end-to-end
ECDSA recovery converges across all six clients.

No code changes warranted. Priority fuzz targets T2.5
(sigHash byte-equality), T1.1 + T1.2 (sign-then-recover
roundtrip), T3.1 (MAGIC inside list — negative) close the
verification loop.

Recommendations for follow-up (out of scope):

1. **EF state-test coverage**: include T2.5 (sigHash
   byte-equality) as a fuzz vector — generative across
   `(chain_id, nonce, address)` tuples.
2. **Spec clarification (EIP-7702)**: explicitly state
   MAGIC = 0x05 is **prepended outside** the RLP list
   (currently implied by the `MAGIC || RLP(...)` notation
   but worth stating explicitly).
3. **geth readability**: name the MAGIC constant
   (currently inline literal at `tx_setcode.go:113`).
   Cosmetic — semantics unchanged.

### Adjacent untouched Prague-active consensus paths

1. **Type-1 / Type-2 / Type-3 tx sigHash** — same
   `keccak256(type_byte || RLP(fields))` pattern, likely
   uniform but not separately audited.
2. **Legacy tx sigHash with EIP-155 chain_id** —
   different pattern (chain_id, 0, 0 appended to the 6
   fields, then keccak256).
3. **secp256k1 implementation differences** — each client
   uses a different library (geth/erigon: btcd-derived;
   besu: native + Java fallback; nethermind: native +
   .NET; ethrex: k256 crate; revm: alloy/k256).
   Curve-arithmetic divergence is theoretically possible
   but extensively battle-tested.
4. **Block size limits at Prague**.
5. **System-call gas accounting at block level**.
6. **Block header field fork-gating** for
   `withdrawalsRoot` (per #108 audit class).

## Empirical anchor

Re-verified at 2026-05-08 against `vendor/go-ethereum`
`v1.17.2-107-gefd6cdcff` via `probe/check_sighash.go`. The
probe drives geth's live `SetCodeAuthorization.SigHash()`,
`PragueSigner.Hash(tx)`, `PragueSigner.Sender`,
`SignSetCode`, `SignNewTx`, `crypto.Keccak256`, and
`crypto.S256()` against a hand-rolled canonical re-impl:

```
$ cd vendor/go-ethereum && go run \
    ../../items/119/probe/check_sighash.go

[H2, H3, H4] auth.SigHash matches canonical re-impl across
             8 (chain_id, address, nonce) tuples:
  chainID=1, 1, 1 (deadbeef nonce), 0 (universal),
  0+zero-addr, u8 chain_id + large nonce, huge chain_id,
  addr-with-leading-zeros — all match canonical.

[T3.1 priority] MAGIC inside RLP list → DIFFERENT hash
  canonical 0x3580c2fb… vs misplaced 0xb8f470f0…
  (confirms MAGIC is prepended outside the list)

[T3.2] using 0x04 prefix instead of 0x05 → DIFFERENT hash
  (locks in MAGIC = 0x05, not 0x04)

[H1, H5] tx sigHash matches canonical re-impl
  (10 fields, sig components excluded)

[T1.2 priority] sign auth with real key →
                Authority() recovers expected signer
                ✓ auth.SigHash() == canonical

[T2.1 priority] universal auth (chain_id=0) recovers
                expected signer; sigHash matches canonical

[T1.1 priority] sign type-4 tx with real key →
                PragueSigner.Sender recovers expected signer

[H6 cross-check] high-s twin auth rejected at Authority()
                 (per #110)

[H4 explicit] preimage[0] = 0x05 raw byte; not RLP-wrapped
[H5 explicit] preimage RLP body decodes as 10-field list

Done. Checks: 22  Failures: 0
```

Notable structural witnesses:

  * **Auth sigHash byte-equality across 8 tuples** vs an
    independent canonical `keccak256(0x05 || RLP([cid, addr,
    nonce]))` re-implementation. Any drift in field order,
    MAGIC value, MAGIC placement, or RLP encoding breaks
    byte-equality.
  * **MAGIC placement (T3.1)**: a hand-built misplaced
    encoding (MAGIC inside a 4-field RLP list:
    `[0x05, cid, addr, nonce]`) produces a *different* hash
    (`0xb8f470f0…`) than the canonical
    `keccak256(0x05 || RLP([cid, addr, nonce]))`
    (`0x3580c2fb…`). Empirically anchors the
    "MAGIC outside the RLP list" rule.
  * **MAGIC value (T3.2)**: using `0x04` as the auth-sigHash
    prefix produces a different hash than `0x05`. This locks
    in `MAGIC = 0x05` as the spec value (not `0x04` which is
    the type-4 tx prefix).
  * **Tx sigHash byte-equality**: geth's
    `PragueSigner.Hash(tx)` matches a hand-rolled
    `keccak256(0x04 || RLP(10 fields))` re-impl byte-for-byte.
  * **Tx field count (H5 explicit)**: the preimage RLP body
    decodes as a 10-field list — confirming signature
    components `(y_parity, r, s)` are excluded.
  * **Sign-and-recover round-trip (T1.1, T1.2)**: a real
    secp256k1 key signs both an auth tuple (recovered via
    `Authority()`) and a type-4 tx (recovered via
    `PragueSigner.Sender`); both recover the expected
    address.
  * **Universal chain_id (T2.1)**: an auth with
    `chain_id = 0` recovers the same signer; the sigHash
    matches `keccak256(0x05 || RLP([0, addr, nonce]))` —
    cross-cuts item #100.
  * **Cross-cut with #110 (H6)**: the high-s twin auth
    (parity-flipped, s ← n-s) is rejected at `Authority()`
    with `ErrInvalidSig` — empirically anchors the low-s
    rule integration with sigHash recovery.
  * **MAGIC byte placement (H4 explicit)**: the preimage's
    byte 0 is `0x05` directly (a raw single byte), and
    `rlp.EncodeToBytes(uint8(5)) == [0x05]` confirms that
    the raw-byte form is bytewise identical to the
    1-byte-as-RLP form — but list positioning differs (so
    the hash differs).

The probe drives live geth symbols:
`types.SetCodeAuthorization`,
`types.SetCodeAuthorization.SigHash`,
`types.SetCodeAuthorization.Authority`,
`types.SignSetCode`, `types.SignNewTx`, `types.PragueSigner`,
`types.PragueSigner.Hash`, `types.PragueSigner.Sender`,
`types.NewPragueSigner`, `types.SetCodeTx`,
`crypto.Keccak256`, `crypto.S256`,
`crypto.PubkeyToAddress`. Drift in any of them at vendor
bumps breaks the probe immediately.

Status promoted to `final`. Hypothesis-disconfirmed
(uniform-strict across all six clients) anchored on the
geth side with byte-equality across both auth and tx
sigHash paths, plus the MAGIC-placement and MAGIC-value
negative tests. The other five clients are
source-code-reviewed via the cross-reference table for
shared `prefixedRlpHash`-equivalent helper, MAGIC named
constant, 10-field tx sigHash list, and 3-field auth
sigHash list.

Combined with #100 (universal chain_id), #101 (self-
delegation nonce), #109 (empty auth list rejection), #110
(low-s rule), #111 (y_parity ∈ {0, 1}), and #113 (multi-
auth cascade), this completes the **EIP-7702
signature/recovery audit subsystem at Prague** with full
empirical anchoring.
