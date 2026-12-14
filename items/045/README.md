---
status: source-code-reviewed
impact: custom-chain
last_update: 2026-12-14
builds_on: [44]
eips: [EIP-3541, EIP-3607, EIP-7702]
splits: [reth]
# main_md_summary: tx-level consequence of #44: evm2 retains revm's strict 0xef01 rejection in Bytecode::new_raw_checked and reth still wires it into genesis/init-state/RPC-override/rpc-provider (never calling from_stored), failing state load or panicking before EIP-3607 sender checks while 5 clients reject the tx
go_ethereum_version: v1.17.11-40-gd8087aba2
ethrex_version: v33.0.0-149-g7d85e3fe8
besu_version: main-rel-v26.12.0-1-g2e4ba6ee8a
reth_version: v2.12.1-116-g633973fb04
evm2_version: v1.0.0
erigon_version: v3.8.3-1605-gdc2e58c41e
nethermind_version: 2.4.0-preview-g73e998f1ba
---

# 45: Transaction validation — sender bytecode of the form `0xef01...` (malformed designator)

## Summary

**2026-12-14 re-verification (2026-12-13 pins): divergence STILL ACTIVE (`splits: [reth]`, `impact: custom-chain`).**

Item #45 is the transaction-level consequence of item #44: when a sender
account holds bytecode whose first two bytes are `0xef 0x01` but the rest
does not match the canonical 23-byte `0xef0100 || 20-byte address` EIP-7702
delegation designator (wrong version byte, wrong length, or truncated prefix),
what does each client do at state load and at the EIP-3607 sender-bytecode
check?

Five clients (geth, besu, erigon, ethrex, nethermind) accept the prestate,
classify malformed `0xef01...` code as *not* an EIP-7702 delegation designator
under Prague, Osaka, and Amsterdam, and reject any transaction from that sender
at the EIP-3607 check (`ErrSenderNoEOA` / `TX_SENDER_NOT_AUTHORIZED` /
`SenderNotEOA` / `SenderHasDeployedCode`).

In May 2026, `revm`'s `Bytecode::new_raw_checked` rejected malformed `0xef01...`
at decode time and `Bytecode::new_raw` panicked, so `reth` failed genesis
import or panicked before EIP-3607 validation could run. On the **2026-12-13**
pins (`reth` v2.12.1-116-g633973fb04 having replaced `bluealloy/revm` with
`alloy-rs/evm2` v1.0.0):

1. `vendor/evm2`'s transaction validator `validate_sender_and_bump_nonce`
   (invoked by `Evm::validate_tx` and all tx-type handlers) checks
   `!code.is_empty() && !(has_eip7702 && code.is_eip7702())` and returns
   `Err(HandlerError::RejectCallerWithCode)`. When state is loaded via `evm2`'s
   new tolerant constructor `Bytecode::from_stored`, malformed `0xef01...` is
   classified as `BytecodeKind::Legacy` (`is_eip7702() == false`), matching the
   other five clients.
2. However, `evm2::Bytecode::new_raw_checked` and `Bytecode::new_raw` retain
   `revm`'s strict 2-byte `0xef01` prefix rejection, and **`vendor/reth` does
   not call `Bytecode::from_stored` anywhere in `crates/` or `testing/`**.
   Instead, `reth` still wires `Bytecode::new_raw_checked` into `init_genesis`,
   `init-state` dumps, EF test genesis setup, and RPC `stateOverride`, and
   wires panicking `Bytecode::new_raw` into `RpcBlockchainStateProvider`.

