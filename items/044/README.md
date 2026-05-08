---
status: final
impact: custom-chain
last_update: 2026-05-05
builds_on: []
eips: [EIP-3541, EIP-7702]
splits: [reth]
# main_md_summary: revm/reth bytecode-decoder rejects malformed `0xef01...` prefixes as bad EIP-7702 designators; 5 strict clients accept as legacy bytecode
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 44: reth/revm raw bytecode decoding reserves the full `0xef01` prefix family

## Summary

Five clients (geth, besu, erigon, ethrex, nethermind) classify bytecode as a
7702 delegation designator only when it is **exactly** 23 bytes long with
the **exact** `0xef0100` prefix; anything else with an `0xef01...` prefix is
ordinary legacy bytecode. revm classifies *any* `0xef01`-prefixed bytecode
as "must be 7702" inside `Bytecode::new_raw_checked`, returning a decode
error when length ≠ 23 or version-byte ≠ `0x00`. reth wires
`Bytecode::new_raw_checked` into its genesis-alloc importer and (via
`Bytecode::new_raw`, which `expect`s success) into RPC and state-provider
paths. The asymmetry is **not** mainnet-reachable post-EIP-3541 (no contract
created after London can have an `0xEF`-prefixed runtime), and a mainnet
MDBX scan of 2.3 M bytecodes (`items/044/scan_mdbx`) returned zero malformed
`0xef01...` candidates. It remains exploitable on **custom genesis / state
fixtures / CTF environments** that pre-load malformed `0xef01...` runtime
code: the other five clients accept the state and execute the bytecode as
legacy; reth refuses to import or panics in `Bytecode::new_raw`. Osaka does
not change EIP-7702 designator format or the `Bytecode` decoder.

## Question

Given on-chain runtime bytecode of the form `0xef 0x01 <anything else>` —
e.g. wrong version byte (`0xef0102…`), correct prefix but wrong length
(`0xef0100…` of 22 bytes or 24 bytes), correct length but version byte ≠
`0x00` (`0xef0101 || 20 bytes`) — does any client treat it differently from
the rest? Specifically, does any client refuse to load such code, or
interpret it as a delegation designator and follow it as a 7702 redirect?

## Hypotheses

- **H1.** geth, besu, erigon, ethrex, nethermind use the strict predicate
  `len == 23 && prefix == 0xef0100` for both designator detection and
  delegation following; malformed `0xef01...` code is treated as legacy.
- **H2.** revm's `Bytecode::new_raw_checked` shortcuts on the 2-byte prefix
  `0xef01` and rejects anything that is not exactly the canonical
  designator format.
- **H3.** reth's genesis-alloc importer uses `Bytecode::new_raw_checked`
  and surfaces the decode error as a hard import failure.
- **H4.** Mainnet (post-EIP-3541) has no malformed `0xef01...` runtime
  bytecode — it cannot be deployed via standard CREATE/CREATE2 on a
  London+ chain.
- **H5.** A custom genesis or pre-loaded state with a malformed `0xef01...`
  runtime is reachable via state-test / private-net / CTF infrastructure.
- **H6.** Osaka does not change the delegation predicate or the bytecode
  decoder.

## Findings

### geth

`core/types/tx_setcode.go:32–46`:

```go
// core/types/tx_setcode.go:32–46
// DelegationPrefix is used by code to denote the account is delegating to
// another account.
var DelegationPrefix = []byte{0xef, 0x01, 0x00}

// ParseDelegation tries to parse the address from a delegation slice.
func ParseDelegation(b []byte) (common.Address, bool) {
    if len(b) != 23 || !bytes.HasPrefix(b, DelegationPrefix) {
        return common.Address{}, false
    }
    return common.BytesToAddress(b[len(DelegationPrefix):]), true
}
```

Strict `len == 23 && hasPrefix(0xef0100)`. Malformed `0xef01...` returns
`(zero, false)` and is therefore treated as ordinary legacy bytecode by
all callers (`evm.resolveCode` falls through, the EIP-7702 dispatch never
fires). H1 ✓.

### besu

`evm/src/main/java/org/hyperledger/besu/evm/worldstate/CodeDelegationHelper.java:40–60`:

```java
// CodeDelegationHelper.java:40–60
public static final Bytes CODE_DELEGATION_PREFIX = Bytes.fromHexString("ef0100");
public static final int DELEGATED_CODE_SIZE = CODE_DELEGATION_PREFIX.size() + Address.SIZE;
...
public static boolean hasCodeDelegation(final Bytes code) {
  return code != null
      && code.size() == DELEGATED_CODE_SIZE
      && code.slice(0, CODE_DELEGATION_PREFIX.size()).equals(CODE_DELEGATION_PREFIX);
}
```

