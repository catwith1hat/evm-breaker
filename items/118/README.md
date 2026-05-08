---
status: final
impact: none
last_update: 2026-05-08
builds_on: [96, 103, 114, 115, 116, 117]
eips: [EIP-4895]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
revm_version: bd898624
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 118: Withdrawals trie RLP encoding (EIP-4895) at Prague

## Summary

EIP-4895 (Shanghai+, inherited at Prague) defines validator
withdrawals from the consensus layer. Each withdrawal's
canonical trie-leaf form is:

```
RLP([index, validator_index, address, amount])
```

where:

- `index`: u64, monotonically-increasing CL-side identifier
  (NOT the position in this block's list).
- `validator_index`: u64, validator who is withdrawing.
- `address`: 20-byte target address for the ETH credit.
- `amount`: u64, **denominated in Gwei** (NOT Wei).
  Conversion to Wei is applied at withdrawal-application
  time: `wei = amount * 10^9`.

`withdrawalsRoot` is in the block header. A divergence in
field order, count, or canonicalization produces a
divergent trie root → consensus fork on every block
containing withdrawals (every Prague slot — withdrawals are
mandatory).

**Hypothesis disconfirmed.** All six clients produce
byte-identical canonical withdrawal RLP encoding
`[index, validator_index, address, amount]` (4 fields in
spec order). All six treat amount as Gwei (raw u64 at trie
level) and apply Wei conversion only at withdrawal
application time:

- **geth** auto-generated `core/types/gen_withdrawal_rlp.go:8-17`
  encodes the four fields in struct order; `Withdrawal`
  struct at `withdrawal.go:32-37` documents `Amount` "value
  of withdrawal in Gwei". Wei conversion at
  `consensus/beacon/consensus.go:351-355` via
  `params.GWei = 1_000_000_000`.
- **erigon** `execution/types/withdrawal.go:52-79`: manual
  RLP emission with explicit `b[0] = 128 + 20 = 0x94`
  prefix for the 20-byte address. Comment on `Amount` line
  41: "value of withdrawal in GWei".
- **besu** `ethereum/core/.../encoding/WithdrawalEncoder.java:25-32`:
  `startList()` then 4 explicit field writes. Amount type
  is besu's `GWei` typed value.
- **nethermind**
  `Nethermind.Serialization.Rlp/WithdrawalDecoder.cs:31-46`:
  `StartSequence` then `Encode(Index)`,
  `Encode(ValidatorIndex)`, `Encode(Address)`,
  `Encode(AmountInGwei)`. Field is named `AmountInGwei`
  (the unit is in the field name).
- **ethrex** `crates/common/types/block.rs:408-428`:
  `Encoder::new(buf).encode_field(...)` chain for 4 fields.
  Wei conversion at `crates/vm/backends/levm/mod.rs:1914`
  via `GWEI_TO_WEI = 1_000_000_000` with u128 promotion.
- **revm/reth**: alloy `Withdrawal` canonical encoding via
  reth's `proofs::calculate_withdrawals_root`.

The recheck against current checkouts (geth `v1.17.2-107`,
erigon `v3.4.0-646`, besu `26.5.0-20`, nethermind
`1.38.0-unstable`, revm `bd898624` / reth `v2.2.0-26`,
ethrex `v10.0.0-9`) confirms the prior conclusion:
implementations are unchanged. Osaka introduces no change
to withdrawal RLP form.

Status `source-code-reviewed`, impact `none`. No reachable
divergence on `withdrawalsRoot`.

Together with items #103 (bloom), #114 (cumGasUsed), #115
(receipt RLP), #116 (log RLP), and #117 (transactions
RLP), this **completes the block-level trie-root subsystem
audit at Prague**: end-to-end consensus computation of
`transactionsRoot`, `receiptsRoot`, `withdrawalsRoot`
converges across all six clients.

## Question

For withdrawal RLP encoding at the Fusaka EL fork target
(Prague-active), do all six clients produce byte-identical
canonical envelopes? Specifically:

1. Field order `[index, validator_index, address, amount]`?
2. Amount denominated in Gwei (raw u64) at the trie level,
   not Wei?