Observable end states therefore still differ ("state loads cleanly, tx
rejected by EIP-3607, prestate intact" on five clients vs. "state load fails /
process panics before tx validation" on `reth`). The divergence remains
`impact: custom-chain` because EIP-3541 (`vendor/EIPs/EIPS/eip-3541.md`, active
since London) blocks deploying any new `0xEF`-prefixed runtime bytecode on
mainnet, and the May 2026 MDBX scan of 2,301,834 mainnet bytecodes (item #44)
found zero malformed `0xef01...` contracts. Neither Osaka nor Amsterdam modifies
the EIP-3607 sender-allowance predicate or `reth`'s bytecode loading paths.

## Question

For a sender account whose runtime bytecode is malformed `0xef01...`
(specifically: `0xef0100` prefix with length != 23, OR `0xef01XX` where
`XX != 0x00`, OR length 23 with third byte != `0x00`):

1. Does each client load the prestate cleanly (genesis, state dump, RPC
   override, RPC state provider)?
2. If the prestate loads, does the EIP-3607 sender check (during execution and
   txpool admission) accept or reject a transaction sent from this account under
   Prague / Osaka / Amsterdam?
3. Are the rejection / failure modes observable from outside?

Per canonical specs:
- `vendor/EIPs/EIPS/eip-3607.md` (Specification): *"Any transaction where
  `tx.sender` has a `CODEHASH != EMPTYCODEHASH` MUST be rejected as invalid"*
  and *"MUST be rejected by the client and not be included in a block."*
- `vendor/EIPs/EIPS/eip-7702.md` (Transaction origination): *"Modify the
  restriction put in place by EIP-3607 to allow EOAs whose code is a valid
  delegation indicator, i.e. `0xef0100 || address`, to originate transactions.
  Accounts with any other code values may not originate transactions."*
- `vendor/EIPs/EIPS/eip-3541.md` (Abstract): *"Code already existing in the
  account trie starting with `0xEF` byte is not affected semantically by this
  change."*

## Hypotheses

- **H1.** Under Prague, Osaka, and Amsterdam, geth, besu, erigon, ethrex, and
  nethermind load arbitrary raw sender bytecode cleanly and apply the strict
  delegation predicate `len(code) == 23 && prefix == 0xef0100` at the EIP-3607
  sender check, rejecting transactions from malformed `0xef01...` senders.
- **H2.** `evm2` v1.0.0's `validate_sender_and_bump_nonce` implements the same
  strict `code.is_eip7702()` check when given `Bytecode::from_stored`, but
  `Bytecode::new_raw_checked` / `Bytecode::new_raw` still short-circuit on the
  2-byte `0xef01` prefix and error or panic on malformed payloads.
- **H3.** `reth` (post-`evm2` migration) never calls `Bytecode::from_stored`
  and still wires `Bytecode::new_raw_checked` / `Bytecode::new_raw` into
  genesis import, `init-state` dump import, EF test loaders, RPC
  `stateOverride`, and `RpcBlockchainStateProvider`, failing prestate loading or
  panicking before `evm2`'s `validate_sender_and_bump_nonce` or `reth`'s
  txpool `validate_sender_bytecode` can run.
- **H4.** Canonical mainnet (post-EIP-3541) has no malformed `0xef01...` runtime
  bytecode (item #44 mainnet MDBX scan).
- **H5.** A custom-chain genesis, `init-state` dump, RPC `stateOverride`, or
  RPC-backed state provider with malformed `0xef01...` sender bytecode exhibits
  the 1-vs-5 divergence between `reth` and the other five clients.
- **H6.** Neither Osaka nor Amsterdam modifies the EIP-3607 / EIP-7702 sender
  allowance predicate for malformed `0xef01...` bytecode.

## Findings

### geth

`vendor/go-ethereum/core/state_transition.go:599-608`:

```go
// vendor/go-ethereum/core/state_transition.go:599-608
	if !msg.skipEOACheck {
		// Make sure the sender is an EOA
		code := st.state.GetCode(msg.From)

		// EIP-7702 exempts the delegation designator from EIP-3607, from Prague on.
		// An EIP-7851 delegation is not exempt, since its ECDSA key is disabled.
		if len(code) > 0 && !(types.IsEIP7702Delegation(code) && rules.IsPrague) {
			return fmt.Errorf("%w: address %v, len(code): %d", ErrSenderNoEOA, msg.From.Hex(), len(code))
		}
	}
```

`IsEIP7702Delegation` (`vendor/go-ethereum/core/types/tx_setcode.go:34-63`):

```go
// vendor/go-ethereum/core/types/tx_setcode.go:34-63
const DelegationPrefixLength = int(3)

var EIP7702DelegationPrefix = []byte{0xef, 0x01, 0x00}
var EIP7851DelegationPrefix = []byte{0xef, 0x01, 0x01}
...
func IsEIP7702Delegation(b []byte) bool {
	return len(b) == 23 && bytes.HasPrefix(b, EIP7702DelegationPrefix)
}
```

- **State loading**: `vendor/go-ethereum/core/genesis.go:157,197`
  (`statedb.SetCode`) and `vendor/go-ethereum/internal/ethapi/override/override.go:99-101`
  (`statedb.SetCode`) store arbitrary raw bytes with no prefix validation.
- **Tx execution & txpool**: `state_transition.go:605` and txpool validation
  (`vendor/go-ethereum/core/txpool/validation.go:226-229,275-277`, `IsEOA`) both
  call `types.IsEIP7702Delegation(code)`. Note that even with future Bogota
  EIP-7851 (`0xef0101`) support in `ParseDelegationForFork`, `IsEIP7702Delegation`
  strictly checks `len(b) == 23 && bytes.HasPrefix(b, [0xef, 0x01, 0x00])`. For
  any malformed `0xef01...` sender code (including `0xef0101 || 20B` or
  `0xef0102 || 20B` or wrong length), `IsEIP7702Delegation` returns `false` and
  geth rejects the tx with `ErrSenderNoEOA`. H1 ✓.

### besu

`vendor/besu/ethereum/core/src/main/java/org/hyperledger/besu/ethereum/mainnet/MainnetTransactionValidator.java:363-381`:

```java
// MainnetTransactionValidator.java:363-381
    if (!validationParams.isAllowContractAddressAsSender()
        && !canSendTransaction(sender, codeHash)) {
      return ValidationResult.invalid(
          TransactionInvalidReason.TX_SENDER_NOT_AUTHORIZED,
          String.format(
              "Sender %s has deployed code and so is not authorized to send transactions",
              transaction.getSender()));
    }
...
  private boolean canSendTransaction(final Account sender, final Hash codeHash) {
    // EIP-3607 rejects senders with code. EIP-7702 exempts a delegation designator only from
    // Prague, when DELEGATE_CODE transactions are accepted.
    return codeHash.equals(Hash.EMPTY)
        || (acceptedTransactionTypes.contains(TransactionType.DELEGATE_CODE)
            && hasCodeDelegation(sender.getCode()));
  }
```

`hasCodeDelegation`
(`vendor/besu/evm/src/main/java/org/hyperledger/besu/evm/worldstate/CodeDelegationHelper.java:40-60`):

```java
// CodeDelegationHelper.java:40-60
  public static final Bytes CODE_DELEGATION_PREFIX = Bytes.fromHexString("ef0100");
  public static final int DELEGATED_CODE_SIZE = CODE_DELEGATION_PREFIX.size() + Address.SIZE;

  public static boolean hasCodeDelegation(final Bytes code) {
    return code != null
        && code.size() == DELEGATED_CODE_SIZE
        && code.slice(0, CODE_DELEGATION_PREFIX.size()).equals(CODE_DELEGATION_PREFIX);
  }
```

- **State loading**: `vendor/besu/ethereum/core/src/main/java/org/hyperledger/besu/ethereum/chain/GenesisState.java:182`
  (`account.setCode(genesisAccount.code())`) and
  `vendor/besu/ethereum/core/src/main/java/org/hyperledger/besu/ethereum/transaction/TransactionSimulator.java:605`
  (`account.setCode(Bytes.fromHexString(code))`) accept arbitrary raw bytes.
- **Tx validation**: `hasCodeDelegation` enforces strict `size == 23` and
  `prefix == 0xef0100`, so malformed `0xef01...` sender code fails
  `canSendTransaction` with `TX_SENDER_NOT_AUTHORIZED`. H1 ✓.

### erigon

`vendor/erigon/execution/protocol/txn_executor.go:288-313`:

```go
// vendor/erigon/execution/protocol/txn_executor.go:288-313
	if st.msg.CheckTransaction() {
		// Make sure the sender is an EOA (EIP-3607)
		codeHash, err := st.state.GetCodeHash(from)
		if err != nil {
			return upfrontTxnFees{}, fmt.Errorf("%w: %w", ErrTxnExecutionFailed, err)
		}
		if !codeHash.IsEmpty() {
			// common.Hash{} means that the sender is not in the state.
			// Historically there were transactions with 0 gas price and non-existing sender,
			// so we have to allow that.

			// eip-7702 allows tx origination from accounts having delegated designation code,
			// starting at Prague.
			ok := false
			if rules.IsPrague {
				_, ok, err = st.state.GetDelegatedDesignation(from)
				if err != nil {
					return upfrontTxnFees{}, fmt.Errorf("%w: %w", ErrTxnExecutionFailed, err)
				}
			}
			if !ok {
				return upfrontTxnFees{}, fmt.Errorf("%w: address %v, codehash: %s", ErrSenderNoEOA,
					from, codeHash)
			}
		}
	}
```

`GetDelegatedDesignation`
(`vendor/erigon/execution/state/transaction_state.go:966-979`) calls
`types.ParseDelegation(code.Bytes)`
(`vendor/erigon/execution/types/set_code_tx.go:448-455`), which checks
`len(code) == 23 && bytes.HasPrefix(code, params.DelegatedDesignationPrefix)`
(`{0xef, 0x01, 0x00}`, `execution/protocol/params/protocol.go:268`).

- **State loading**: `vendor/erigon/execution/state/genesiswrite/genesis_write.go:494`
  (`statedb.SetCode(address, account.Code, tracing.CodeChangeGenesis)`) and
  `vendor/erigon/rpc/ethapi/state_overrides.go:45-46` (`ts.SetCode(...)`)
  accept arbitrary raw bytes.
- **Tx validation**: during protocol execution (`txn_executor.go:303-311`),
  malformed `0xef01...` returns `(accounts.ZeroAddress, false, nil)` from
  `GetDelegatedDesignation`, causing `ErrSenderNoEOA`. (Note: in erigon's
  txpool at `vendor/erigon/txnprovider/txpool/pool.go:1496-1503,3002-3016`,
  `senderCodeBlocksECDSATxns` currently gates the pool check on `!p.isBogota()`,
  but protocol execution still enforces EIP-3607 unconditionally via
  `txn_executor.go:288-313`.) H1 ✓.

### evm2

`vendor/reth/Cargo.toml:452` pins `evm2 = { version = "1.0.0", default-features = false }`
(replacing `revm`), and `vendor/reth/Cargo.toml:415` uses
`reth-primitives-traits = "0.9.0"`, whose `Bytecode` wraps
`evm2::bytecode::Bytecode`.

**1. `evm2` EIP-3607 sender validation & bytecode decoding**:

`vendor/evm2/crates/evm2/src/ethereum/mod.rs:432-450` (invoked by every
transaction-type handler — `legacy.rs`, `eip2930.rs`, `eip1559.rs`, `eip4844.rs`,
`eip7702.rs` — and directly via `Evm::validate_tx` at
`vendor/evm2/crates/evm2/src/evm/mod.rs:1460-1467`):

```rust
// vendor/evm2/crates/evm2/src/ethereum/mod.rs:444-450
    let mut sender = host.state.account(&caller)?;
    if has_eip3607 && !sender.is_empty_code_hash() {
        let code = sender.load_code()?;
        if !code.is_empty() && !(has_eip7702 && code.is_eip7702()) {
            return Err(HandlerError::RejectCallerWithCode);
        }
    }
```

`sender.load_code()` (`vendor/evm2/crates/evm2/src/evm/state/account.rs:480-494`)
fetches `Bytecode` via `self.inner.database.get_code_by_hash(&code_hash)?`, and
`code.is_eip7702()` (`vendor/evm2/crates/evm2/src/bytecode/mod.rs:321-323`) checks
`self.kind() == BytecodeKind::Eip7702`.

Meanwhile, `vendor/evm2/crates/evm2/src/bytecode/mod.rs:192-250` exposes both
strict and tolerant constructors:

```rust
// vendor/evm2/crates/evm2/src/bytecode/mod.rs:192-227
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

#[inline]
pub fn from_stored(bytes: Bytes) -> Self {
    if Self::check_eip7702(&bytes).is_ok() {
        Self::from_valid_eip7702(bytes)
    } else {
        Self::new_legacy(bytes)
    }
}
```

- When state is loaded via `Bytecode::from_stored` (as in `evm2`'s EEST loader
  `vendor/evm2/crates/eest/src/state.rs:9`, CLI runner
  `vendor/evm2/crates/cli/src/run.rs:681`, and serde deserializer
  `vendor/evm2/crates/evm2/src/bytecode/serde_impl.rs:47,66`), malformed
  `0xef01...` becomes `BytecodeKind::Legacy`, `code.is_eip7702()` returns `false`,
  and `validate_sender_and_bump_nonce` cleanly rejects the tx with
  `Err(HandlerError::RejectCallerWithCode)`.
- However, `Bytecode::new_raw_checked` still short-circuits on the 2-byte
  `0xef01` magic (`EIP7702_MAGIC_BYTES = &[0xEF, 0x01]`,
  `constants.rs:41-44`), returning `Err(BytecodeDecodeError::Eip7702(InvalidLength | UnsupportedVersion))`,
  and `Bytecode::new_raw` still panics. H2 ✓.

**2. `reth` caller & state-provider wiring (`vendor/reth`)**:

`vendor/reth` has **zero** calls to `Bytecode::from_stored` across `crates/` and
`testing/`. Instead, `reth` drives the divergence before `evm2`'s
`validate_sender_and_bump_nonce` or `reth`'s txpool `validate_sender_bytecode`
(`vendor/reth/crates/transaction-pool/src/validate/eth.rs:730-764`, which checks
`bytecode.is_some_and(|b| b.is_eip7702())` and returns
`InvalidTransactionError::SignerAccountHasBytecode`) can execute:

- **Genesis initialization** (`vendor/reth/crates/storage/db-common/src/init.rs:392-407`,
  `insert_state` ← `insert_genesis_state` at line 368 ← `init_genesis` at
  line 317; also invoked by EF test runners at
  `vendor/reth/testing/ef-tests/src/cases/blockchain_test.rs:271` and
  `engine_test.rs:385`): calls `Bytecode::new_raw_checked(code.clone())` and
  aborts with `"Failed to decode genesis bytecode."` / `DatabaseError::Other`.
- **State dump import (`init-state`, v1 & v2)** (`init.rs:1065-1067,1170-1172`):
  calls `Bytecode::new_raw_checked(code.clone())` and aborts with
  `"Invalid bytecode for {address}: {e}"`.
- **RPC state overrides** (`vendor/reth/crates/rpc/rpc-eth-types/src/cache/db.rs:191-204`,
  `override_bytecode`): calls `Bytecode::new_raw_checked(code)`, returning
  `StateOverrideError::InvalidBytecode(BytecodeDecodeError)`
  (`vendor/reth/crates/rpc/rpc-eth-types/src/error/mod.rs:258`) on `eth_call` /
  `eth_estimateGas` / `eth_simulateV1` overrides instead of reaching tx
  validation (`HandlerError::RejectCallerWithCode => Self::SenderNoEOA` at
  `error/mod.rs:933`).
- **RPC state provider** (`vendor/reth/crates/storage/rpc-provider/src/lib.rs:1062,1117,1155`,
  `RpcBlockchainStateProvider`): calls `Bytecode::new_raw(...)`, **panicking**
  with `"Expect correct bytecode"` whenever `get_account`, `account_code`, or
  `bytecode_by_hash` fetches malformed `0xef01...` sender code (whether called
  by `StateProviderDatabase::get_code_by_hash` at
  `vendor/reth/crates/evm/evm/src/database.rs:70-72` during `sender.load_code()`
  or by txpool `validate_sender_bytecode` at `eth.rs:746`).
- Only `reth`'s snap-sync bytecode store
  (`vendor/reth/crates/snap-sync/src/bytecode/store.rs:87-88`) falls back to
  `Bytecode::new_legacy(code)` when `new_raw_checked` fails. H3 ✓.

### ethrex

`vendor/ethrex/crates/vm/levm/src/hooks/default_hook.rs:142-146,859-864`:

```rust
// vendor/ethrex/crates/vm/levm/src/hooks/default_hook.rs:142-146
        // (9) SENDER_NOT_EOA
        if !vm.env.disable_sender_eoa_check && sender_code_hash != *EMPTY_KECCAK_HASH {
            let code = vm.db.get_code(sender_code_hash)?;
            validate_sender(sender_address, code.code())?;
        }
...
// vendor/ethrex/crates/vm/levm/src/hooks/default_hook.rs:859-864
pub fn validate_sender(sender_address: Address, code: &[u8]) -> Result<(), VMError> {
    if !code.is_empty() && !code_has_delegation(code)? {
        return Err(TxValidationError::SenderNotEOA(sender_address).into());
    }
    Ok(())
}
```

`code_has_delegation` (`vendor/ethrex/crates/vm/levm/src/utils.rs:207-212`)
delegates to `ethrex_common::types::is_eip7702_delegation`
(`vendor/ethrex/crates/common/types/account.rs:863-872`), which strictly checks
`code.len() == 23 && code.starts_with(&[0xef, 0x01, 0x00])`.

- **State loading**: `vendor/ethrex/crates/storage/store.rs:7314`
  (`Code::from_bytecode(account.code, &NativeCrypto)`) and
  `vendor/ethrex/crates/blockchain/vm.rs:492-496`
  (`synthetic_code` → `Code::from_bytecode_unchecked`) accept arbitrary raw bytes.
- **Tx validation**: malformed `0xef01...` sender code triggers
  `TxValidationError::SenderNotEOA(sender_address)`. H1 ✓.

### nethermind

`vendor/nethermind/src/Nethermind/Nethermind.Evm/TransactionProcessing/TransactionProcessor.cs:1253-1266`:

```csharp
// TransactionProcessor.cs:1253-1266
        protected virtual TransactionResult ValidateSender(Transaction tx, BlockHeader header, IReleaseSpec spec, ITxTracer tracer, ExecutionOptions opts)
        {
            bool validate = !opts.HasFlag(ExecutionOptions.SkipValidation);

            if (validate
                && !SkipSenderChecks
                && WorldState.IsInvalidContractSender(spec, tx.SenderAddress!, _codeInfoRepository))
            {
                TraceLogInvalidTx(tx, "SENDER_IS_CONTRACT");
                return TransactionResult.SenderHasDeployedCode;
            }

            return TransactionResult.Ok;
        }
```

`IsInvalidContractSender`
(`vendor/nethermind/src/Nethermind/Nethermind.Evm/State/IReadOnlyStateProviderExtensions.cs:62-68`)
calls `codeInfoRepository.TryGetDelegation(sender, spec, out _)` →
`ICodeInfoRepository.TryGetDelegatedAddress` → `Eip7702Constants.IsDelegatedCode`
(`vendor/nethermind/src/Nethermind/Nethermind.Core/Eip7702Constants.cs:12,20,25-27`),
which enforces `code.Length == 23 && prefix == 0xef0100`.
`Nethermind.TxPool/Filters/DeployedCodeFilter.cs:24-28` and
`TxFilteringState.cs:104-105` likewise check `worldState.IsDelegatedCode(...)`
and return `AcceptTxResult.SenderIsContract` (for non-frame transactions).

- **State loading**: `vendor/nethermind/src/Nethermind/Nethermind.Blockchain/GenesisBuilder.cs:67`
  (`stateProvider.InsertCode(...)`) and
  `vendor/nethermind/src/Nethermind/Nethermind.Evm/StateOverridesExtensions.cs:138`
  (`stateProvider.InsertCode(...)`) store arbitrary raw bytes.
- **Tx validation**: malformed `0xef01...` sender code returns
  `TransactionResult.SenderHasDeployedCode`. H1 ✓.

---

**Summary of H4–H6**:
- **H4 ✓**: EIP-3541 (`vendor/EIPs/EIPS/eip-3541.md`) prohibits deploying any
  new `0xEF`-prefixed contract on London+ chains, and the May 2026 MDBX scan of
  2,301,834 mainnet bytecodes (`items/044/scan_mdbx`) found zero malformed
  `0xef01...` contracts.
- **H5 ✓**: Triggerable on custom genesis, `reth init-state` dumps, EF
  state/blockchain tests, RPC `stateOverride`, and `RpcBlockchainStateProvider`.
- **H6 ✓**: Neither Osaka nor Amsterdam alters the EIP-3607 sender-allowance
  predicate (`len == 23 && prefix == 0xef0100`).

## Cross-reference table

| Client | Sender-allowance predicate (Prague / Osaka / Amsterdam) | Behaviour at state load (malformed `0xef01...`) | Behaviour on tx from sender |
|---|---|---|---|
| geth | Strict `IsEIP7702Delegation` (`len==23 && prefix==0xef0100`) | Accepts state (`genesis.go:157,197`, `override.go:100`) | Rejects tx with `ErrSenderNoEOA` |
| besu | Strict `hasCodeDelegation` (`len==23 && prefix==0xef0100`) | Accepts state (`GenesisState.java:182`, `TransactionSimulator.java:605`) | Rejects tx with `TX_SENDER_NOT_AUTHORIZED` |
| erigon | Strict `ParseDelegation` via `GetDelegatedDesignation` | Accepts state (`genesis_write.go:494`, `state_overrides.go:46`) | Rejects tx with `ErrSenderNoEOA` |
| evm2 (library) | Strict `code.is_eip7702()` in `validate_sender_and_bump_nonce` (`ethereum/mod.rs:447`) | `from_stored` accepts as `Legacy`; **`new_raw_checked` errors / `new_raw` panics** | Rejects tx with `HandlerError::RejectCallerWithCode` if loaded via `from_stored` |
| reth (client) | Delegates to `evm2`; **never calls `Bytecode::from_stored`** | **Fails** `init_genesis` (`init.rs:394`), `init-state` (`init.rs:1066,1171`), RPC `stateOverride` (`cache/db.rs:193,199`); `rpc-provider` **panics** (`lib.rs:1062,1117,1155`) | Unreachable via genesis/override/rpc-provider (fails or panics before EIP-3607 check runs) |
| ethrex | Strict `code_has_delegation` (`is_eip7702_delegation`) | Accepts state (`store.rs:7314`, `vm.rs:492-495`) | Rejects tx with `SenderNotEOA` |
| nethermind | Strict `Eip7702Constants.IsDelegatedCode` | Accepts state (`GenesisBuilder.cs:67`, `StateOverridesExtensions.cs:138`) | Rejects tx with `SenderHasDeployedCode` |

## Empirical tests

**Historical May 2026 empirical evidence (prior `revm` / May pins):**
- **Mainnet MDBX scan (`items/044/scan_mdbx`)**: enumerated 2,301,834 contract
  bytecodes from a mainnet MDBX snapshot and found **zero** accounts with
  `code[0..2] == 0xef01` and `(len != 23 || code[2] != 0x00)`.
- **Historical `revm` probe (`items/015/verify_fork/src/bin/eip7702_prefix.rs`)**:
  exercised five malformed variants against pinned `revm-bytecode = "9.0.0"`,
  confirming `Bytecode::new_raw_checked` returned `Err(Eip7702DecodeError::*)`
  and `Bytecode::new_raw` panicked (`Expect correct bytecode: ...`).

**2026-12-13 pin verification status (`status: source-code-reviewed`):**
- `vendor/evm2/crates/evm2/src/bytecode/mod.rs:533-551` includes `evm2`'s own
  unit test `from_stored_accepts_non_designator_magic_as_legacy`, asserting
  `Bytecode::new_raw_checked(bytes).is_err()` on `[0xEF, 0x01, 0x00, 0x60, 0x01]`,
  22-byte `0xef0100...`, 24-byte `0xef0100...00`, and `[0xEF, 0x01, 0x01]` while
  asserting `Bytecode::from_stored` yields `BytecodeKind::Legacy`.
- Differential 6-client runtime execution on the 2026-12-13 pins has not yet
  been run inside the sandbox, so vectors `F1`–`F3` remain queued for the
  fuzzing verification pipeline.

### F1 — Custom genesis tx from sender with wrong-version 23-byte `0xef0102` code

- **Pre-state**: Custom Prague (or Osaka/Amsterdam) genesis `alloc` containing:
  - Sender `0x71562b71999873db5b286df957af199ec94617f7` (key
    `0xb71c71a67e1177ad4e901695e1b4b9ee17ae16c6668d313eac2f96dbcda3f291`):
    `balance = 1000000000000000000` (1 ETH), `nonce = 0`,
    `code = 0xef01021111111111111111111111111111111111111111` (23 bytes:
    `0xef01` magic, version byte `0x02 != 0x00`, 20-byte address `0x11..11`).
  - Recipient `0x2222222222222222222222222222222222222222`: empty account.
- **Trigger**: Initialize each client with this genesis, then attempt to
  include a type-2 tx signed by `0x7156...17f7` (`nonce = 0`, `to = 0x2222...`,
  `value = 0`, `gasLimit = 21000`, `maxFeePerGas = 1 gwei`, `data = 0x`) in
  block 1 (or submit via `eth_sendRawTransaction`).
- **Per-client expected outcome**:
  - **geth, besu, erigon, ethrex, nethermind**: Genesis import succeeds. Block 1
    (or txpool submission) rejects the transaction at the EIP-3607 sender check
    (`ErrSenderNoEOA` / `TX_SENDER_NOT_AUTHORIZED` / `SenderNotEOA` /
    `SenderHasDeployedCode`); block containing the tx is invalid; prestate
    remains intact.
  - **reth**: Genesis initialization **fails** inside
    `vendor/reth/crates/storage/db-common/src/init.rs:394-403` with
    `DatabaseError::Other("Unsupported Eip7702 version.")`
    (`"Failed to decode genesis bytecode."`) before block 1 or tx validation can
    run.
- **Divergence claim**: Client initialization / block-processing split: 5
  clients initialize the chain and enforce EIP-3607 tx rejection on identical
  genesis state roots; `reth` fails to boot the genesis state.

### F2 — `init-state` dump / genesis with length-mismatched `0xef0100` sender code

- **Pre-state**: Custom Prague (or Osaka/Amsterdam) genesis `alloc` or state
  dump loaded via `reth init-state` containing:
  - Sender `0x71562b71999873db5b286df957af199ec94617f7`: `balance = 1 ETH`,
    `nonce = 0`,
    `code = 0xef0100111111111111111111111111111111111111` (21 bytes: valid
    3-byte `0xef0100` prefix truncated to 21 bytes).
- **Trigger**: Import the genesis/state dump, then submit a type-2 tx signed by
  `0x7156...17f7` (`nonce = 0`, `to = 0x2222...`, `gasLimit = 21000`).
- **Per-client expected outcome**:
  - **geth, besu, erigon, ethrex, nethermind**: State import succeeds; tx is
    rejected under EIP-3607 (`ErrSenderNoEOA` / `TX_SENDER_NOT_AUTHORIZED` /
    `SenderNotEOA` / `SenderHasDeployedCode`); post-state == pre-state.
  - **reth**: State import **fails** with `Eip7702DecodeError::InvalidLength`
    (`"Eip7702 is not 23 bytes long"`) at `init.rs:394` (`init_genesis`) or
    `init.rs:1066,1171` (`init-state`).
- **Divergence claim**: State-import abort on `reth` vs. clean prestate load and
  EIP-3607 tx rejection on the other 5 clients.

### F3 — RPC `eth_call` / `eth_estimateGas` with `stateOverride` on malformed `0xef01...` sender

- **Pre-state**: Any synced Prague/Osaka/Amsterdam node (no custom genesis
  required).
- **Trigger**: JSON-RPC `eth_estimateGas` (or `eth_call` when sender check is
  enabled) with `from = 0x71562b71999873db5b286df957af199ec94617f7`,
  `to = 0x2222222222222222222222222222222222222222`, and `stateOverride`:
  ```json
  {
    "0x71562b71999873db5b286df957af199ec94617f7": {
      "balance": "0xde0b6b3a7640000",
      "code": "0xef01006001"
    }
  }
  ```
- **Per-client expected outcome**:
  - **geth, besu, erigon, ethrex, nethermind**: State override installs
    `0xef01006001` cleanly; any path enforcing EIP-3607 rejects the tx as
    non-EOA sender (`sender not an EOA` / `TX_SENDER_NOT_AUTHORIZED` /
    `SenderHasDeployedCode`), and non-EOA-checked `eth_call` runs against the
    overridden state.
  - **reth**: Rejected *before* transaction validation inside
    `vendor/reth/crates/rpc/rpc-eth-types/src/cache/db.rs:199`
    (`override_bytecode` → `Bytecode::new_raw_checked`) with
    `StateOverrideError::InvalidBytecode(Eip7702DecodeError::InvalidLength)`
    (`"Eip7702 is not 23 bytes long"`). Additionally, if `RpcBlockchainStateProvider`
    (`vendor/reth/crates/storage/rpc-provider/src/lib.rs:1062,1117,1155`) reads
    such sender code from an upstream node during tx validation or txpool
    validation, `Bytecode::new_raw` panics (`"Expect correct bytecode"`).
- **Divergence claim**: RPC state-override rejection (and `RpcBlockchainStateProvider`
  panic) on `reth` vs. clean state override and standard EIP-3607 tx-validation
  handling on the other 5 clients.

## Conclusion

The May 2026 divergence is **not remediated** on the 2026-12-13 pins after
`reth`'s migration from `revm` to `evm2` v1.0.0. While `evm2`'s
`validate_sender_and_bump_nonce` aligns with the other five clients' strict
`len == 23 && prefix == 0xef0100` EIP-3607 exemption when state is loaded via
`evm2::Bytecode::from_stored`, `evm2::Bytecode::new_raw_checked` and
`Bytecode::new_raw` still reject or panic on any malformed `0xef01...` payload,
and `reth` never calls `Bytecode::from_stored`. As a result, `reth` still fails
genesis/state-dump import, rejects RPC `stateOverride`, and panics in
`RpcBlockchainStateProvider` before EIP-3607 sender validation can execute,
whereas geth, besu, erigon, ethrex, and nethermind load the prestate cleanly
and reject transactions from malformed `0xef01...` senders under EIP-3607.

Impact remains `custom-chain` (`splits: [reth]`), since EIP-3541 prevents
deploying new `0xEF`-prefixed runtime bytecode on London+ mainnet and the
May 2026 MDBX scan found zero pre-existing candidates. Replacing
`Bytecode::new_raw_checked` / `Bytecode::new_raw` with `Bytecode::from_stored`
in `reth`'s `db-common/src/init.rs`, `rpc-eth-types/src/cache/db.rs`, and
`storage/rpc-provider/src/lib.rs` (as recommended in item #44) resolves this
tx-level divergence as well.