Same strict predicate (length-23 + exact 3-byte prefix). H1 ✓.

### erigon

`execution/types/set_code_tx.go:378–386`:

```go
// execution/types/set_code_tx.go:378–386
// ParseDelegation tries to parse the address from a delegation slice.
func ParseDelegation(code []byte) (accounts.Address, bool) {
    if len(code) != DelegateDesignationCodeSize || !bytes.HasPrefix(code, params.DelegatedDesignationPrefix) {
        return accounts.NilAddress, false
    }
    var addr common.Address
    copy(addr[:], code[len(params.DelegatedDesignationPrefix):])
    return accounts.InternAddress(addr), true
}
```

`DelegateDesignationCodeSize == 23`,
`params.DelegatedDesignationPrefix == 0xef0100`. Bit-for-bit equivalent to
geth. H1 ✓.

### revm

`crates/bytecode/src/bytecode/mod.rs:172–205`:

```rust
// crates/bytecode/src/bytecode/mod.rs:147–182
/// Creates a new raw [`Bytecode`].
///
/// # Panics
///
/// Panics if bytecode is in incorrect format. If you want to handle errors use [`Self::new_raw_checked`].
#[inline]
pub fn new_raw(bytecode: Bytes) -> Self {
    Self::new_raw_checked(bytecode).expect("Expect correct bytecode")
}
...
/// Creates a new raw [`Bytecode`].
///
/// Returns an error on incorrect bytecode format.
#[inline]
pub fn new_raw_checked(bytes: Bytes) -> Result<Self, BytecodeDecodeError> {
    if bytes.starts_with(EIP7702_MAGIC_BYTES) {
        Self::new_eip7702_raw(bytes).map_err(Into::into)
    } else {
        Ok(Self::new_legacy(bytes))
    }
}

/// Creates a new EIP-7702 [`Bytecode`] from raw bytes.
///
/// Returns an error if the bytes are not valid EIP-7702 bytecode.
#[inline]
pub fn new_eip7702_raw(bytes: Bytes) -> Result<Self, Eip7702DecodeError> {
    if bytes.len() != 23 {
        return Err(Eip7702DecodeError::InvalidLength);
    }
    if !bytes.starts_with(EIP7702_MAGIC_BYTES) {
        return Err(Eip7702DecodeError::InvalidMagic);
    }
    if bytes[2] != EIP7702_VERSION {
        return Err(Eip7702DecodeError::UnsupportedVersion);
    }
    ...
}
```

`EIP7702_MAGIC_BYTES = 0xef01` (only 2 bytes — note this is the 2-byte
prefix, *not* the canonical 3-byte `0xef0100` designator marker). Any
bytecode whose first two bytes are `0xef 0x01` enters the EIP-7702 branch;
length / version mismatches become `Eip7702DecodeError::*`. H2 ✓.

The five other clients use a 3-byte (`0xef 0x01 0x00`) match, where the
third byte is the canonical version byte fixed at 0; revm short-circuits on
the 2-byte prefix and treats the third byte as a versioned dispatch
(currently only version `0x00` is recognised).

### ethrex

`crates/vm/levm/src/utils.rs:178–186`:

```rust
// crates/vm/levm/src/utils.rs:178–186
pub fn code_has_delegation(code: &Bytes) -> Result<bool, VMError> {
    if code.len() == EIP7702_DELEGATED_CODE_LEN {
        let first_3_bytes = &code.get(..3).ok_or(InternalError::Slicing)?;
        return Ok(*first_3_bytes == SET_CODE_DELEGATION_BYTES);
    }
    Ok(false)
}
```

`EIP7702_DELEGATED_CODE_LEN == 23` (`crates/vm/levm/src/constants.rs:89`),
`SET_CODE_DELEGATION_BYTES == [0xef, 0x01, 0x00]`. Strict predicate. H1 ✓.

### nethermind

`src/Nethermind/Nethermind.Core/Eip7702Constants.cs:9–21`:

```csharp
// Nethermind.Core/Eip7702Constants.cs:9–21
public static class Eip7702Constants
{
    private readonly static byte[] _delegationHeader = [0xef, 0x01, 0x00];
    public const byte Magic = 0x05;
    public static ReadOnlySpan<byte> DelegationHeader => _delegationHeader.AsSpan();

    public static readonly UInt256 DelegationDesignatorLength = 23;

    private static readonly int HeaderLength = DelegationHeader.Length;
    public static bool IsDelegatedCode(ReadOnlySpan<byte> code) =>
        code.Length == HeaderLength + Address.Size
        && DelegationHeader.SequenceEqual(code[..DelegationHeader.Length]);
}
```