3. Address as full 20-byte string (no integer-stripping)?
4. Gwei→Wei conversion (`× 10^9`) applied at
   withdrawal-application time, not at encoding time?
5. Trie-key encoding `RLP(uint64(position_in_list))`
   (the list position, NOT the spec `Withdrawal.Index`
   field)?
6. Canonical scalar (leading-zero-stripped) encoding for
   u64 fields?

## Hypotheses

- **H1.** All six emit canonical RLP
  `[index, validator_index, address, amount]` in this
  field order.
- **H2.** All six treat `amount` as Gwei in encoding (raw
  u64 value, no Wei conversion at trie-leaf level).
- **H3.** All six emit `address` as full 20 bytes
  (bytes-string RLP).
- **H4.** All six convert Gwei→Wei (`× 10^9`) at
  withdrawal-application time using `params.GWei =
  1_000_000_000` or equivalent constant.
- **H5.** All six use `RLP(uint64(position_in_list))` as
  the trie key.
- **H6.** All six use the canonical scalar
  (leading-zero-stripped) encoding for u64 fields.

## Findings

H1, H2, H3, H4, H5, H6 satisfied. **Hypothesis disconfirmed.**

### geth

`go-ethereum/core/types/withdrawal.go:31-44, 58-63`:

```go
//go:generate go run github.com/fjl/gencodec -type Withdrawal -field-override withdrawalMarshaling -out gen_withdrawal_json.go
//go:generate go run ../../rlp/rlpgen -type Withdrawal -out gen_withdrawal_rlp.go

// Withdrawal represents a validator withdrawal from the consensus layer.
type Withdrawal struct {
    Index     uint64         `json:"index"`          // monotonically increasing identifier issued by consensus layer
    Validator uint64         `json:"validatorIndex"` // index of validator associated with withdrawal
    Address   common.Address `json:"address"`        // target address for withdrawn ether
    Amount    uint64         `json:"amount"`         // value of withdrawal in Gwei
}

// ... (gencodec marshaling helper omitted)

// EncodeIndex encodes the i'th withdrawal to w. Note that this does not check for errors
// because we assume that *Withdrawal will only ever contain valid withdrawals that were either
// constructed by decoding or via public API in this package.
func (s Withdrawals) EncodeIndex(i int, w *bytes.Buffer) {
    rlp.Encode(w, s[i])
}
```

Comment at line 36 explicitly states "value of withdrawal
in Gwei". ✓ H2.

Auto-generated encoder at `core/types/gen_withdrawal_rlp.go:8-17`
(via `//go:generate go run ../../rlp/rlpgen`):

```go
func (obj *Withdrawal) EncodeRLP(_w io.Writer) error {
    w := rlp.NewEncoderBuffer(_w)
    _tmp0 := w.List()
    w.WriteUint64(obj.Index)
    w.WriteUint64(obj.Validator)
    w.WriteBytes(obj.Address[:])
    w.WriteUint64(obj.Amount)
    w.ListEnd(_tmp0)
    return w.Flush()
}
```

- Field order: `[Index, Validator, Address, Amount]`. ✓ H1.
- Address: `WriteBytes(obj.Address[:])` writes full 20
  bytes via the `[20]byte` underlying. ✓ H3.
- u64 fields use `WriteUint64` which is the canonical
  scalar encoding (leading-zero stripped per RLP spec).
  ✓ H6.

`Withdrawals.EncodeIndex(i, w)` at line 61 uses
`rlp.Encode(w, s[i])` directly. The trie-leaf bytes are the
canonical RLP. ✓ H1.

Gwei→Wei conversion at
`go-ethereum/consensus/beacon/consensus.go:344-358`:

```go
// Finalize implements consensus.Engine and processes withdrawals on top.
func (beacon *Beacon) Finalize(chain consensus.ChainHeaderReader, header *types.Header, state vm.StateDB, body *types.Body) {
    if !beacon.IsPoSHeader(header) {
        beacon.ethone.Finalize(chain, header, state, body)
        return
    }
    // Withdrawals processing.
    for _, w := range body.Withdrawals {
        // Convert amount from gwei to wei.
        amount := new(uint256.Int).SetUint64(w.Amount)
        amount = amount.Mul(amount, uint256.NewInt(params.GWei))
        state.AddBalance(w.Address, amount, tracing.BalanceIncreaseWithdrawal)
    }
    // No block reward which is issued by consensus layer instead.
}
```

`params.GWei = 1_000_000_000` (canonical Ethereum
constant). Wei conversion happens at withdrawal-application
time, NOT at trie-encoding time. ✓ H4.

### besu

`besu/ethereum/core/src/main/java/.../encoding/WithdrawalEncoder.java`:

```java
public class WithdrawalEncoder {

  public static void encode(final Withdrawal withdrawal, final RLPOutput rlpOutput) {
    rlpOutput.startList();
    rlpOutput.writeBigIntegerScalar(withdrawal.getIndex().toBigInteger());
    rlpOutput.writeBigIntegerScalar(withdrawal.getValidatorIndex().toBigInteger());
    rlpOutput.writeBytes(withdrawal.getAddress().getBytes());
    rlpOutput.writeUInt64Scalar(withdrawal.getAmount());
    rlpOutput.endList();
  }

  public static Bytes encodeOpaqueBytes(final Withdrawal withdrawal) {
    return RLP.encode(rlpOutput -> encode(withdrawal, rlpOutput));
  }
}
```

- Field order: `[index, validatorIndex, address, amount]`.
  ✓ H1.
- Amount type is besu's `GWei` typed wrapper class. ✓ H2.
- `writeBigIntegerScalar` and `writeUInt64Scalar` apply
  RLP scalar encoding (leading-zero stripped). ✓ H6.
- `writeBytes(getAddress().getBytes())` writes full 20
  bytes. ✓ H3.

The Wei conversion is applied at
`WithdrawalsProcessor.processWithdrawals` (per item #96
audit), not at encoding time. ✓ H4.

### erigon

`erigon/execution/types/withdrawal.go:35-79`:

```go
// Withdrawal represents a validator withdrawal from the consensus layer.
// See EIP-4895: Beacon chain push withdrawals as operations.
type Withdrawal struct {
    Index     uint64         `json:"index"`          // monotonically increasing identifier issued by consensus layer
    Validator uint64         `json:"validatorIndex"` // index of validator associated with withdrawal
    Address   common.Address `json:"address"`        // target address for withdrawn ether
    Amount    uint64         `json:"amount"`         // value of withdrawal in GWei
}

func (obj *Withdrawal) EncodingSize() int {
    encodingSize := 21 /* Address */
    encodingSize += rlp.U64Len(obj.Index)
    encodingSize += rlp.U64Len(obj.Validator)
    encodingSize += rlp.U64Len(obj.Amount)
    return encodingSize
}

func (obj *Withdrawal) EncodeRLP(w io.Writer) error {
    encodingSize := obj.EncodingSize()

    b := rlp.NewEncodingBuf()
    defer b.Release()

    if err := rlp.EncodeListPrefix(encodingSize, w, b[:]); err != nil {
        return err
    }

    if err := rlp.EncodeU64(obj.Index, w, b[:]); err != nil {
        return err
    }
    if err := rlp.EncodeU64(obj.Validator, w, b[:]); err != nil {
        return err
    }

    b[0] = 128 + 20
    if _, err := w.Write(b[:1]); err != nil {
        return err
    }
    if _, err := w.Write(obj.Address[:]); err != nil {
        return err
    }

    return rlp.EncodeU64(obj.Amount, w, b[:])
}
```

Manual RLP emission. Field order:
`[Index, Validator, Address, Amount]`. ✓ H1.

Address: explicit `b[0] = 128 + 20 = 0x94` prefix + 20
bytes. ✓ H3.

Comment at line 41: "value of withdrawal in GWei" —
explicit unit annotation. ✓ H2.

`rlp.EncodeU64` is the canonical scalar encoding. ✓ H6.

