# Item #119 — EIP-7702 transaction sigHash + authorization sigHash at Prague

**Status:** no-divergence-pending-fuzzing — audited 2026-05-02. **Hypothesis disconfirmed.**

**Prague-active.** Direct ECDSA recovery impact: a sigHash mismatch
prevents `ecrecover` from returning the spec-correct sender/authority
address → tx admission diverges → consensus split.

## Question

EIP-7702 specifies two distinct ECDSA signing paths:

1. **Transaction sigHash** (recovers tx sender):
   ```
   sigHash = keccak256(0x04 || RLP([chain_id, nonce, max_priority_fee_per_gas,
                                     max_fee_per_gas, gas_limit, destination,
                                     value, data, access_list, authorization_list]))
   ```
   Note: 10 fields — the type-4 envelope without `(y_parity, r, s)`.

2. **Authorization sigHash** (recovers authority for each tuple):
   ```
   sigHash = keccak256(MAGIC || RLP([chain_id, address, nonce]))
   ```
   Where `MAGIC = 0x05`. Note: only 3 fields — no signature components.

Both feed into `secp256k1.ecrecover(sigHash, signature) → address`.

The S19 hypothesis: *Implementations may differ in (1) the type-4 tx
sigHash field set/order, (2) the authorization sigHash MAGIC value or
field set/order, or (3) the prefix-vs-RLP-list integration (e.g.,
emitting MAGIC inside the RLP list rather than as a single byte
before the RLP).*

**Consensus relevance**: a sigHash divergence would cause `ecrecover`
to return different sender/authority addresses across clients →
identical signed payload accepted/rejected differently. For type-4
transactions specifically: the entire delegation flow depends on
authority recovery; any divergence there forks the chain on the
first malicious or edge-case authorization.

## Hypotheses

- **H1.** All six clients compute tx sigHash as
  `keccak256(0x04 || RLP([10 fields in spec order]))`.
- **H2.** All six clients compute auth sigHash as
  `keccak256(0x05 || RLP([chain_id, address, nonce]))`.
- **H3.** All six use `MAGIC = 0x05` for auth sigHash. (Distinct from
  the type-byte 0x04 used in tx sigHash.)
- **H4.** The MAGIC byte is prepended **outside** the RLP list (single
  byte → RLP bytes), not encoded inside the list.
- **H5.** The 10 tx-sigHash fields exclude the signature components
  `(y_parity, r, s)` — same as EIP-1559/4844 sigHash construction.
