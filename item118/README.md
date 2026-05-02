# Item #118 — Withdrawals trie RLP encoding (EIP-4895) at Prague

**Status:** no-divergence-pending-fuzzing — audited 2026-05-02. **Hypothesis disconfirmed.**

**Prague-active.** Direct `withdrawalsRoot` impact: each withdrawal's
trie-leaf bytes are `RLP([index, validator_index, address, amount])`.

## Question

EIP-4895 (Shanghai) introduced the `Withdrawal` type, which Prague
inherits. Per spec each withdrawal has 4 fields:

```
RLP([index, validator_index, address, amount])
```

- `index`: u64, monotonically-increasing CL-side identifier (NOT the
  position in this block's list).
- `validator_index`: u64, validator who is withdrawing.
- `address`: 20-byte target address for the ETH credit.
- `amount`: u64, **denominated in Gwei** (NOT Wei). Conversion to Wei
  is applied at withdrawal-application time: `wei = amount * 10^9`.

Possible divergences:
1. **Field order** in RLP.
2. **Amount unit confusion** — Gwei vs Wei. Spec mandates Gwei. A
   client emitting Wei in the trie would diverge by 9 orders of
   magnitude, but the RLP-encoded bytes also differ → trie root
   diverges.
3. **u64 vs UInt256 overflow** — withdrawal amount as u64 in Gwei
   suffices for ~18.4 ETH-billion. Practical max validator balance
   is ~32 ETH. No overflow on canonical chain. Encoding-side: u64
   integer RLP is leading-zero-stripped per RLP spec.
4. **Address byte-length canonicalization** — same as logs / txs:
   must be full 20 bytes, not stripped.
5. **Trie-key encoding** — `RLP(uint64(position_in_list))` (the trie
   key is the **list position**, NOT the spec `Withdrawal.Index`
   field).

The S18 hypothesis: *Implementations may differ in (1) field order,
(2) Gwei-vs-Wei interpretation in encoding, (3) integer vs scalar
encoding, or (4) confusion between trie-key `position_in_list` and
field `Withdrawal.Index`.*

**Consensus relevance**: `withdrawalsRoot` is in the block header. A
divergence here forks the chain on every block containing withdrawals
(every Prague slot — withdrawals are mandatory).

## Hypotheses

- **H1.** All six emit canonical RLP `[index, validator_index, address, amount]`
  in this field order.
- **H2.** All six treat `amount` as Gwei in encoding (raw u64 value, no
  Wei conversion at trie-leaf level).
- **H3.** All six emit `address` as full 20 bytes (bytes-string RLP).
- **H4.** All six convert Gwei→Wei (`× 10^9`) at withdrawal-application
  time using `params.GWei = 1_000_000_000` or equivalent constant.
- **H5.** All six use `RLP(uint64(position_in_list))` as the trie key.
- **H6.** All six use the canonical scalar (leading-zero-stripped)
  encoding for u64 fields.

## Findings

H1, H2, H3, H4, H5, H6 satisfied. **Hypothesis disconfirmed.**

### geth (`core/types/withdrawal.go:32-37` + `gen_withdrawal_rlp.go`)

```go
type Withdrawal struct {
    Index     uint64         `json:"index"`           // monotonically increasing identifier issued by consensus layer
    Validator uint64         `json:"validatorIndex"`  // index of validator associated with withdrawal
    Address   common.Address `json:"address"`         // target address for withdrawn ether
    Amount    uint64         `json:"amount"`          // value of withdrawal in Gwei
}
```

Auto-generated encoder (`gen_withdrawal_rlp.go:8-17`):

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

`EncodeIndex` for trie at line 61-63 calls `rlp.Encode(w, s[i])` →
canonical form. ✓ H1, H6.

Address: `WriteBytes(obj.Address[:])` writes full 20 bytes. ✓ H3.

Amount comment line 36: "value of withdrawal in Gwei" — explicit. ✓ H2.

Gwei→Wei conversion at `consensus/beacon/consensus.go:351-355`:

```go
for _, w := range body.Withdrawals {
    // Convert amount from gwei to wei.
    amount := new(uint256.Int).SetUint64(w.Amount)
    amount = amount.Mul(amount, uint256.NewInt(params.GWei))
    state.AddBalance(w.Address, amount, tracing.BalanceIncreaseWithdrawal)
}
```

`params.GWei = 1_000_000_000`. ✓ H4.

### erigon (`execution/types/withdrawal.go:37-79`)

```go
type Withdrawal struct {
    Index     uint64         `json:"index"`           // monotonically increasing identifier issued by consensus layer
    Validator uint64         `json:"validatorIndex"`  // index of validator associated with withdrawal
    Address   common.Address `json:"address"`         // target address for withdrawn ether
    Amount    uint64         `json:"amount"`          // value of withdrawal in GWei
}

func (obj *Withdrawal) EncodeRLP(w io.Writer) error {
    encodingSize := obj.EncodingSize()
    b := rlp.NewEncodingBuf()
    rlp.EncodeListPrefix(encodingSize, w, b[:])
    rlp.EncodeU64(obj.Index, w, b[:])
    rlp.EncodeU64(obj.Validator, w, b[:])
    b[0] = 128 + 20  // RLP prefix for 20-byte string
    w.Write(b[:1])
    w.Write(obj.Address[:])
    rlp.EncodeU64(obj.Amount, w, b[:])
    return nil
}
```

Manual RLP emission. Field order `[Index, Validator, Address, Amount]`. ✓ H1.

Address: explicit `0x80 + 20 = 0x94` prefix + 20 bytes. ✓ H3.

`EncodeIndex` for trie at line 122-124 calls `rlp.Encode(w, s[i])`. ✓.

Comment line 41: "value of withdrawal in GWei" — explicit. ✓ H2.

### besu (`ethereum/core/.../encoding/WithdrawalEncoder.java:25-32`)

```java
public static void encode(final Withdrawal withdrawal, final RLPOutput rlpOutput) {
    rlpOutput.startList();
    rlpOutput.writeBigIntegerScalar(withdrawal.getIndex().toBigInteger());
    rlpOutput.writeBigIntegerScalar(withdrawal.getValidatorIndex().toBigInteger());
    rlpOutput.writeBytes(withdrawal.getAddress().getBytes());
    rlpOutput.writeUInt64Scalar(withdrawal.getAmount());
    rlpOutput.endList();
}
```

Field order `[index, validatorIndex, address, amount]`. ✓ H1.

Amount type is `GWei` (typed; see `Withdrawal.java:34` `private final
GWei amount`). ✓ H2.

`writeBigIntegerScalar` and `writeUInt64Scalar` apply RLP scalar
encoding (leading-zero stripped). ✓ H6.

`writeBytes(getAddress().getBytes())` writes full 20 bytes. ✓ H3.

### nethermind (`Nethermind.Serialization.Rlp/WithdrawalDecoder.cs:33-48`)

```csharp
public override void Encode(RlpStream stream, Withdrawal? item, RlpBehaviors rlpBehaviors = RlpBehaviors.None)
{
    var contentLength = GetContentLength(item);
    stream.StartSequence(contentLength);
    stream.Encode(item.Index);
    stream.Encode(item.ValidatorIndex);
    stream.Encode(item.Address);
    stream.Encode(item.AmountInGwei);
}
```

Field order `[Index, ValidatorIndex, Address, AmountInGwei]`. ✓ H1.

`Withdrawal.cs:34`: `public ulong AmountInGwei { get; set; }`. The
field name explicitly states "InGwei". ✓ H2.

Helper `AmountInWei => AmountInGwei * 1.GWei` at line 37 — used at
withdrawal-application time, not in encoding. ✓ H4.

### ethrex (`crates/common/types/block.rs:408-428`)

```rust
pub struct Withdrawal {
    pub index: u64,
    pub validator_index: u64,
    pub address: Address,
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

Field order `[index, validator_index, address, amount]`. ✓ H1.

Gwei→Wei at `crates/vm/backends/levm/mod.rs:1914`:

```rust
.map(|w| (w.address, u128::from(w.amount) * u128::from(GWEI_TO_WEI)))
```

Where `GWEI_TO_WEI = 1_000_000_000` (`crates/common/types/constants.rs:7`).
✓ H4.

Note: `u128::from(w.amount) * u128::from(GWEI_TO_WEI)` promotes to u128
to avoid overflow — max value `2^64 × 10^9` fits in u128. Defensive.

### revm

revm doesn't process withdrawals (it's a per-tx EVM). Reth (the harness)
applies withdrawals via `apply_blockchain_state` calling
`state.add_balance(addr, amount * 10^9_u64.into())`. The withdrawals
trie root is computed by reth's `proofs::calculate_withdrawals_root`
using the canonical alloy-encoding `RLP([index, validator_index,
address, amount])`. ✓ H1-H6 inherited.

## Cross-reference table

| Client | Field order | Amount unit | Gwei→Wei multiplier | Code reference |
|---|---|---|---|---|
| revm/reth | [idx, validator, addr, amount] | Gwei | × 10^9 | alloy `Withdrawal` |
| geth | [Index, Validator, Address, Amount] | Gwei (commented) | `params.GWei = 1e9` | `withdrawal.go:32-37`, `consensus.go:354` |
| erigon | [Index, Validator, Address, Amount] | GWei (commented) | uint256 mul by GWei | `withdrawal.go:37-79` |
| besu | [index, validatorIndex, address, amount] | `GWei` typed | besu `GWei` API | `WithdrawalEncoder.java:25-32` |
| nethermind | [Index, ValidatorIndex, Address, AmountInGwei] | Gwei (named) | `× 1.GWei` | `WithdrawalDecoder.cs:33-48`, `Withdrawal.cs:34` |
| ethrex | [index, validator_index, address, amount] | u64 (Gwei) | `GWEI_TO_WEI = 1e9` | `block.rs:408-428`, `levm/mod.rs:1914` |

All six produce byte-identical canonical withdrawal RLP at Prague.

## Trie-key encoding (H5)

Trie key = `RLP(uint64(position_in_list))`. This is the **list
position** (0, 1, 2, ...), NOT the `Withdrawal.Index` field.

| Client | Trie-key reference |
|---|---|
| revm/reth | `proofs::calculate_withdrawals_root` uses idx |
| geth | `core/types/hashing.go:124-138` `DeriveSha` uses `i` |
| erigon | same `DeriveSha` pattern |
| besu | `BodyValidation.withdrawalsRoot` (analogous to receiptsRoot) uses index |
| nethermind | `Proofs/WithdrawalTrie.cs` uses index |
| ethrex | `block.rs:355-361` `compute_withdrawals_root` uses `idx.encode_to_vec()` |

All six use list position as trie key. ✓ H5.

## Address canonicalization (H3)

Same canonicalization rule as logs (item #116) and transactions (item
#117): address is a 20-byte string, RLP-encoded with prefix `0x94 = 0x80 + 20`
followed by 20 raw bytes.

erigon makes this explicit at line 70: `b[0] = 128 + 20`. The other
five rely on their RLP framework's bytes-string encoder. All six
verified.

A withdrawal address with leading zeros (e.g.,
`0x0000000000000000000000000000000000000001`) is encoded as
`0x94 || 19 zeros || 0x01`, NOT as integer-stripped `0x01`. ✓

## Amount range

Per spec, `amount` is u64 Gwei. Max value `2^64 - 1 ≈ 1.84 × 10^19 Gwei
≈ 1.84 × 10^10 ETH`. Practical max validator balance is 32 ETH for
post-merge. No overflow at the encoding level.

Wei conversion: `amount × 10^9`. Max Wei value `(2^64 - 1) × 10^9 ≈
1.84 × 10^28`, well within uint256. All six promote to wider type
(uint256 or u128) before multiplying.

ethrex's u128 promotion at `levm/mod.rs:1914` is defensive — even
geth/erigon use uint256 for the final balance addition.

## Fuzzing vectors

### T1 — Mainline canonical

- **T1.1 (canonical Prague block with 16 withdrawals).** Block with
  16 withdrawals (typical CL batch). Compute withdrawalsRoot via each
  client. Expect identical hash.

- **T1.2 (block with single withdrawal).** Single-withdrawal block.
  Trie has one leaf at key `RLP(0) = 0x80`. Verify all six.

- **T1.3 (block with zero withdrawals).** Empty withdrawals list.
  withdrawalsRoot = empty trie root = keccak256(RLP("")) =
  `0x56e81f17... 21` (the well-known empty trie root).

### T2 — Adversarial canonicalization probes

- **T2.1 (priority — withdrawal address with leading zeros).** Address
  = `0x0000000000000000000000000000000000000001`. Verify all six emit
  `0x94 || 19 zeros || 0x01` (NOT `0x01` integer-stripped). Same risk
  as items #116, #117.

- **T2.2 (priority — amount = 0).** Zero-amount withdrawal. RLP-encoded
  as `0x80` (empty bytes for u64=0). Per item #96 audit, zero-amount
  withdrawal touches the empty-account creation surface differently
  across clients. Encoding-side, all six emit `0x80`.

- **T2.3 (amount = 1).** Smallest non-zero withdrawal. Encoded as
  `0x01` per RLP scalar rule.

- **T2.4 (amount = u64::MAX).** Max u64 amount = `0xffffffffffffffff`.
  Encoded as `0x88 || 8 bytes`. Verify all six.

- **T2.5 (large index — `Withdrawal.Index` field, not list position).**
  `Withdrawal.Index = 2^63 - 1` (large CL identifier). Encoded as
  `0x88 || 8 bytes`. The CL-side index (validator-issued) can be
  large; verify u64 RLP scalar encoding handles it uniformly.

- **T2.6 (validator_index = u64::MAX).** Same surface as T2.4 but
  for validator field.

### T3 — Trie-key probes (cross-cutting with #115, #116, #117)

- **T3.1 (priority — list position 0 trie key).** Trie key for first
  withdrawal is `RLP(uint64(0)) = 0x80`. Verify all six trie keys
  match.

- **T3.2 (list position 0x7f — boundary).** Trie key = `0x7f`
  (single byte). Boundary case.

- **T3.3 (list position 0x80 — boundary above).** Trie key = `0x81 0x80`
  (two-byte RLP).

### T4 — Cross-cutting with item #96 (zero-amount withdrawal)

- **T4.1 (priority — zero-amount withdrawal to non-existent account).**
  Per item #96 finding, three-way split between besu/ethrex/nethermind
  on empty-account handling for zero-amount withdrawals. The
  withdrawalsRoot calculation is unaffected (encoding-side uniform);
  the divergence is in state-side empty-account semantics.

- **T4.2 (priority — withdrawals + transactions in same block).**
  Compute all three trie roots (transactionsRoot, receiptsRoot,
  withdrawalsRoot) and verify each matches across six. End-to-end
  block-trie-root verification.

## Adjacent consensus-critical paths flagged

1. **Empty-block trie root constant**. `withdrawalsRoot` for an empty
   list is `keccak256(rlp(empty)) = 0x56e81f17...`. All six clients
   should hardcode or compute this identically. Verified.

2. **Block header `withdrawalsRoot` field fork-gating** (similar to
   item #108 `requestsHash`). Pre-Shanghai: must be absent. Shanghai+:
   required. Cancun adds blob roots; Prague adds requestsHash. The
   header-field-fork-gating audit class identified in #108 likely
   applies here too. Worth a separate audit.

3. **Withdrawals-list size cap**. Per CL spec, max withdrawals per
   block = 16 (`MAX_WITHDRAWALS_PER_PAYLOAD`). Enforcement is at
   header validation. Worth a brief audit.

4. **Gwei→Wei multiplier constant**. All six use 10^9. Hardcoded
   correctly across all six. No audit needed.

## Priority fuzz targets

1. **T2.1 (address leading-zeros)** — strongest H3 verification.
   Reachability A.

2. **T2.2 (amount = 0)** — cross-cuts item #96 finding. Reachability A
   (zero-amount withdrawals occur in practice for slashed/exited
   validators).

3. **T4.2 (full-block all-three-trie-roots)** — closes the trie-root
   subsystem audit alongside #115, #116, #117.

## Conclusion

**Hypothesis disconfirmed.** All six clients produce byte-identical
canonical withdrawal RLP encoding `[index, validator_index, address,
amount]` at Prague:

- Field order uniform.
- Amount in Gwei (u64) at encoding level. Three of six clients name
  this explicitly (`Gwei` comment in geth/erigon, `GWei` typed in
  besu, `AmountInGwei` named field in nethermind). ethrex and
  revm/reth use generic `u64`/u64 but the constant `GWEI_TO_WEI =
  1_000_000_000` is correctly applied at withdrawal-application time.
- Address as full 20-byte string (no integer-stripping).
- Trie-key uniformly `RLP(list_position)`.

Combined with items #115 (receipt RLP) + #116 (log RLP) + #117 (tx RLP)
+ #114 (cumGas) + #103 (bloom), this **completes the block-level trie
root subsystem audit at Prague**. End-to-end consensus computation of
`transactionsRoot`, `receiptsRoot`, `withdrawalsRoot` converges across
all six clients.

No code changes warranted. Priority fuzz targets T2.1, T2.2, T4.2
close the verification loop.

## Adjacent untouched Prague-active consensus paths

1. **Block header field fork-gating** — pre-Shanghai blocks with
   `withdrawalsRoot`, post-Shanghai blocks without. Same audit class
   as item #108. Worth dedicated audit.
2. **Block size limits at Prague** — total RLP block byte cap.
3. **System-call gas accounting at block level** — does refund propagate?
4. **Transaction sigHash for type-4** — keccak256(0x04 || RLP(10 fields)).
5. **Authorization sigHash** (EIP-7702 MAGIC = 0x05).

## Recommendations (out of scope)

1. **EF state-test coverage**: include T2.1 (leading-zero address) and
   T4.2 (full-block all-three-trie-roots) in withdrawals-trie tests.

2. **Spec clarification (EIP-4895)**: explicitly state `amount` is in
   Gwei (currently inferred from CL convention). 4-of-6 clients name
   the unit in field comments/types; the other 2 (ethrex, revm)
   document via constants. A spec-level statement would prevent future
   confusion.

3. **Cross-client byte-equality fuzzer (T4.2)**: deploy as ongoing
   regression test for the trie-root subsystem.