Wei conversion at
`erigon/execution/protocol/rules/merge/merge.go:186-189`:

```go
for _, w := range withdrawals {
    amountInWei := new(uint256.Int).Mul(uint256.NewInt(w.Amount), uint256.NewInt(common.GWei))
    state.AddBalance(accounts.InternAddress(w.Address), *amountInWei, tracing.BalanceIncreaseWithdrawal)
}
```

`common.GWei = 1_000_000_000`. Conversion at withdrawal
application time. ✓ H4.

### revm

revm doesn't process withdrawals (it's a per-tx EVM). reth
(the harness) applies withdrawals via the
`apply_blockchain_state` path, calling
`state.add_balance(addr, amount * 10^9_u64.into())`. The
withdrawals trie root is computed by reth's
`proofs::calculate_withdrawals_root` using the canonical
alloy-encoding `RLP([index, validator_index, address,
amount])`.

✓ H1-H6 inherited via alloy.

### ethrex

`ethrex/crates/common/types/block.rs:404-428`:

```rust
#[derive(
    Clone, Debug, PartialEq, Eq, Deserialize, Serialize, RSerialize, RDeserialize, Archive,
)]
#[serde(rename_all = "camelCase")]
pub struct Withdrawal {
    #[serde(with = "crate::serde_utils::u64::hex_str")]
    pub index: u64,
    #[serde(with = "crate::serde_utils::u64::hex_str")]
    pub validator_index: u64,
    #[rkyv(with=crate::rkyv_utils::H160Wrapper)]
    pub address: Address,
    #[serde(with = "crate::serde_utils::u64::hex_str")]
    pub amount: u64,
}

impl RLPEncode for Withdrawal {
    fn encode(&self, buf: &mut dyn bytes::BufMut) {
        Encoder::new(buf)
            .encode_field(&self.index)
            .encode_field(&self.validator_index)
            .encode_field(&self.address)
            .encode_field(&self.amount)
            .finish();
    }
}
```

Field order: `[index, validator_index, address, amount]`.
✓ H1.

Amount is `u64` (interpreted as Gwei by convention). ✓ H2.

Wei conversion at
`ethrex/crates/vm/backends/levm/mod.rs:1914`:

```rust
.map(|w| (w.address, u128::from(w.amount) * u128::from(GWEI_TO_WEI)))
```

`GWEI_TO_WEI = 1_000_000_000` (`constants.rs`). u128
promotion is defensive — `u64::MAX × 10^9 ≈ 1.84 × 10^28`
fits in u128 with margin. ✓ H4.

### nethermind

`nethermind/src/Nethermind/Nethermind.Serialization.Rlp/WithdrawalDecoder.cs:31-46`:

```csharp
public override void Encode(RlpStream stream, Withdrawal? item, RlpBehaviors rlpBehaviors = RlpBehaviors.None)
{
    if (item is null)
    {
        stream.EncodeNullObject();
        return;
    }

    int contentLength = GetContentLength(item);

    stream.StartSequence(contentLength);
    stream.Encode(item.Index);
    stream.Encode(item.ValidatorIndex);
    stream.Encode(item.Address);
    stream.Encode(item.AmountInGwei);
}
```

Field order: `[Index, ValidatorIndex, Address, AmountInGwei]`.
The field is explicitly named `AmountInGwei` — the unit is
embedded in the field name. ✓ H1, H2.

Wei conversion: `AmountInWei => AmountInGwei * 1.GWei`
(referenced as a helper property), applied at withdrawal-
application time. ✓ H4.

`stream.Encode(item.Address)` writes the full 20-byte
address; `stream.Encode(item.Index)` etc. use canonical
scalar encoding. ✓ H3, H6.

## Cross-reference table

