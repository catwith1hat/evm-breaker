---
status: source-code-reviewed
impact: custom-chain
last_update: 2026-12-14
builds_on: []
eips: [EIP-3541, EIP-7702]
splits: [reth]
# main_md_summary: evm2 preserves revm's strict 0xef01 prefix rejection in Bytecode::new_raw_checked; reth still wires it into genesis/init-state/RPC-override/rpc-provider paths (never calling evm2::Bytecode::from_stored) while 5 clients accept malformed 0xef01... as legacy bytecode
go_ethereum_version: v1.17.11-40-gd8087aba2
ethrex_version: v33.0.0-149-g7d85e3fe8
besu_version: main-rel-v26.12.0-1-g2e4ba6ee8a
reth_version: v2.12.1-116-g633973fb04
evm2_version: v1.0.0
erigon_version: v3.8.3-1605-gdc2e58c41e
nethermind_version: 2.4.0-preview-g73e998f1ba
---

# 44: reth/evm2 raw bytecode decoding reserves the full `0xef01` prefix family

## Summary

**2026-12-14 re-verification (2026-12-13 pins): divergence STILL ACTIVE (`splits: [reth]`, `impact: custom-chain`).**

Five clients (geth, besu, erigon, ethrex, nethermind) classify stored runtime
bytecode as an EIP-7702 delegation designator under Prague, Osaka, and Amsterdam
only when it is **exactly** 23 bytes long with the **exact** 3-byte `0xef0100`
prefix; any other `0xef01...` payload is accepted into state, genesis, and RPC
state overrides as ordinary legacy bytecode (halting with invalid opcode `0xEF`
if executed).

In May 2026, `revm`'s `Bytecode::new_raw_checked` reserved the 2-byte prefix
`0xef01` as "must be EIP-7702", returning `Eip7702DecodeError::InvalidLength`
or `UnsupportedVersion` for non-23-byte or wrong-version `0xef01...` payloads,
and `reth` wired `new_raw_checked` / panicking `new_raw` into genesis import,
RPC, and state-provider paths.

On the **2026-12-13** pins (`reth` v2.12.1-116-g633973fb04 having replaced
`bluealloy/revm` with `alloy-rs/evm2` v1.0.0):