Strict 3-byte header + length 23 (= 3 + 20). H1 ✓.

### reth (importer wiring)

`crates/storage/db-common/src/init.rs:326–342`:

```rust
// crates/storage/db-common/src/init.rs:326–342
for (address, account) in alloc {
    let bytecode_hash = if let Some(code) = &account.code {
        match Bytecode::new_raw_checked(code.clone()) {
            Ok(bytecode) => {
                let hash = bytecode.hash_slow();
                contracts.insert(hash, bytecode);
                Some(hash)
            }
            Err(err) => {
                error!(%address, %err, "Failed to decode genesis bytecode.");
                return Err(DatabaseError::Other(err.to_string()).into());
            }
        }
    } else {
        None
    };
    ...
}
```

Genesis import fails outright when *any* alloc account holds a malformed
`0xef01...` runtime bytecode. The same `new_raw_checked` is invoked at line
724 (test-utility path). The non-checked sibling `Bytecode::new_raw` is
used in RPC / state-provider code, where it `expect("Expect correct
bytecode")`s — i.e. panics on malformed `0xef01...`. H3 ✓.

H4 ✓ (mainnet scan of 2,301,834 contracts via `items/044/scan_mdbx` yielded
zero malformed `0xef01...` candidates).

H5 ✓ (the issue is reachable through any pre-state injection mechanism:
state-test fixtures, private-net genesis, CTF environments,
`debug_setStateOverride` RPC pipelines, etc.).

H6 ✓ — Osaka inherits the EIP-7702 designator format unchanged and the
`Bytecode` decoder is not modified by any Osaka-introduced EIP.

## Cross-reference table

| Client | Delegation predicate | Treatment of malformed `0xef01...` runtime | Genesis import behaviour |
|---|---|---|---|
| geth | strict `len==23 && prefix==0xef0100` | legacy bytecode (run as opcodes) | succeeds; arbitrary code accepted |
| besu | strict `len==23 && prefix==0xef0100` | legacy bytecode | succeeds |
| erigon | strict `len==23 && prefix==0xef0100` | legacy bytecode | succeeds |
| revm | shortcut on 2-byte `0xef01` → "must be 7702" | `Eip7702DecodeError::*` from `new_raw_checked`; panic from `new_raw` | n/a (library) |
| reth | uses revm's `new_raw_checked` | hard import failure | **fails** `init_genesis` with decode error |
| ethrex | strict `len==23 && prefix==0xef0100` | legacy bytecode | succeeds |
| nethermind | strict `len==23 && prefix==0xef0100` | legacy bytecode | succeeds |

## Empirical tests

* **Mainnet scan (already executed)**: `items/044/scan_mdbx` enumerated
  2,301,834 contract bytecodes from a mainnet MDBX snapshot. Zero
  candidates with `code[0..2] == 0xef01` and `(len != 23 || code[2] != 0x00)`.
  This empirically rules out a *current-mainnet* fork.
* **Differential reproducer (custom genesis)**:
  `items/015/verify_fork/src/bin/eip7702_prefix.rs` (referenced by original
  audit) — `cargo run --bin eip7702_prefix` constructs a genesis alloc
  containing a malformed `0xef0102 || 20 bytes` runtime; geth/besu/erigon/
  ethrex/nethermind import the genesis cleanly and execute the bytecode as
  legacy; reth fails `init_genesis` with `Failed to decode genesis bytecode.`.
* **Suggested state-test**: a state-test fixture with `pre[0xCAFE].code =
  "ef0100" + 18 bytes` (length-21 designator-shaped but too short). All
  five strict clients should treat this as legacy bytecode and execute
  `EF 01 00 ...` as opcodes (which immediately fault on the invalid
  opcode `0xEF`); reth should refuse to load the state.

## Mainnet reachability section omitted

`impact: custom-chain` — exists but only triggerable on a custom chain
configuration, not on canonical mainnet under current state.

## Conclusion

Confirmed cross-client divergence in raw-bytecode classification of the
`0xef01` prefix family. Five clients (geth, besu, erigon, ethrex,
nethermind) match the EIP-7702 designator strictly on the 3-byte
`0xef0100` prefix + 23-byte length and treat all other `0xef01...` payloads
as legacy bytecode. revm/reth shortcut on the 2-byte `0xef01` prefix and
reject malformed payloads at the bytecode-decoder layer. The divergence is
reachable on custom genesis or arbitrary-prestate environments but
**not** on canonical mainnet (EIP-3541 blocks new `0xEF`-prefixed
deployments since London; mainnet scan returned zero pre-existing
candidates). Osaka does not modify either the designator predicate or the
bytecode decoder. No mainnet fork action; preserve in the differential
seed set for any custom-chain or genesis-injection harness.
