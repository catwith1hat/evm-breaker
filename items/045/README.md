---
status: final
impact: custom-chain
last_update: 2026-05-05
builds_on: [44]
eips: [EIP-3541, EIP-3607, EIP-7702]
splits: [reth]
# main_md_summary: tx-level consequence of #44: revm/reth refuse state with malformed `0xef01...` sender bytecode; 5 strict clients reject the tx instead
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 45: Transaction validation — sender bytecode of the form `0xef01...` (malformed designator)

## Summary

Item #45 is the transaction-level consequence of item #44: when a sender
account holds bytecode whose first two bytes are `0xef 0x01` but the rest
does not match the canonical 23-byte `0xef0100 || 20-byte address`
designator (wrong version byte, wrong length, etc.), what does each client
do at the EIP-3607 sender-bytecode-allowance check? Five clients (geth,
besu, erigon, ethrex, nethermind) classify the code as *not* a delegation
designator and therefore reject the transaction with
`ErrSenderNoEOA`/`TX_SENDER_NOT_AUTHORIZED`/`SenderNotEOA`/`SenderHasDeployedCode`.
reth refuses to *load* such state at all — `Bytecode::new_raw_checked`
returns a decode error during genesis import, and `Bytecode::new_raw`
panics on any later code-deserialization. Observable end states differ
("tx rejected, prestate intact" on five clients vs "state-load fails /
panic" on reth), but the divergence is reachable only on **custom genesis
or pre-injected state** since EIP-3541 (active since London) blocks the
deployment of any new `0xEF`-prefixed runtime; an MDBX scan of 2.3 M
mainnet bytecodes (item #44) found zero candidates. Osaka adds no EIP that
changes either the sender-allowance predicate or the bytecode decoder.

## Question

For a sender account whose runtime bytecode is malformed `0xef01...`
(specifically: `0xef0100` prefix but length ≠ 23, OR `0xef01XX` where
`XX != 0x00`, OR length 23 but third byte ≠ `0x00`):

  1. Does each client load the prestate cleanly?
  2. If the prestate loads, does the EIP-3607 sender check accept or
     reject a transaction sent from this account?
  3. Are the rejection reason / post-state observable from outside?

A divergence in (1), (2), or (3) is consensus-relevant if reachable on a
canonical chain.

## Hypotheses

- **H1.** geth, besu, erigon, ethrex, nethermind all use the strict
  delegation predicate `len(code) == 23 && prefix == 0xef0100`; malformed
  `0xef01...` is ordinary contract code and the EIP-3607 sender check
  rejects the tx.
- **H2.** reth's state-load path uses `Bytecode::new_raw_checked` which
  short-circuits on the 2-byte `0xef01` prefix and rejects the genesis
  import on malformed payloads (a hard error before the tx-validation
  layer even runs). Runtime state-deserialization paths use
  `Bytecode::new_raw` which `expect`s success and panics.
- **H3.** Mainnet (post-EIP-3541) has no malformed `0xef01...` runtime
  bytecode (item #44 mainnet scan).
- **H4.** A custom-chain genesis or arbitrary state injection (CTF
  fixtures, `debug_setStateOverride`, EELS state-tests) can exhibit the
  divergence between reth and the other five.
- **H5.** Osaka does not modify the sender-allowance predicate or the
  bytecode decoder.

## Findings

### geth

`core/state_transition.go:353–358`:

```go
// core/state_transition.go:353–358
// Make sure the sender is an EOA
code := st.state.GetCode(msg.From)
_, delegated := types.ParseDelegation(code)
if len(code) > 0 && !delegated {
    return fmt.Errorf("%w: address %v, len(code): %d", ErrSenderNoEOA, msg.From.Hex(), len(code))
}
```

`ParseDelegation` (`core/types/tx_setcode.go:37–41`):

```go
// core/types/tx_setcode.go:37–41
func ParseDelegation(b []byte) (common.Address, bool) {
    if len(b) != 23 || !bytes.HasPrefix(b, DelegationPrefix) {
        return common.Address{}, false
    }
    return common.BytesToAddress(b[len(DelegationPrefix):]), true
}
```

For sender code `= 0xef0102 || 20-byte addr` (length 23, version != 0):
`ParseDelegation` returns `(zero, false)` because `bytes.HasPrefix(b, [0xef,0x01,0x00])`
is false (`b[2] != 0x00`). `len(code) > 0 && !delegated` triggers
`ErrSenderNoEOA`. H1 ✓.

### besu

`ethereum/core/src/main/java/org/hyperledger/besu/ethereum/mainnet/MainnetTransactionValidator.java:327–341`:

```java
// MainnetTransactionValidator.java:327–341
if (!validationParams.isAllowContractAddressAsSender()
    && !canSendTransaction(sender, codeHash)) {
  return ValidationResult.invalid(
      TransactionInvalidReason.TX_SENDER_NOT_AUTHORIZED,
      String.format(
          "Sender %s has deployed code and so is not authorized to send transactions",
          transaction.getSender()));
}
...
private static boolean canSendTransaction(final Account sender, final Hash codeHash) {
  return codeHash.equals(Hash.EMPTY) || hasCodeDelegation(sender.getCode());
}
```

`hasCodeDelegation` is the strict 23-byte / `0xef0100`-prefix predicate
from item #44. H1 ✓.

### erigon

`execution/protocol/txn_executor.go:295–311`:

```go
// execution/protocol/txn_executor.go:295–311
if !codeHash.IsEmpty() {
    // common.Hash{} means that the sender is not in the state.
    // Historically there were transactions with 0 gas price and non-existing sender,
    // so we have to allow that.

    // eip-7702 allows tx origination from accounts having delegated designation code.
    _, ok, err := st.state.GetDelegatedDesignation(from)
    if err != nil {
        return fmt.Errorf("%w: %w", ErrTxnExecutionFailed, err)
    }
    if !ok {
        return fmt.Errorf("%w: address %v, codehash: %s", ErrSenderNoEOA,
            from, codeHash)
    }
}
```

`GetDelegatedDesignation` runs `types.ParseDelegation` on the sender's
code (`execution/state/intra_block_state.go:819`); same strict predicate
(item #44 finding for erigon). Malformed `0xef01...` returns
`(NilAddress, false)` → `ErrSenderNoEOA`. H1 ✓.

### revm

revm has no per-transaction "sender bytecode" validation in the precompile
sense — instead the asymmetry surfaces at the bytecode-decoder layer (item
#44): `Bytecode::new_raw_checked`
(`revm/crates/bytecode/src/bytecode/mod.rs:172–205`) shortcuts on the 2-byte
`0xef01` prefix and returns `Eip7702DecodeError::{InvalidLength, InvalidMagic,
UnsupportedVersion}` for malformed payloads. The unchecked sibling
`Bytecode::new_raw` (`mod.rs:147–155`) is `Self::new_raw_checked(bytecode).
expect("Expect correct bytecode")` — i.e. it panics on any malformed
`0xef01...` payload. revm in isolation has no consensus role here; the
divergence becomes user-visible only via reth's wiring.

reth call sites that drive the divergence:

```rust
// reth/crates/storage/db-common/src/init.rs:326–342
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

`Bytecode::new_raw_checked` (`revm/crates/bytecode/src/bytecode/mod.rs:172–205`,
quoted in item #44 findings) shortcuts on the 2-byte `0xef01` prefix and
returns `Eip7702DecodeError::{InvalidLength, InvalidMagic, UnsupportedVersion}`
for malformed payloads. Genesis import therefore fails before the tx layer
runs. The runtime/state-provider sibling `Bytecode::new_raw`
panics: `Self::new_raw_checked(bytecode).expect("Expect correct bytecode")`.
Reth's EF blockchain-test runner uses the same `insert_genesis_state` →
`Bytecode::new_raw_checked` path, so EF tests with a prestate of malformed
`0xef01...` fail to load on reth. H2 ✓.

### ethrex

`crates/vm/levm/src/hooks/default_hook.rs:562–567`:

```rust
// crates/vm/levm/src/hooks/default_hook.rs:562–567
pub fn validate_sender(sender_address: Address, code: &Bytes) -> Result<(), VMError> {
    if !code.is_empty() && !code_has_delegation(code)? {
        return Err(TxValidationError::SenderNotEOA(sender_address).into());
    }
    Ok(())
}
```

`code_has_delegation` (`crates/vm/levm/src/utils.rs:180–186`, quoted in
item #44) is the strict 23-byte / `0xef0100`-prefix predicate. Malformed
`0xef01...` → `Err(SenderNotEOA)`. H1 ✓.

### nethermind

`src/Nethermind/Nethermind.Evm/TransactionProcessing/TransactionProcessor.cs:548–559`:

```csharp
// TransactionProcessor.cs:548–559
protected virtual TransactionResult ValidateSender(Transaction tx, BlockHeader header, IReleaseSpec spec, ITxTracer tracer, ExecutionOptions opts)
{
    bool validate = !opts.HasFlag(ExecutionOptions.SkipValidation);

    if (validate && WorldState.IsInvalidContractSender(spec, tx.SenderAddress!))
    {
        TraceLogInvalidTx(tx, "SENDER_IS_CONTRACT");
        return TransactionResult.SenderHasDeployedCode;
    }

    return TransactionResult.Ok;
}
```

`IsInvalidContractSender`
(`src/Nethermind/Nethermind.Evm/State/IReadOnlyStateProviderExtensions.cs:21–29`):

```csharp
// IReadOnlyStateProviderExtensions.cs:21–29
public static bool IsInvalidContractSender(
    this IReadOnlyStateProvider stateProvider,
    IReleaseSpec spec,
    Address sender,
    Func<Address, bool>? isDelegatedCode = null) =>
    spec.IsEip3607Enabled
    && stateProvider.HasCode(sender)
    && (!spec.IsEip7702Enabled
        || (!isDelegatedCode?.Invoke(sender) ?? !Eip7702Constants.IsDelegatedCode(stateProvider.GetCode(sender))));
```

`Eip7702Constants.IsDelegatedCode` is the strict `len == 23 && prefix ==
0xef0100` predicate (item #44). Malformed `0xef01...` →
`SenderHasDeployedCode`. H1 ✓.

## Cross-reference table

| Client | Sender-allowance predicate | Behaviour at state load (malformed `0xef01...`) | Behaviour on tx from sender |
|---|---|---|---|
| geth | strict `ParseDelegation` (len==23 + 3-byte prefix) | accepts state | rejects tx with `ErrSenderNoEOA` |
| besu | strict `hasCodeDelegation` | accepts state | rejects tx with `TX_SENDER_NOT_AUTHORIZED` |
| erigon | strict `ParseDelegation` via `GetDelegatedDesignation` | accepts state | rejects tx with `ErrSenderNoEOA` |
| revm | n/a (no per-tx sender check) | n/a (library) | n/a |
| reth | reuses revm's `Bytecode::new_raw_checked` | **state load fails** in `init_genesis` and EF runner; runtime path **panics** in `Bytecode::new_raw` | unreachable |
| ethrex | strict `code_has_delegation` | accepts state | rejects tx with `SenderNotEOA` |
| nethermind | strict `Eip7702Constants.IsDelegatedCode` | accepts state | rejects tx with `SenderHasDeployedCode` |

H3 ✓ (mainnet scan in item #44 returned zero malformed `0xef01...`
candidates). H4 ✓ (any custom-genesis or state-injection harness can
exhibit the divergence). H5 ✓ (Osaka does not modify EIP-3607 / EIP-7702 /
Bytecode decoder).

## Empirical tests

Reproducer: `items/015/verify_fork/src/bin/eip7702_prefix.rs` —
`cargo run --release --bin eip7702_prefix` exercises five malformed
variants against `Bytecode::new_raw_checked` and `Bytecode::new_raw` on
the pinned `revm-bytecode = "9.0.0"`. Each malformed variant produces:

  * `new_raw_checked` → `Err(Eip7702DecodeError::{InvalidLength,
    UnsupportedVersion})`.
  * `new_raw` → panic `Expect correct bytecode: ...`.

Differential vector against the five strict clients: construct a
state-test fixture with `pre[0xCAFE].code = "ef0102" || 20-bytes` (length
23, version byte `0x02`), `pre[0xCAFE].nonce = 0`, sufficient balance,
and a single tx from `0xCAFE`. Expected:

  * geth/besu/erigon/ethrex/nethermind: prestate accepted; tx rejected with
    sender-has-code error; post-state == prestate.
  * reth: `init_genesis` fails with `Failed to decode genesis bytecode.`
    or the test harness panics in `Bytecode::new_raw`.

## Mainnet reachability section omitted

`impact: custom-chain` — the divergence requires malformed `0xef01...`
runtime in state, which is unreachable on canonical mainnet under the
EIP-3541 deployment ban and was empirically zero in a 2.3 M-bytecode scan.

## Conclusion

Confirmed cross-client divergence between the five strict-predicate clients
(geth, besu, erigon, ethrex, nethermind) and reth/revm. The five strict
clients accept the state and reject the tx through their EIP-3607
sender-allowance path; reth/revm reject the state at load time and panic
in the unchecked `Bytecode::new_raw` path. The asymmetry exists *only* on
custom-chain or pre-injected state (CTF, EELS state-test, private-net
genesis) and cannot be triggered by any post-London canonical-mainnet
transaction. Osaka does not modify the predicates involved. Preserved in
the differential seed set for any custom-chain or genesis-injection
harness; no live-mainnet action.