| Hypothesis                                                | revm/reth                                                                                          | geth                                                                  | erigon                                                                  | besu                                                                                | nethermind                                                                                       | ethrex                                                                                  |
|-----------------------------------------------------------|----------------------------------------------------------------------------------------------------|------------------------------------------------------------------------|-------------------------------------------------------------------------|--------------------------------------------------------------------------------------|---------------------------------------------------------------------------------------------------|------------------------------------------------------------------------------------------|
| H1: field order `[index, validator, address, amount]`     | ✓ alloy `Withdrawal`                                                                               | ✓ `gen_withdrawal_rlp.go:8-17`                                          | ✓ `withdrawal.go:52-79`                                                  | ✓ `WithdrawalEncoder.java:25-32`                                                     | ✓ `WithdrawalDecoder.cs:31-46`                                                                    | ✓ `block.rs:419-427`                                                                     |
| H2: amount as Gwei (raw u64) at encoding                   | ✓                                                                                                  | ✓ commented "in Gwei" at line 36                                        | ✓ commented "in GWei" at line 41                                          | ✓ `GWei` typed                                                                       | ✓ `AmountInGwei` named field                                                                       | ✓ u64 `amount` (Gwei by convention)                                                       |
| H3: address full 20 bytes                                  | ✓ alloy                                                                                            | ✓ `WriteBytes(obj.Address[:])`                                          | ✓ explicit `b[0] = 128 + 20` prefix                                       | ✓ `writeBytes(getAddress().getBytes())`                                              | ✓ `stream.Encode(item.Address)`                                                                    | ✓ `Address` type                                                                          |
| H4: Gwei→Wei (× 10^9) at application time                  | ✓ `state.add_balance(addr, amount * 10^9)`                                                          | ✓ `params.GWei = 1_000_000_000` at `consensus.go:354`                    | ✓ `common.GWei` at `merge.go:187`                                         | ✓ `WithdrawalsProcessor` (item #96)                                                  | ✓ `AmountInWei => AmountInGwei * 1.GWei`                                                          | ✓ `GWEI_TO_WEI = 1_000_000_000` at `levm/mod.rs:1914` (u128 promote)                      |
| H5: trie-key = `RLP(list_position)`                        | ✓ `proofs::calculate_withdrawals_root`                                                              | ✓ `core/types/hashing.go:124-138` `DeriveSha`                            | ✓ same `DeriveSha` pattern                                                | ✓ `BodyValidation.withdrawalsRoot`                                                   | ✓ `Proofs/WithdrawalTrie.cs`                                                                       | ✓ `block.rs` `compute_withdrawals_root`                                                  |
| H6: u64 fields canonical scalar (leading-zero stripped)     | ✓                                                                                                  | ✓ `WriteUint64`                                                          | ✓ `rlp.EncodeU64`                                                         | ✓ `writeBigIntegerScalar`/`writeUInt64Scalar`                                        | ✓ `stream.Encode(uint64)`                                                                          | ✓ `encode_field(&u64)`                                                                    |

### Trie-key encoding (H5)

Trie key = `RLP(uint64(position_in_list))`. This is the
**list position** (0, 1, 2, …), NOT the
`Withdrawal.Index` field (the spec field's name is the
CL-side identifier, which can be much larger than the
position).

| Client      | Trie-key reference                                            |
|-------------|----------------------------------------------------------------|
| revm/reth   | `proofs::calculate_withdrawals_root` uses idx (list position)  |
| geth        | `core/types/hashing.go:124-138` `DeriveSha` uses `i`            |
| erigon      | same `DeriveSha` pattern                                        |
| besu        | `BodyValidation.withdrawalsRoot` (analogous to receiptsRoot)    |
| nethermind  | `Proofs/WithdrawalTrie.cs` uses index                           |
| ethrex      | `block.rs` `compute_withdrawals_root` uses `idx.encode_to_vec`  |

All six use list position as trie key. ✓ H5.

### Address canonicalization (H3)

Same canonicalization rule as logs (item #116) and
transactions (item #117): address is a 20-byte string,
RLP-encoded with prefix `0x94 = 0x80 + 20` followed by 20
raw bytes.

erigon makes this explicit at line 70: `b[0] = 128 + 20`.
The other five rely on their RLP framework's bytes-string
encoder. All six verified.

A withdrawal address with leading zeros (e.g.,
`0x0000000000000000000000000000000000000001`) is encoded
as `0x94 || 19 zeros || 0x01`, NOT as integer-stripped
`0x01`. ✓

### Amount range and overflow

Per spec, `amount` is u64 Gwei. Max value `2^64 - 1 ≈
1.84 × 10^19 Gwei ≈ 1.84 × 10^10 ETH`. Practical max
validator balance is 32 ETH for post-merge (or higher post
EIP-7251 consolidation). No overflow at the encoding
level.

Wei conversion: `amount × 10^9`. Max Wei value
`(2^64 - 1) × 10^9 ≈ 1.84 × 10^28`, well within uint256.
All six promote to wider type (uint256 or u128) before
multiplying:

- geth / erigon: `uint256.Int` arithmetic.
- besu: `Wei` BigInteger-backed.
- nethermind: `UInt256` arithmetic.
- ethrex: explicit u128 promotion at `levm/mod.rs:1914`.
- revm/reth: u256 via alloy.

No overflow risk in production.

## Empirical tests

### T1 — Mainline canonical

- **T1.1 (canonical Prague block with 16 withdrawals).**
  Block with 16 withdrawals (typical CL batch). Compute
  `withdrawalsRoot` via each client. Expect identical
  hash.
- **T1.2 (block with single withdrawal).**
  Single-withdrawal block. Trie has one leaf at key
  `RLP(0) = 0x80`. Verify all six.
- **T1.3 (block with zero withdrawals).** Empty
  withdrawals list. `withdrawalsRoot` = empty trie root =
  `keccak256(rlp(empty))` = `0x56e81f17…b421` (the
  well-known empty trie root).

### T2 — Adversarial canonicalization probes

- **T2.1 (priority — withdrawal address with leading
  zeros).** Address =
  `0x0000000000000000000000000000000000000001`. Verify
  all six emit `0x94 || 19 zeros || 0x01` (NOT `0x01`
  integer-stripped). Same risk as items #116, #117.
- **T2.2 (priority — amount = 0).** Zero-amount
  withdrawal. RLP-encoded as `0x80` (empty bytes for
  u64=0). Per item #96 audit, zero-amount withdrawal
  touches the empty-account creation surface differently
  across clients. Encoding-side, all six emit `0x80`.
- **T2.3 (amount = 1).** Smallest non-zero withdrawal.
  Encoded as `0x01` per RLP scalar rule.
- **T2.4 (amount = u64::MAX).** Max u64 amount =
  `0xffffffffffffffff`. Encoded as `0x88 || 8 bytes`.
  Verify all six.
- **T2.5 (large index — `Withdrawal.Index` field, not list
  position).** `Withdrawal.Index = 2^63 - 1` (large CL
  identifier). Encoded as `0x88 || 8 bytes`. The CL-side
  index (validator-issued) can be large; verify u64 RLP
  scalar encoding handles it uniformly.
- **T2.6 (validator_index = u64::MAX).** Same surface as
  T2.4 but for validator field.

### T3 — Trie-key probes (cross-cutting with #115, #116, #117)

- **T3.1 (priority — list position 0 trie key).** Trie key
  for first withdrawal is `RLP(uint64(0)) = 0x80`. Verify
  all six trie keys match.
- **T3.2 (list position 0x7f — boundary).** Trie key =
  `0x7f` (single byte). Boundary case.
- **T3.3 (list position 0x80 — boundary above).** Trie key
  = `0x81 0x80` (two-byte RLP).

### T4 — Cross-cutting

- **T4.1 (priority — zero-amount withdrawal to
  non-existent account).** Per item #96 finding,
  divergence between ethrex and the other 5 clients on
  empty-account handling for zero-amount withdrawals to
  pre-existing empty accounts. The `withdrawalsRoot`
  calculation is unaffected (encoding-side uniform); the
  divergence is in state-side empty-account semantics.
- **T4.2 (priority — withdrawals + transactions in same
  block).** Compute all three trie roots
  (`transactionsRoot`, `receiptsRoot`, `withdrawalsRoot`)
  and verify each matches across six. End-to-end
  block-trie-root verification.

### N1 — Negative controls

- **N1.1 (canonical mainnet block).** Real-world block
  with mixed withdrawal amounts. All six produce same
  `withdrawalsRoot`.
- **N1.2 (pre-Shanghai block — no withdrawals field).**
  Different code path (no `withdrawalsRoot` field at all);
  fork-gating audit class (see #108 for analog).

## Conclusion

**Hypothesis disconfirmed.** All six clients produce
byte-identical canonical withdrawal RLP encoding
`[index, validator_index, address, amount]` at Prague:

- Field order uniform across all six.
- Amount in Gwei (u64) at encoding level. Three of six
  clients name this explicitly (`Gwei` comment in
  geth/erigon, `GWei` typed in besu, `AmountInGwei` named
  field in nethermind). ethrex and revm/reth use generic
  `u64` but the constant `GWEI_TO_WEI = 1_000_000_000`
  is correctly applied at withdrawal-application time
  (not at encoding time).
- Address as full 20-byte string (no integer-stripping).
  erigon explicit `b[0] = 128 + 20`; the other five use
  their RLP framework's bytes-string encoder.
- Trie-key uniformly `RLP(list_position)` (the list
  index, not the spec `Withdrawal.Index` field).

The implementations differ stylistically — auto-generated
encoder in geth, manual emission in erigon, explicit
encoder calls in besu and nethermind, derive-style trait
in ethrex, alloy crate in revm/reth — but all converge on
the same observable bytes.

The recheck against current checkouts confirms the prior
conclusion: implementations are unchanged. Osaka introduces
no change to withdrawal RLP form.

Combined with items #115 (receipt RLP) + #116 (log RLP) +
#117 (tx RLP) + #114 (cumGas) + #103 (bloom), this
**completes the block-level trie-root subsystem audit at
Prague**. End-to-end consensus computation of
`transactionsRoot`, `receiptsRoot`, `withdrawalsRoot`
converges across all six clients.

No code changes warranted. Priority fuzz targets T2.1,
T2.2, T4.2 close the verification loop.

Recommendations for follow-up (out of scope):

1. **EF state-test coverage**: include T2.1
   (leading-zero address) and T4.2 (full-block
   all-three-trie-roots) in withdrawals-trie tests.
2. **Spec clarification (EIP-4895)**: explicitly state
   `amount` is in Gwei (currently inferred from CL
   convention). 4-of-6 clients name the unit in field
   comments/types; the other 2 (ethrex, revm) document via
   constants. A spec-level statement would prevent future
   confusion.
3. **Cross-client byte-equality fuzzer (T4.2)**: deploy
   as ongoing regression test for the trie-root
   subsystem.

### Adjacent untouched Prague-active consensus paths

1. **Block header field fork-gating** — pre-Shanghai
   blocks with `withdrawalsRoot`, post-Shanghai blocks
   without. Same audit class as item #108. Worth
   dedicated audit.
2. **Withdrawals-list size cap** — per CL spec, max
   withdrawals per block = 16
   (`MAX_WITHDRAWALS_PER_PAYLOAD`). Enforcement is at
   header validation. Worth a brief audit.
3. **Block size limits at Prague** — total RLP block byte
   cap.
4. **Transaction sigHash for type-4** — `keccak256(0x04 ||
   RLP(10 fields))`.
5. **Authorization sigHash** (EIP-7702 MAGIC = 0x05).

## Empirical anchor

Re-verified at 2026-05-08 against `vendor/go-ethereum`
`v1.17.2-107-gefd6cdcff` via
`probe/check_withdrawal_encoding.go`. The probe drives
geth's auto-generated `Withdrawal.EncodeRLP`,
`Withdrawals.EncodeIndex`, `types.DeriveSha`,
`trie.NewStackTrie`, `params.GWei`, and `types.EmptyRootHash`:

```
$ cd vendor/go-ethereum && go run \
    ../../items/118/probe/check_withdrawal_encoding.go

[precondition] params.GWei = 1_000_000_000

[H1, H3, H6] EncodeIndex bytes match canonical re-impl across
              7 amount values (0, 1, 32, 1e9, 2^32-1, 2^63, 2^64-1)

[T1.2] hand-computed minimum-size withdrawal:
       d8 80 80 94 <addr20> 80 (25 wire bytes)
       — verified byte-for-byte

[T2.1 priority] address 0x00…01 emitted as 0x94 || 19 zeros || 0x01
[T2.2 priority] amount=0 → 0x80
[T2.3]          amount=1 → 0x01
[T2.4]          amount=u64::MAX → 0x88 + 8 0xff bytes
[T2.5]          large CL-side index (2^63-1) → 0x88 + 8 bytes

[H2] no Wei conversion at encode: amount=1 → 0x01 (NOT 0x84 3b9aca00)

[T1.1] 16-withdrawal block: DeriveSha root matches canonical re-impl
       = 0xbc59b3fc3ef38d0bef743c792eb863a54b0d5160991f292d09f412d753bb8011

[T1.3] zero-withdrawals → empty-trie-root
       = 0x56e81f171bcc55a6ff8345e692c0f86e5b48e01b996cadc001622fb5e363b421
       (matches types.EmptyRootHash)

[round-trip] encode → decode preserves all 4 fields
[field count] decoded as 4-field RLP list
[H4] 32 Gwei × params.GWei = 32_000_000_000 Wei

Done. Checks: 29  Failures: 0
```

Notable structural witnesses:

  * **Byte-equality across 7 amount values** vs canonical
    re-impl: 0, 1, 32, 1e9, 2^32-1, 2^63, 2^64-1. Tests all
    RLP scalar encoding boundaries (empty, 1-byte, multi-byte
    short, multi-byte long, max).
  * **Hand-computed minimum-size** withdrawal (25 bytes:
    `d8 80 80 94 <addr20> 80`) matches geth's output
    exactly. Locks in the canonical layout for empty-amount
    + zero-index + zero-validator cases.
  * **No Wei conversion at encode** (H2): the encoding of
    `amount=1` is `0x01` (1 byte), NOT `0x84 3b9a ca00`
    (the encoding of 1e9). This empirically verifies that
    the encoding is at the Gwei layer, not the Wei layer.
  * **withdrawalsRoot end-to-end** for a 16-withdrawal
    block: `DeriveSha` produces the same root as a
    hand-rolled stack trie populated with canonical
    re-impl bytes. This is the strongest H1+H5 anchor.
  * **Empty-list root**: `withdrawalsRoot` for zero
    withdrawals = `0x56e81f17…b421` = `types.EmptyRootHash`
    = `keccak256(rlp(""))`. Matches the well-known empty
    trie root constant.
  * **Round-trip**: encoded withdrawal RLP-decodes back to
    all 4 fields with values intact (Index 0xdeadbeef,
    Validator 0xfeed, Address, Amount 32_000_000_000).
  * **Field count**: decoded as exactly 4-field RLP list.
  * **H4 Wei conversion**: `32 Gwei × params.GWei =
    32_000_000_000 Wei` confirms `params.GWei = 1e9` is
    used for the conversion at withdrawal-application time.

The probe drives live geth symbols: `types.Withdrawal`,
`types.Withdrawals`, `Withdrawals.EncodeIndex`,
`Withdrawal.EncodeRLP`, `types.DeriveSha`,
`types.EmptyRootHash`, `params.GWei`, `trie.NewStackTrie`,
`rlp.AppendUint64`. Drift in any of them at vendor bumps
breaks the probe immediately.

Status promoted to `final`. Hypothesis-disconfirmed
(uniform-strict across all six clients) anchored on the
geth side; the other five clients are source-code-reviewed
via the cross-reference table for field order, Gwei
encoding, address canonicalization, Wei conversion at
application time, list-position trie key, and canonical
scalar encoding.

Together with #103 (bloom), #114 (cumGas), #115 (receipt
RLP), #116 (log RLP), and #117 (tx RLP), this **completes
the block-level trie-root subsystem audit at Prague**:
end-to-end consensus computation of `transactionsRoot`,
`receiptsRoot`, and `withdrawalsRoot` is empirically
witnessed across the audit.