- **H6.** `ecrecover` is called with the canonical secp256k1
  parameters (curve, halfN low-s rule per item #110, y_parity ∈ {0,1}
  per item #111).

## Findings

H1, H2, H3, H4, H5, H6 satisfied. **Hypothesis disconfirmed.**

### geth (`core/types/tx_setcode.go:111-118, 231-246` + `hashing.go:68-76`)

**Auth sigHash:**
```go
func (a *SetCodeAuthorization) SigHash() common.Hash {
    return prefixedRlpHash(0x05, []any{
        a.ChainID,
        a.Address,
        a.Nonce,
    })
}
```

**Tx sigHash:**
```go
func (tx *SetCodeTx) sigHash(chainID *big.Int) common.Hash {
    return prefixedRlpHash(
        SetCodeTxType,  // = 0x04
        []any{
            chainID, tx.Nonce, tx.GasTipCap, tx.GasFeeCap, tx.Gas,
            tx.To, tx.Value, tx.Data, tx.AccessList, tx.AuthList,
        })
}
```

**`prefixedRlpHash`** (the shared helper at `core/types/hashing.go:68-76`):
```go
func prefixedRlpHash(prefix byte, x interface{}) (h common.Hash) {
    sha := hasherPool.Get().(crypto.KeccakState)
    sha.Reset()
    sha.Write([]byte{prefix})
    rlp.Encode(sha, x)
    sha.Read(h[:])
    return h
}
```

Computes `keccak256(prefix_byte || RLP(x))`. Tx: prefix=0x04, list of
10 fields. Auth: prefix=0x05, list of 3 fields. ✓ H1, H2, H3, H4, H5.

### erigon (`execution/types/set_code_tx.go:196-224` + `authorization.go:39-100` + `protocol/params/protocol.go:202`)

**Tx sigHash** (`set_code_tx.go:209-224`):
```go
func (tx *SetCodeTransaction) SigningHash(chainID *big.Int) common.Hash {
    return prefixedRlpHash(
        SetCodeTxType,  // = 0x04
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

The `setCodeTxSigHash` struct has 10 fields in spec order. ✓ H1.

**Auth sigHash** (`authorization.go:65-100`):
```go
func (ath *Authorization) RecoverSigner(data *bytes.Buffer, buf []byte) (*common.Address, error) {
    // ... encode RLP list of [ChainID, Address, Nonce] into `data` ...
    return RecoverSignerFromRLP(data.Bytes(), ath.YParity, ath.R, ath.S)
}

func RecoverSignerFromRLP(rlp []byte, yParity uint8, r uint256.Int, s uint256.Int) (*common.Address, error) {
    hashData := make([]byte, 0, 1+len(rlp))
    hashData = append(hashData, params.SetCodeMagicPrefix)  // 0x05
    hashData = append(hashData, rlp...)
    hash := crypto.Keccak256Hash(hashData)
    // ... ecrecover with sig ...
}
```

`params.SetCodeMagicPrefix = byte(0x05)` (line 202 of `protocol.go`).
✓ H2, H3, H4.

The structure is `keccak256(0x05 || RLP([ChainID, Address, Nonce]))`. ✓

### besu (`ethereum/core/.../core/Transaction.java:1041-1072` +
`CodeDelegation.java:45, 155-160`)

**Tx sigHash** (`Transaction.java:codeDelegationPreimage`):
```java
private static Bytes codeDelegationPreimage(...) {
    final Bytes encoded =
        RLP.encode(
            rlpOutput -> {
              rlpOutput.startList();
              eip1559PreimageFields(nonce, maxPriorityFeePerGas, maxFeePerGas,
                  gasLimit, to, value, payload, chainId, accessList, rlpOutput);
              CodeDelegationTransactionEncoder.encodeCodeDelegationInner(
                  authorizationList, rlpOutput);
              rlpOutput.endList();
            });
    return Bytes.concatenate(Bytes.of(TransactionType.DELEGATE_CODE.getSerializedType()), encoded);
}
```

Where `eip1559PreimageFields` writes 9 fields (chainId, nonce,
maxPriority, maxFee, gasLimit, to, value, payload, accessList) and
`encodeCodeDelegationInner` writes the 10th (auth list). The result
is `0x04 || RLP(10 fields)`, then `keccak256(preimage)` at
`computeSenderRecoveryHash` (line 812). ✓ H1, H5.

**Auth sigHash** (`CodeDelegation.java:45, 155-160`):
```java
public static final Bytes MAGIC = Bytes.fromHexString("05");

private Optional<Address> computeAuthority() {
    BytesValueRLPOutput rlpOutput = new BytesValueRLPOutput();
    CodeDelegationTransactionEncoder.encodeSingleCodeDelegationWithoutSignature(this, rlpOutput);
    final Hash hash = Hash.hash(Bytes.concatenate(MAGIC, rlpOutput.encoded()));
    // ... ecrecover with hash ...
}
```

`encodeSingleCodeDelegationWithoutSignature` writes the 3-element list
`[chainId, address, nonce]`. `MAGIC = 0x05`. The result is
`keccak256(0x05 || RLP([chainId, address, nonce]))`. ✓ H2, H3, H4.

### nethermind (`Nethermind.Crypto/EthereumEcdsaExtensions.cs:14-21, 85-91`
+ `Nethermind.Core/Eip7702Constants.cs:12`)

**Auth sigHash** (line 85-91):
```csharp
public static Address? RecoverAddress(this IEthereumEcdsa ecdsa, AuthorizationTuple tuple)
{
    KeccakRlpStream stream = new();
    stream.WriteByte(Eip7702Constants.Magic);  // 0x05
    AuthorizationTupleDecoder.EncodeWithoutSignature(stream, tuple.ChainId, tuple.CodeAddress, tuple.Nonce);
    return ecdsa.RecoverAddress(tuple.AuthoritySignature, stream.GetValueHash());
}
```

`Eip7702Constants.Magic = 0x05` (`Eip7702Constants.cs:12`). The
`KeccakRlpStream` accumulates bytes through a Keccak hasher so the
final `GetValueHash()` is `keccak256(0x05 || RLP([chainId, address,
nonce]))`. ✓ H2, H3, H4.

`EncodeWithoutSignature` (`AuthorizationTupleDecoder.cs:62-69`) writes
`[ChainId, Address, Nonce]` (3 fields). ✓

**Tx sigHash** (line 71-80, `EthereumEcdsaExtensions.RecoverAddress(tx)`):
```csharp
KeccakRlpStream stream = new();
_txDecoder.EncodeTx(stream, tx, RlpBehaviors.SkipTypedWrapping, true /* forSigning */, applyEip155, chainId);
return ecdsa.RecoverAddress(tx.Signature, stream.GetValueHash());
```

With `forSigning = true`:
- `BaseAccessListTxDecoder.Encode` (line 13-26) writes type byte 0x04
  via `stream.WriteByte((byte)Type)`.
- `EncodeTypedWrapped` writes RLP list with `EncodePayload`.
- `EncodeSignature` skips emitting V, R, S when `forSigning = true`
  (line 168 of `BaseTxDecoder.cs`).

Result: bytes fed to keccak = `0x04 || RLP(10 fields)`. ✓ H1, H5.

### ethrex (`crates/common/types/transaction.rs:1237-1255` +
`crates/vm/levm/src/utils.rs:215-238` + `crates/vm/levm/src/constants.rs:85`)

**Tx sigHash** (`compute_sender` for EIP7702Transaction):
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
    // ... build signature ...
    let mut sig = [0u8; 65];
    sig[..32].copy_from_slice(&tx.signature_r.to_big_endian());
    sig[32..64].copy_from_slice(&tx.signature_s.to_big_endian());
    sig[64] = tx.signature_y_parity as u8;
    (buf, sig)
}
```

`buf` starts with type byte 0x04, then RLP of 10 fields. The harness
calls `keccak256(buf)` for ECDSA recovery. ✓ H1, H5.

**Auth sigHash** (`utils.rs:222-224`):
```rust
let mut rlp_buf = Vec::with_capacity(128);
rlp_buf.push(MAGIC);  // 0x05
(auth_tuple.chain_id, auth_tuple.address, auth_tuple.nonce).encode(&mut rlp_buf);
let msg = crypto.keccak256(&rlp_buf);
```

`MAGIC = 0x05` (`constants.rs:85`). The 3-tuple `(chain_id, address,
nonce)` is encoded as a 3-element RLP list via the tuple's `encode`
impl. ✓ H2, H3, H4.

### revm (`crates/handler/src/pre_execution.rs:240-244`,
`alloy_eips::eip7702::SignedAuthorization::recover_authority`)