1. `vendor/evm2` **retained** the strict 2-byte `0xef01` shortcut in
   `Bytecode::new_raw_checked` (and panicking `Bytecode::new_raw`), while adding
   a tolerant constructor `Bytecode::from_stored` specifically to classify
   malformed `0xef01...` bytes read from state as `BytecodeKind::Legacy` ("since
   it may have been deployed before EIP-3541"). `evm2` uses `from_stored` in its
   own serde deserializer, EEST state loader, and CLI benchmark fixture loader.
2. **`vendor/reth` does not call `Bytecode::from_stored` anywhere in `crates/`**.
   While `reth`'s snap-sync bytecode store was patched with an explicit fallback
   (`.unwrap_or_else(|_| Bytecode::new_legacy(code))`), `reth` still calls
   `Bytecode::new_raw_checked` or panicking `Bytecode::new_raw` in **four live
   production paths**:
   - **Genesis import** (`vendor/reth/crates/storage/db-common/src/init.rs:394`,
     `insert_state` ← `insert_genesis_state` ← `init_genesis`) — aborts with
     `"Failed to decode genesis bytecode."`.
   - **State dump import (`init-state`)** (`init.rs:1066` `write_account_to_db`,
     `init.rs:1171` `write_account_to_db_v2`) — aborts with
     `"Invalid bytecode for {address}: {e}"`.
   - **RPC state overrides** (`vendor/reth/crates/rpc/rpc-eth-types/src/cache/db.rs:193,199`,
     `override_bytecode`) — rejects `eth_call` / `eth_estimateGas` /
     `eth_simulateV1` overrides with `StateOverrideError::InvalidBytecode`.
   - **RPC state provider** (`vendor/reth/crates/storage/rpc-provider/src/lib.rs:1062,1117,1155`)
     — calls `Bytecode::new_raw`, panicking via `.expect("Expect correct bytecode")`.

The asymmetry remains **not** canonical-mainnet-reachable post-EIP-3541
(`vendor/EIPs/EIPS/eip-3541.md` blocks new `0xEF`-prefixed contract deployments
since London, and the May 2026 MDBX scan of 2,301,834 mainnet bytecodes in
`items/044/scan_mdbx` found zero malformed `0xef01...` contracts), while
remaining actively exploitable on **custom genesis, `init-state` dumps, RPC
state-override / simulation calls, state-test fixtures, and CTF/private-net
environments**.

## Question

Given on-chain or pre-state runtime bytecode of the form `0xef 0x01 <anything else>`
— e.g. wrong version byte (`0xef0102 || 20 bytes` or `0xef0101 || 20 bytes`),
correct prefix with wrong length (`0xef0100 || 19 bytes` or `0xef0100 || 21 bytes`),
or short legacy bytes (`0xef01`, `0xef0100`) — does any client on the 2026-12-13
pins refuse to load such code, panic, or misclassify it as an EIP-7702 delegation
designator under Prague / Osaka / Amsterdam?

Per canonical specs:
- `vendor/EIPs/EIPS/eip-3541.md` (Abstract & Remarks): *"Disallow new code
  starting with the `0xEF` byte to be deployed. Code already existing in the
  account trie starting with `0xEF` byte is not affected semantically by this
  change."* And *"already deployed code starting with this instruction will
  continue to abort execution."*
- `vendor/EIPs/EIPS/eip-7702.md` (Specification): a delegation indicator is
  specifically `0xef0100 || address` (23 bytes); *"Accounts with any other code
  values may not originate transactions."*

## Hypotheses

- **H1.** Under Prague, Osaka, and Amsterdam, geth, besu, erigon, ethrex, and
  nethermind use the strict predicate `len == 23 && prefix == 0xef0100` for
  delegation detection, accept arbitrary raw bytes in genesis/state/RPC-override
  paths, and treat malformed `0xef01...` bytecode as legacy code.
- **H2.** `evm2` v1.0.0 preserves `revm`'s 2-byte `0xef01` prefix rejection in
  `Bytecode::new_raw_checked` / `Bytecode::new_raw`, even though it introduces a
  separate tolerant constructor `Bytecode::from_stored`.
- **H3.** `reth` (post-`evm2` migration) still wires `Bytecode::new_raw_checked`
  and `Bytecode::new_raw` into genesis import, `init-state` dump import, RPC
  state overrides, and `RpcBlockchainStateProvider`, surfacing decode errors or
  panics on malformed `0xef01...` bytecode.
- **H4.** Canonical mainnet (post-EIP-3541) has no malformed `0xef01...` runtime
  bytecode — it cannot be deployed via `CREATE`/`CREATE2` or create transactions
  on a London+ chain.
- **H5.** A custom genesis, `init-state` dump, RPC `stateOverride`, or
  pre-loaded state with malformed `0xef01...` runtime code triggers a live
  1-vs-5 divergence on `reth` vs. the other five clients.
- **H6.** Neither Osaka nor Amsterdam (Glamsterdam) changes the EIP-7702
  delegation predicate (`0xef0100 || 20 bytes`) for existing state code, though
  `evm2`'s EIP-7928 BAL decoder (`BalCodeChange::try_from`) also calls
  `Bytecode::new_raw_checked`, and `geth` adds future Bogota-gated EIP-7851
  (`0xef0101 || 20 bytes`) support.

## Findings

### geth

`vendor/go-ethereum/core/types/tx_setcode.go:33-63`:

```go
// core/types/tx_setcode.go:33-63
const DelegationPrefixLength = int(3)

var EIP7702DelegationPrefix = []byte{0xef, 0x01, 0x00}
var EIP7851DelegationPrefix = []byte{0xef, 0x01, 0x01}

func ParseDelegation(b []byte) (common.Address, bool) {
	return ParseDelegationForFork(b, true)
}

func ParseDelegationForFork(b []byte, isBogota bool) (common.Address, bool) {
	if len(b) != 23 || !(bytes.HasPrefix(b, EIP7702DelegationPrefix) || (isBogota && bytes.HasPrefix(b, EIP7851DelegationPrefix))) {
		return common.Address{}, false
	}
	return common.BytesToAddress(b[DelegationPrefixLength:]), true
}

func IsEIP7702Delegation(b []byte) bool {
	return len(b) == 23 && bytes.HasPrefix(b, EIP7702DelegationPrefix)
}
```

- **Prague / Osaka / Amsterdam execution & warming**: all live call-resolution
  and warming paths call `types.ParseDelegationForFork(code, rules.IsBogota)`:
  `vendor/go-ethereum/core/vm/evm.go:717,731` (`resolveCode`, `resolveCodeHash`),
  `vendor/go-ethereum/core/vm/operations_acl.go:412,505` (Prague/Osaka and
  Amsterdam call gas calculators), and
  `vendor/go-ethereum/core/state_transition.go:930,1039` (recipient warming and
  EIP-2780 runtime gas). Because `IsBogota == false` on Prague, Osaka, and
  Amsterdam, this evaluates the strict predicate
  `len(b) == 23 && bytes.HasPrefix(b, []byte{0xef, 0x01, 0x00})`.
- **EIP-3607 sender & EIP-7702 authority validation**: both
  `vendor/go-ethereum/core/state_transition.go:605` (sender check) and
  `state_transition.go:1160` (`validateAuthorization`) unconditionally call
  `types.IsEIP7702Delegation(code)` (strict `0xef0100` + 23 bytes). Note that
  `applyAuthorization` (`state_transition.go:1182`) calls `types.ParseDelegation`
  (which passes `isBogota = true`), but it is strictly guarded immediately
  beforehand by `validateAuthorization` at line 1178 (which rejects any non-empty
  non-`0xef0100` code, including `0xef0101`).
- **Genesis import & RPC state overrides**:
  `vendor/go-ethereum/core/genesis.go:157,197` (`statedb.SetCode(addr, account.Code, tracing.CodeChangeGenesis)`)
  and `vendor/go-ethereum/internal/ethapi/override/override.go:99-100`
  (`statedb.SetCode(addr, *account.Code, ...)`) accept arbitrary raw bytes with
  no prefix validation.
- **Forward-looking Bogota note**: under the future Bogota fork (`IsBogota == true`),
  geth additionally recognizes draft EIP-7851 ECDSA-disabled delegations
  (`0xef0101 || 20 bytes`; see `vendor/EIPs/EIPS/eip-7851.md` and
  `vendor/go-ethereum/core/vm/eips.go:426`). None of the other five clients
  implement EIP-7851 yet, but this code path is strictly fork-gated behind
  `IsBogota` and inactive under Prague, Osaka, and Amsterdam. H1 ✓.

### besu

`vendor/besu/evm/src/main/java/org/hyperledger/besu/evm/worldstate/CodeDelegationHelper.java:40-60`:

```java
// CodeDelegationHelper.java:40-60
public static final Bytes CODE_DELEGATION_PREFIX = Bytes.fromHexString("ef0100");
public static final int DELEGATED_CODE_SIZE = CODE_DELEGATION_PREFIX.size() + Address.SIZE;
...
public static boolean hasCodeDelegation(final Bytes code) {
  return code != null
      && code.size() == DELEGATED_CODE_SIZE
      && code.slice(0, CODE_DELEGATION_PREFIX.size()).equals(CODE_DELEGATION_PREFIX);
}
```

- **Delegation checks**: every EVM and protocol-layer check (`AbstractCallOperation.java:257,440`,
  `AbstractCallOperationV2.java:256,427`, `PragueGasCalculator.java:120`,
  `CodeDelegationProcessor.java:136`, `MainnetTransactionValidator.java:380`,
  `TopLevelTransactionSupport.java:84,134`) routes through `hasCodeDelegation`,
  enforcing strict `size == 23 && prefix == 0xef0100`.
- **Genesis import & RPC state overrides**:
  `vendor/besu/ethereum/core/src/main/java/org/hyperledger/besu/ethereum/chain/GenesisState.java:182`
  (`account.setCode(genesisAccount.code())`) and
  `vendor/besu/ethereum/core/src/main/java/org/hyperledger/besu/ethereum/transaction/TransactionSimulator.java:605`
  (`override.getCode().ifPresent(code -> account.setCode(Bytes.fromHexString(code)))`)
  store raw bytes without prefix rejection. Malformed `0xef01...` code is
  accepted and treated as legacy bytecode. H1 ✓.

### erigon

`vendor/erigon/execution/types/set_code_tx.go:36,448-460` and
`vendor/erigon/execution/protocol/params/protocol.go:268`:

```go
// execution/protocol/params/protocol.go:268
DelegatedDesignationPrefix = []byte{0xef, 0x01, 0x00}

// execution/types/set_code_tx.go:36,448-455
const DelegateDesignationCodeSize = 23

func ParseDelegation(code []byte) (accounts.Address, bool) {
	if len(code) != DelegateDesignationCodeSize || !bytes.HasPrefix(code, params.DelegatedDesignationPrefix) {
		return accounts.NilAddress, false
	}
	var addr common.Address
	copy(addr[:], code[len(params.DelegatedDesignationPrefix):])
	return accounts.InternAddress(addr), true
}
```

- **Delegation checks**: `ParseDelegation` is the single predicate used across
  state resolution (`vendor/erigon/execution/state/transaction_state.go:956,975`),
  frame validation (`execution/protocol/frame_validation.go:278,290`), txpool
  (`txnprovider/txpool/pool.go:3014`), and block building
  (`execution/builder/exec.go:485`), strictly requiring `len == 23` and the
  3-byte `0xef0100` prefix.
- **Genesis import & RPC state overrides**:
  `vendor/erigon/execution/state/genesiswrite/genesis_write.go:494`
  (`statedb.SetCode(address, account.Code, tracing.CodeChangeGenesis)`),
  `vendor/erigon/rpc/ethapi/state_overrides.go:45-46` (`ts.SetCode(...)`), and
  `vendor/erigon/rpc/ethapi/override_reader.go:75-76` (`accounts.NewCode(*account.Code)`)
  accept arbitrary raw bytes without prefix validation. H1 ✓.

### evm2

`vendor/reth/Cargo.toml:452` pins `evm2 = { version = "1.0.0", default-features = false }`
(replacing `revm`), and `vendor/reth/Cargo.toml:415` uses
`reth-primitives-traits = "0.9.0"`, whose `Bytecode` newtype wraps
`evm2::bytecode::Bytecode` (see `vendor/reth/crates/evm/evm/src/database.rs:71`
and `vendor/reth/crates/engine/execution-cache/src/txpool.rs:45`).

**1. `evm2` bytecode decoder (`vendor/evm2/crates/evm2/src/constants.rs:41-50`, `vendor/evm2/crates/evm2/src/bytecode/mod.rs:192-250`)**:

```rust
// vendor/evm2/crates/evm2/src/constants.rs:41-50
pub const EIP7702_MAGIC: u16 = 0xEF01;
pub const EIP7702_MAGIC_BYTES: &[u8] = &EIP7702_MAGIC.to_be_bytes();
pub const EIP7702_VERSION: u8 = 0;
pub const EIP7702_BYTECODE_LEN: usize = 23;

// vendor/evm2/crates/evm2/src/bytecode/mod.rs:192-250
#[inline]
pub fn new_raw(bytecode: Bytes) -> Self {
    Self::new_raw_checked(bytecode).expect("Expect correct bytecode")
}
...
#[inline]
pub fn new_raw_checked(bytes: Bytes) -> Result<Self, BytecodeDecodeError> {
    if bytes.starts_with(EIP7702_MAGIC_BYTES) {
        Self::new_eip7702_raw(bytes).map_err(Into::into)
    } else {
        Ok(Self::new_legacy(bytes))
    }
}

/// Creates a new [`Bytecode`] from code read from state.
///
/// Valid EIP-7702 delegation designators become EIP-7702 bytecode and anything else is legacy
/// code. Unlike [`Self::new_raw_checked`], code starting with the EIP-7702 magic that is not a
/// valid designator is accepted as legacy, since it may have been deployed before EIP-3541.
#[inline]
pub fn from_stored(bytes: Bytes) -> Self {
    if Self::check_eip7702(&bytes).is_ok() {
        Self::from_valid_eip7702(bytes)
    } else {
        Self::new_legacy(bytes)
    }
}

fn check_eip7702(bytes: &[u8]) -> Result<(), Eip7702DecodeError> {
    if bytes.len() != EIP7702_BYTECODE_LEN {
        return Err(Eip7702DecodeError::InvalidLength);
    }
    if !bytes.starts_with(EIP7702_MAGIC_BYTES) {
        return Err(Eip7702DecodeError::InvalidMagic);
    }
    if bytes[2] != EIP7702_VERSION {
        return Err(Eip7702DecodeError::UnsupportedVersion);
    }
    Ok(())
}
```

- `evm2` **preserves** `revm`'s 2-byte `0xef01` prefix reservation in
  `Bytecode::new_raw_checked` and `Bytecode::new_raw`: any input beginning with
  `0xef01` that fails `len == 23` or `bytes[2] == 0x00` returns
  `Err(BytecodeDecodeError::Eip7702(InvalidLength | UnsupportedVersion))` from
  `new_raw_checked` and **panics** in `new_raw`. H2 ✓.
- `evm2` *also* introduces `Bytecode::from_stored` (lines 221–227, explicitly
  unit-tested in `from_stored_accepts_non_designator_magic_as_legacy` at lines
  533–551) which accepts malformed `0xef01...` payloads as `BytecodeKind::Legacy`.
  Inside `vendor/evm2`, `from_stored` is used for serde deserialization
  (`crates/evm2/src/bytecode/serde_impl.rs:47,66`), the EEST state loader
  (`crates/eest/src/state.rs:9`), and the CLI fixture runner
  (`crates/cli/src/run.rs:681`).
- Once constructed as `BytecodeKind::Legacy`, `evm2`'s execution engine checks
  `code.is_eip7702()` / `code.eip7702_address()` (`crates/evm2/src/ethereum/mod.rs:447,604`,
  `ethereum/eip7702.rs:280,286`, `interpreter/instructions/system.rs:100`), which
  only match `BytecodeKind::Eip7702`.
- Separately, `evm2`'s EIP-7928 BAL converter `BalCodeChange::try_from`
  (`crates/evm2/src/evm/bal/changes.rs:135`; propagated through
  `AccountBal::try_from` and `Bal::try_from`, tested at `bal/list.rs:618-637`
  with `[0xef, 0x01, 0xde]`) calls `Bytecode::new_raw_checked`. On valid
  post-EIP-3541 Amsterdam blocks, a code change can never emit malformed
  `0xef01...`, so this only rejects invalid/forged BALs.

**2. `reth` caller & importer wiring (`vendor/reth`)**:

A search across all of `vendor/reth/crates/` shows **zero** calls to
`Bytecode::from_stored`. Instead, `reth` still calls `Bytecode::new_raw_checked`
or `Bytecode::new_raw` in four live production paths:

1. **Genesis initialization** — `vendor/reth/crates/storage/db-common/src/init.rs:392-407`
   (`insert_state`, invoked via `insert_genesis_state` at line 368 from
   `init_genesis` at line 317):

   ```rust
   // vendor/reth/crates/storage/db-common/src/init.rs:392-407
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
   ```

   Genesis import still fails outright whenever any `alloc` account carries
   malformed `0xef01...` bytecode.

2. **State dump import (`init-state`, storage v1 & v2)** —
   `vendor/reth/crates/storage/db-common/src/init.rs:1065-1075`
   (`write_account_to_db`, called from `dump_state` at line 751) and
   `init.rs:1170-1180` (`write_account_to_db_v2`, called from `dump_state_v2` at
   line 850):

   ```rust
   // vendor/reth/crates/storage/db-common/src/init.rs:1065-1067 (and identically at 1170-1172)
   let bytecode_hash = if let Some(code) = &genesis_account.code {
       let bytecode = Bytecode::new_raw_checked(code.clone())
           .map_err(|e| eyre::eyre!("Invalid bytecode for {address}: {e}"))?;
   ```

3. **RPC state overrides (`eth_call`, `eth_estimateGas`, `eth_simulateV1`)** —
   `vendor/reth/crates/rpc/rpc-eth-types/src/cache/db.rs:111-113,191-204`
   (`apply_state_overrides_with_state` → `override_bytecode`):

   ```rust
   // vendor/reth/crates/rpc/rpc-eth-types/src/cache/db.rs:191-204
   fn override_bytecode(code: Bytes) -> Result<Bytecode, BytecodeDecodeError> {
       if code.is_empty() || code.len() > MAX_CODE_SIZE_AMSTERDAM {
           return Bytecode::new_raw_checked(code)
       }
       if let Some(bytecode) = OVERRIDE_BYTECODES.get(&code) {
           return Ok(bytecode)
       }
       let bytecode = Bytecode::new_raw_checked(code)?;
       ...
   }
   ```

   Directly invokes `evm2::bytecode::Bytecode::new_raw_checked` and surfaces
   `StateOverrideError::InvalidBytecode(BytecodeDecodeError)`
   (`vendor/reth/crates/rpc/rpc-eth-types/src/error/mod.rs:258`), rejecting RPC
   state overrides with malformed `0xef01...` code that the other five clients
   accept.

4. **RPC state provider (`RpcBlockchainStateProvider`)** —
   `vendor/reth/crates/storage/rpc-provider/src/lib.rs:1062,1117,1155`: calls
   `Bytecode::new_raw(...)` directly on code fetched over RPC, which **panics**
   on malformed `0xef01...`.

By contrast, `reth`'s **snap-sync** bytecode store
(`vendor/reth/crates/snap-sync/src/bytecode/store.rs:85-88`) was explicitly
patched with a fallback:

```rust
// vendor/reth/crates/snap-sync/src/bytecode/store.rs:85-88
// Code deployed before EIP-3541 can carry the delegation prefix without being
// one, so authenticated bytes that do not parse as a delegation are legacy code.
let code = Bytecode::new_raw_checked(code.clone())
    .unwrap_or_else(|_| Bytecode::new_legacy(code));
```

This confirms that `reth` is aware of the EIP-3541 / `0xef01` distinction, yet
only patched snap-sync and left `init_genesis`, `init-state`, RPC state
overrides, and `RpcBlockchainStateProvider` on strict `new_raw_checked` /
`new_raw`. H3 ✓.

### ethrex

`vendor/ethrex/crates/common/types/account.rs:861-872` and
`vendor/ethrex/crates/vm/levm/src/utils.rs:207-212`:

```rust
// vendor/ethrex/crates/common/types/account.rs:863-872
pub const EIP7702_DELEGATION_PREFIX: [u8; 3] = [0xef, 0x01, 0x00];
pub const EIP7702_DELEGATED_CODE_LEN: usize = 23;

pub fn is_eip7702_delegation(code: &[u8]) -> bool {
    code.len() == EIP7702_DELEGATED_CODE_LEN && code.starts_with(&EIP7702_DELEGATION_PREFIX)
}

// vendor/ethrex/crates/vm/levm/src/utils.rs:207-212
pub fn code_has_delegation(code: &[u8]) -> Result<bool, VMError> {
    Ok(ethrex_common::types::is_eip7702_delegation(code))
}
```

- **Delegation checks**: LEVM (`utils.rs:207-229`, `opcode_handlers/system.rs:41-58`,
  `hooks/default_hook.rs:228,860`) and blockchain state validation
  (`crates/blockchain/blockchain.rs:9611`) all enforce the strict 23-byte +
  3-byte `0xef0100` predicate (`SET_CODE_DELEGATION_BYTES = [0xef, 0x01, 0x00]`,
  `crates/vm/levm/src/constants.rs:97-100`).
- **Genesis import & RPC state overrides**:
  `vendor/ethrex/crates/storage/store.rs:7314` (`Code::from_bytecode(account.code, &NativeCrypto)`)
  and `vendor/ethrex/crates/networking/rpc/types/state_override.rs:103` →
  `vendor/ethrex/crates/blockchain/vm.rs:492-496` (`synthetic_code` →
  `Code::from_bytecode_unchecked`) wrap arbitrary bytes into `Code`
  (`account.rs:177-208`) without any prefix rejection. H1 ✓.

### nethermind

`vendor/nethermind/src/Nethermind/Nethermind.Core/Eip7702Constants.cs:10-28`:

```csharp
// Nethermind.Core/Eip7702Constants.cs:10-28
public static class Eip7702Constants
{
    private readonly static byte[] _delegationHeader = [0xef, 0x01, 0x00];
    public const byte Magic = 0x05;
    public const int DelegationHeaderLength = 3;
    public static ReadOnlySpan<byte> DelegationHeader => _delegationHeader.AsSpan();
    public static readonly UInt256 DelegationDesignatorLength = 23;
    public const ulong PerAuthBaseCost = 12_500;

    public static bool IsDelegatedCode(ReadOnlySpan<byte> code) =>
        code.Length == DelegationHeaderLength + Address.Size
        && DelegationHeader.SequenceEqual(code[..DelegationHeaderLength]);
}
```

- **Delegation checks**: `CodeInfo.DelegatedAddress`
  (`Nethermind.Evm/CodeAnalysis/CodeInfo.cs:110-132`),
  `ICodeInfoRepository.TryGetDelegatedAddress`
  (`Nethermind.Evm/ICodeInfoRepository.cs:60-70`), and
  `IReadOnlyStateProvider.IsDelegatedCode`
  (`Nethermind.Evm/State/IReadOnlyStateProvider.cs:37-38`) all enforce strict
  `code.Length == 23 && prefix == 0xef0100`.
- **Genesis import & RPC state overrides**:
  `Nethermind.Blockchain/GenesisBuilder.cs:67` (`stateProvider.InsertCode(...)`
  → `Nethermind.State/StateProvider.cs:182-215`) and
  `Nethermind.Evm/StateOverridesExtensions.cs:135-144` (`UpdateCode` →
  `stateProvider.InsertCode(...)`) store raw bytes with no prefix validation.
  H1 ✓.

---

**Summary of H4–H6**:
- **H4 ✓**: EIP-3541 (`vendor/EIPs/EIPS/eip-3541.md`) blocks deploying any new
  `0xEF`-prefixed contract on London+ chains (verified in `evm2` at
  `vendor/evm2/crates/evm2/src/evm/mod.rs:1799`). The historical May 2026
  mainnet MDBX scan of 2,301,834 bytecodes (`items/044/scan_mdbx`) yielded zero
  malformed `0xef01...` contracts.
- **H5 ✓**: The divergence remains directly triggerable on custom genesis files,
  `reth init-state` state dumps, `eth_call` / `eth_estimateGas` / `eth_simulateV1`
  RPC `stateOverride` requests, and `RpcBlockchainStateProvider` queries.
- **H6 ✓**: Neither Osaka nor Amsterdam modifies the EIP-7702 designator format
  (`0xef0100 || 20 bytes`) for stored accounts. `evm2`'s BAL deserializer
  (`BalCodeChange::try_from`) also calls `Bytecode::new_raw_checked`, and
  `geth`'s EIP-7851 (`0xef0101`) extension is gated behind the future Bogota
  fork (`IsBogota`).

## Cross-reference table

| Client | Delegation predicate (Prague / Osaka / Amsterdam) | Genesis / state-dump import of malformed `0xef01...` | RPC `stateOverride` of malformed `0xef01...` | Execution of malformed `0xef01...` |
|---|---|---|---|---|
| geth | Strict `len==23 && prefix==0xef0100` (`ParseDelegationForFork(..., IsBogota=false)`, `IsEIP7702Delegation`) | Succeeds (`genesis.go:157,197` `SetCode`) | Succeeds (`override.go:100` `SetCode`) | Legacy bytecode (halts on invalid opcode `0xEF`) |
| besu | Strict `len==23 && prefix==0xef0100` (`CodeDelegationHelper.hasCodeDelegation`) | Succeeds (`GenesisState.java:182` `setCode`) | Succeeds (`TransactionSimulator.java:605` `setCode`) | Legacy bytecode (halts on `0xEF`) |
| erigon | Strict `len==23 && prefix==0xef0100` (`types.ParseDelegation`) | Succeeds (`genesis_write.go:494` `SetCode`) | Succeeds (`state_overrides.go:46` `SetCode`) | Legacy bytecode (halts on `0xEF`) |
| evm2 (library) | Strict `BytecodeKind::Eip7702` after decode; **`new_raw_checked` / `new_raw` reject non-23B or version!=0 `0xef01...`**; `from_stored` accepts as `Legacy` | `eest` & `cli` use `from_stored` (succeeds); `BalCodeChange::try_from` uses `new_raw_checked` (errors) | Depends on caller (`new_raw_checked` errors; `from_stored` succeeds) | Legacy bytecode if loaded via `from_stored` / `new_legacy` |
| reth (client) | Delegates to `evm2`; **never calls `Bytecode::from_stored`** | **Fails** `init_genesis` (`init.rs:394`) and `init-state` (`init.rs:1066,1171`) via `new_raw_checked`; snap-sync patched (`store.rs:87-88`) | **Fails** with `StateOverrideError::InvalidBytecode` (`cache/db.rs:193,199`); `rpc-provider` **panics** (`lib.rs:1062,1117,1155`) | Unreachable via genesis/override (rejected before execution) |
| ethrex | Strict `len==23 && prefix==0xef0100` (`is_eip7702_delegation`) | Succeeds (`store.rs:7314` `Code::from_bytecode`) | Succeeds (`vm.rs:492-495` `synthetic_code`) | Legacy bytecode (halts on `0xEF`) |
| nethermind | Strict `len==23 && prefix==0xef0100` (`Eip7702Constants.IsDelegatedCode`) | Succeeds (`GenesisBuilder.cs:67` `InsertCode`) | Succeeds (`StateOverridesExtensions.cs:138` `InsertCode`) | Legacy bytecode (halts on `0xEF`) |

## Empirical tests

**Historical May 2026 empirical evidence (prior `revm` / May pins):**
- **Mainnet MDBX scan**: `items/044/scan_mdbx` enumerated 2,301,834 contract
  bytecodes from a mainnet MDBX snapshot and found **zero** accounts with
  `code[0..2] == 0xef01` and `(len != 23 || code[2] != 0x00)`. Because EIP-3541
  prevents new `0xEF`-prefixed deployments on London+ mainnet, this empirically
  rules out a current canonical-mainnet fork.
- **Historical `revm` probe**: `items/015/verify_fork/src/bin/eip7702_prefix.rs`
  confirmed under May 2026 `revm` that `0xef0101 || 20B`, `0xef0100 || 19B`,
  `0xef0100 || 21B`, and `0xef017f600056` all returned `Err` from
  `Bytecode::new_raw_checked` and panicked in `Bytecode::new_raw`.

**2026-12-13 pin verification status (`status: source-code-reviewed`):**
- `vendor/evm2/crates/evm2/src/bytecode/mod.rs:533-551` contains `evm2`'s own
  unit test `from_stored_accepts_non_designator_magic_as_legacy`, which
  explicitly asserts `assert!(Bytecode::new_raw_checked(bytes.clone()).is_err())`
  on `[0xEF, 0x01, 0x00, 0x60, 0x01]`, 22-byte `0xef0100...`, 24-byte
  `0xef0100...00`, and `[0xEF, 0x01, 0x01]` while asserting `Bytecode::from_stored`
  returns `BytecodeKind::Legacy`.
- Full 6-client differential runtime execution on the 2026-12-13 pins has not
  yet been executed inside the sandbox (offline/read-only dependency caches), so
  the vectors below remain in the fuzzing verification queue.

### F1 — Custom genesis with wrong-version 23-byte `0xef0102` bytecode

- **Pre-state**: Custom Prague (or Osaka/Amsterdam) genesis `alloc` containing:
  - `0x000000000000000000000000000000000000cafe`: `balance = 0`, `nonce = 1`,
    `code = 0xef01021111111111111111111111111111111111111111` (23 bytes: `0xef01`
    magic, version byte `0x02 != 0x00`, 20-byte payload `0x11..11`).
  - `0x1111111111111111111111111111111111111111`: `balance = 0`, `nonce = 1`,
    `code = 0x600160005500` (`PUSH1 1 PUSH1 0 SSTORE STOP`).
  - Sender `0xaaaa...aaaa`: `balance = 10 ETH`, `nonce = 0`, `code = 0x`.
- **Trigger**: Initialize each client with this genesis, then submit a call tx
  from `0xaaaa...aaaa` to `0x...cafe` with `gasLimit = 100000`, `data = 0x`.
- **Per-client expected outcome**:
  - **geth, besu, erigon, ethrex, nethermind**: Genesis import succeeds. Call to
    `0x...cafe` does **not** follow delegation to `0x11..11`; executes `0xEF` as
    an invalid opcode, consumes all gas (`status = 0`), leaves storage slot `0`
    unchanged.
  - **reth**: Genesis initialization **fails** inside
    `vendor/reth/crates/storage/db-common/src/init.rs:394-403` with
    `DatabaseError::Other("Unsupported Eip7702 version.")` (`"Failed to decode genesis bytecode."`). Node refuses to initialize chain.
- **Divergence claim**: Client initialization / chain-genesis consensus split:
  5 clients initialize and produce identical block-0/block-1 state and receipt
  roots; `reth` cannot import the genesis state at all.

### F2 — Custom genesis / `init-state` dump with length-mismatched `0xef0100` bytecode

- **Pre-state**: Custom Prague (or Osaka/Amsterdam) genesis `alloc` (or
  `reth init-state` state dump) containing:
  - `0x000000000000000000000000000000000000beef`: `balance = 0`, `nonce = 1`,
    `code = 0xef0100111111111111111111111111111111111111` (21 bytes: valid
    3-byte `0xef0100` prefix, truncated to 21 bytes instead of 23).
- **Trigger**: Import genesis (or load state dump via `init-state`), then call
  `0x...beef` with `gasLimit = 100000`.
- **Per-client expected outcome**:
  - **geth, besu, erigon, ethrex, nethermind**: Import succeeds; call executes
    `0xEF` as invalid opcode (exceptional halt, `status = 0`).
  - **reth**: Import **fails** with `Eip7702DecodeError::InvalidLength`
    (`"Eip7702 is not 23 bytes long"`) at `init.rs:394` (`init_genesis`) or
    `init.rs:1066`/`1171` (`init-state`).
- **Divergence claim**: Genesis/state-import failure on `reth` vs. clean state
  import and identical execution/receipt roots on the other 5 clients.

### F3 — RPC `eth_call` with `stateOverride` installing malformed `0xef01...` bytecode

- **Pre-state**: Any synced Prague/Osaka/Amsterdam node (including canonical
  mainnet state — no custom genesis needed).
- **Trigger**: JSON-RPC `eth_call` targeting `0x000000000000000000000000000000000000cafe`
  with state override:
  ```json
  {
    "0x000000000000000000000000000000000000cafe": {
      "code": "0xef01006001"
    }
  }
  ```
- **Per-client expected outcome**:
  - **geth, besu, erigon, ethrex, nethermind**: State override is accepted; the
    call executes `0xEF` as an invalid opcode and returns an EVM execution-error
    result (`invalid opcode: opcode 0xef not defined`).
  - **reth**: Rejected *before* EVM execution inside
    `vendor/reth/crates/rpc/rpc-eth-types/src/cache/db.rs:199`
    (`override_bytecode` → `Bytecode::new_raw_checked`) with
    `StateOverrideError::InvalidBytecode(Eip7702DecodeError::InvalidLength)`
    (`"Eip7702 is not 23 bytes long"`).
- **Divergence claim**: RPC simulation divergence on canonical mainnet nodes
  whenever state overrides supply non-designator `0xef01...` bytecode (and
  process panic in `RpcBlockchainStateProvider` at `rpc-provider/src/lib.rs:1062,1117,1155`
  if fetched from an upstream node holding such code).

## Conclusion

The May 2026 divergence is **not remediated** by `reth`'s migration from `revm`
to `evm2` v1.0.0 on the 2026-12-13 pins. Although `evm2` added a tolerant
`Bytecode::from_stored` constructor that matches the other five clients' strict
`len == 23 && prefix == 0xef0100` classification (and `reth` patched snap-sync
with a manual `new_legacy` fallback), `evm2::Bytecode::new_raw_checked` and
`new_raw` still reserve the full 2-byte `0xef01` prefix, and `reth` never calls
`from_stored` — leaving `init_genesis`, `init-state`, RPC `stateOverride`, and
`RpcBlockchainStateProvider` actively rejecting or panicking on malformed
`0xef01...` bytecode. Meanwhile, geth, besu, erigon, ethrex, and nethermind
all continue to accept malformed `0xef01...` bytecode as legacy code under
Prague, Osaka, and Amsterdam (with geth adding Bogota-gated EIP-7851 `0xef0101`
support for a future fork).

Impact remains `custom-chain` (`splits: [reth]`), as EIP-3541 prevents deploying
`0xEF`-prefixed contracts on London+ mainnet and the May 2026 MDBX scan found
zero pre-existing candidates. Upstream remediation in `reth` is straightforward:
replace `Bytecode::new_raw_checked` / `Bytecode::new_raw` with
`Bytecode::from_stored` in `db-common/src/init.rs`, `rpc-eth-types/src/cache/db.rs`,
`storage/rpc-provider/src/lib.rs`, and `snap-sync/src/bytecode/store.rs`.