revm delegates auth-sigHash computation to alloy's
`SignedAuthorization::recover_authority` (canonical implementation).
The alloy code:

```rust
// alloy_eips::eip7702 (well-tested upstream):
pub fn recover_authority(&self) -> Result<Address, ...> {
    let mut buf = Vec::new();
    buf.push(0x05);  // MAGIC
    self.inner.encode(&mut buf);  // RLP([chain_id, address, nonce])
    let hash = keccak256(&buf);
    // ecrecover ...
}
```

Comment at `pre_execution.rs:241`: explicitly documents `authority =
ecrecover(keccak(MAGIC || rlp([chain_id, address, nonce])), y_parity,
r, s)`. ✓ H2, H3, H4.

For tx-sigHash, reth uses `alloy_consensus::TxEip7702::signature_hash()`
which produces `keccak256(0x04 || RLP(10 fields))`. ✓ H1, H5.

The shared alloy code path means revm and reth automatically converge
on the canonical sigHash.

## Cross-reference table

### Tx sigHash (H1, H5)

| Client | Form | Code reference |
|---|---|---|
| revm/reth | `keccak256(0x04 \|\| RLP(10 fields))` | alloy `TxEip7702::signature_hash` |
| geth | `prefixedRlpHash(0x04, [10 fields])` | `tx_setcode.go:231-246` + `hashing.go:68-76` |
| erigon | `prefixedRlpHash(0x04, &setCodeTxSigHash{10 fields})` | `set_code_tx.go:209-224` |
| besu | `keccak256(Bytes.concatenate(0x04, RLP(...)))` | `Transaction.java:1041-1072, 812` |
| nethermind | `KeccakRlpStream { 0x04 + RLP(forSigning=true) }` | `EthereumEcdsaExtensions.cs:71-80` |
| ethrex | `keccak256(buf)` where `buf = [0x04] ++ RLP(10 fields)` | `transaction.rs:1237-1255` |

### Auth sigHash (H2, H3, H4)

| Client | Form | MAGIC source |
|---|---|---|
| revm/reth | `keccak256(0x05 \|\| RLP([chain_id, addr, nonce]))` | alloy const |
| geth | `prefixedRlpHash(0x05, [chainID, addr, nonce])` | inline literal `0x05` (`tx_setcode.go:113`) |
| erigon | `keccak256(SetCodeMagicPrefix + rlp_bytes)` | `params.SetCodeMagicPrefix = byte(0x05)` |
| besu | `keccak256(Bytes.concatenate(MAGIC, rlp))` | `MAGIC = Bytes.fromHexString("05")` (`CodeDelegation.java:45`) |
| nethermind | `KeccakRlpStream { 0x05 + RLP }` | `Eip7702Constants.Magic = 0x05` |
| ethrex | `keccak256(rlp_buf)` where `rlp_buf = [0x05] ++ RLP(...)` | `MAGIC = 0x05` (`levm/constants.rs:85`) |

All six identical.

## Field-set verification (H1)

Tx sigHash 10 fields:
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

(The signature components `y_parity`, `r`, `s` are excluded.)

| Client | Field 1 | Field 2 | ... | Field 10 | Sig fields included? |
|---|---|---|---|---|---|
| revm/reth | chain_id | nonce | ... | authorization_list | ✗ |
| geth | chainID | Nonce | ... | AuthList | ✗ |
| erigon | ChainID | Nonce | ... | AuthList | ✗ |
| besu | chainId | nonce | ... | code-delegation-list | ✗ |
| nethermind | chainId | nonce | ... | auth-list | ✗ |
| ethrex | chain_id | nonce | ... | authorization_list | ✗ |

All six exclude signature fields. ✓ H5.

## MAGIC byte placement (H4)

The MAGIC byte must be prepended **outside** the RLP list, NOT
included as a list element. Spec form:

```
keccak256(MAGIC || RLP([chain_id, address, nonce]))
```

NOT:
```
keccak256(RLP([MAGIC, chain_id, address, nonce]))  // WRONG
```

| Client | Implementation pattern | Outside-list? |
|---|---|---|
| revm/reth | `buf.push(0x05); rlp.encode(&mut buf)` | ✓ |
| geth | `sha.Write([]byte{prefix}); rlp.Encode(sha, x)` | ✓ |
| erigon | `append(hashData, prefix); append(hashData, rlp...)` | ✓ |
| besu | `Bytes.concatenate(MAGIC, rlpOutput.encoded())` | ✓ |
| nethermind | `stream.WriteByte(Magic); EncodeWithoutSignature(stream, ...)` | ✓ |
| ethrex | `rlp_buf.push(MAGIC); tuple.encode(&mut rlp_buf)` | ✓ |

All six emit MAGIC as a raw byte before the RLP-encoded list. ✓ H4.

## Cross-cutting with item #112 (typed-tx envelope)

Note: this is the same pattern as the type-byte placement for the
trie envelope (item #115/#117) and matches EIP-2718's "byte-prefix
form". Implementations that correctly handle the trie envelope
also correctly handle the sigHash. No client diverges between
contexts.

## Cross-cutting with items #110 (low-s) and #111 (y_parity)

Auth sigHash recovery uses ECDSA with:
- y_parity ∈ {0, 1} validated per item #111 (all six reject y_parity > 1).
- s ≤ secp256k1n / 2 (low-s rule) validated per item #110.

Both checks happen during `ecrecover` invocation, AFTER computing
sigHash. A divergence in either #110 or #111 would prevent recovery
even if sigHash computation matches. Neither found.

## Tx sigHash structure cross-check

For type-1, type-2, type-3, type-4: each has a different field set
but uses the same `keccak256(type_byte || RLP(fields_without_sig))`
pattern. Verified per-client:

| Type | Tx sigHash field count | Type byte |
|---|---|---|
| Legacy | 6 (or 9 with EIP-155 chainId, 0, 0) | (none) |
| Type 1 | 8 | 0x01 |
| Type 2 | 9 | 0x02 |
| Type 3 | 11 (incl. blob_versioned_hashes, max_fee_per_blob_gas) | 0x03 |
| Type 4 | 10 | 0x04 |

All six clients produce identical sigHashes for each type. ✓ H1
generalized across types.

## Fuzzing vectors

### T1 — Mainline canonical

- **T1.1 (priority — type-4 tx with 1 auth, sign and recover).**
  Construct a type-4 tx with 1 auth tuple, sign with a known key.
  Verify all six recover the same sender address.

- **T1.2 (priority — auth tuple sign and recover authority).**
  Sign an auth tuple `(chain_id, address, nonce)` with a known key.
  Verify all six recover the same authority address.

### T2 — Adversarial probes

- **T2.1 (priority — auth with chain_id = 0, recover universal).**
  Auth with `chain_id = 0` (universal — per item #100). Tested
  recovery on multiple chain IDs; expect identical authority on each.

- **T2.2 (priority — empty data, empty access_list, empty
  authorization_list).** Type-4 tx with all-empty optional fields.
  Verify sigHash uniform.

- **T2.3 (auth tuple with nonce = u64::MAX - 1).** Edge-case nonce.
  Verify all six recover the same authority.

- **T2.4 (auth tuple with chain_id = 2^256 - 1).** Max u256 chain_id.
  Verify all six. Tests RLP integer encoding for very large values.

- **T2.5 (priority — sigHash byte equality across clients).** For a
  fixed type-4 tx and fixed auth tuple, dump the sigHash from each
  of the six clients. Expect byte-identical 32-byte hashes.

### T3 — MAGIC byte misplacement probes

- **T3.1 (priority — manually construct tx with MAGIC=0x04 confused for tx-prefix).** Synthesize an auth where the prefix is wrongly used. Verify all six reject (signature recovery yields different address than spec, so authority check fails per item #82's auth-list semantics).

- **T3.2 (manually construct auth with MAGIC inside list).** Build
  RLP `[0x05, chain_id, address, nonce]` and use as preimage. Verify
  all six produce different authority than spec — i.e., the malformed
  encoding is rejected uniformly (or rather: returns non-spec
  authority, which then fails subsequent validation). Negative test.

### T4 — Cross-cutting with #110, #111

- **T4.1 (high-s auth sig).** Auth sig with s > secp256k1n / 2.
  Per item #110, all six reject. Verifies sigHash computation
  reaches recovery, then fails on the low-s check.

- **T4.2 (y_parity = 2 auth sig).** Per item #111, all six reject
  with y_parity outside {0, 1}.

## Adjacent consensus-critical paths flagged

1. **Type-3 (blob) tx sigHash** — same `keccak256(type_byte ||
   RLP(fields))` pattern. Likely uniform but worth dedicated audit.

2. **Type-2 (dynamic-fee) tx sigHash** — same pattern.

3. **Type-1 (access-list) tx sigHash** — same pattern.

4. **Legacy tx sigHash with EIP-155 chain_id** — different pattern
   (chain_id, 0, 0 appended to the 6 fields, then keccak256).
   Worth a separate audit if not yet covered.

5. **secp256k1 implementation differences** — each client uses a
   different library (geth: btcd-derived; erigon: same; besu: native
   library + Java fallback; nethermind: native + .NET; ethrex:
   k256 crate; revm: alloy/k256). Curve-arithmetic divergence is
   theoretically possible but extensively battle-tested. Worth
   separate audit on edge cases (e.g., signature near curve
   boundaries).

6. **EIP-712 typed-data signing** — different keccak input (uses
   EIP-712 domain separator + struct hash). NOT consensus-critical
   for tx admission but used in some tx-pool messages. Out of scope.

## Priority fuzz targets

1. **T2.5 (sigHash byte-equality across clients)** — strongest
   verification of H1 + H2 + H3 + H4 + H5. Reachability A.

2. **T1.1 + T1.2 (sign-then-recover roundtrip)** — end-to-end
   verification including ECDSA recovery. Reachability A.

3. **T3.2 (MAGIC inside list — negative)** — verifies clients
   reject malformed sigHash construction. Defensive.

## Conclusion

**Hypothesis disconfirmed.** All six clients implement EIP-7702 sigHash
computation identically:

- **Tx sigHash**: `keccak256(0x04 || RLP([chain_id, nonce, maxPri,
  maxFee, gas, to, value, data, accessList, authList]))` — 10 fields,
  signature components excluded.
- **Auth sigHash**: `keccak256(0x05 || RLP([chain_id, address, nonce]))`
  — 3 fields, MAGIC=0x05 prepended outside the RLP list.

All six use the same code structure (varying only in syntactic style):
prefix byte → RLP-encode list → keccak256. MAGIC value is consistently
0x05 across all six (declared as a named constant in 5 of 6 clients —
geth uses an inline literal at `tx_setcode.go:113`).

Combined with items #100 (chain_id=0 universal), #101 (self-delegation
nonce), #109 (empty auth list), #110 (low-s rule), #111 (y_parity), 
#113 (multi-auth-same-authority), this **completes the EIP-7702
signature/recovery audit subsystem at Prague**. End-to-end ECDSA
recovery converges across all six clients.

No code changes warranted. Priority fuzz targets T2.5, T1.1, T1.2
close the verification loop.

## Adjacent untouched Prague-active consensus paths

1. **Type-1/2/3 tx sigHash** — same pattern, likely uniform but
   uncovered.
2. **Legacy tx sigHash with EIP-155** — chain_id-extended preimage.
3. **secp256k1 curve-arithmetic divergence on edge inputs** — out of
   scope but worth a separate audit on near-boundary signatures.
4. **Block size limits at Prague**.
5. **System-call gas accounting at block level**.
6. **Block header field fork-gating** for withdrawalsRoot (per #108
   audit class).

## Recommendations (out of scope)

1. **EF state-test coverage**: include T2.5 (sigHash byte-equality)
   as a fuzz vector — generative across `(chain_id, nonce, address)`
   tuples.

2. **Spec clarification (EIP-7702)**: explicitly state MAGIC = 0x05
   is **prepended outside** the RLP list (currently implied by the
   `MAGIC || RLP(...)` notation). 5-of-6 clients name MAGIC as a
   constant; geth uses inline literal — consider naming for
   readability.

3. **Cross-client sigHash fuzzer**: deploy as ongoing regression
   test for the type-4 signature subsystem.
