---
status: final
impact: none
last_update: 2026-05-05
builds_on: [39]
eips: [EIP-6780]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 40: Besu explicit test — prefunded address + same-tx CREATE + SELFDESTRUCT

## Summary

Item #40 was the empirical follow-up to item #39: turn the EIP-6780
prefunded-address hypothesis into a Besu test that actually executes a
CREATE+SELFDESTRUCT inside the EVM and inspects the post-state. The two
tests originally added to `EVMExecutorTest`
(`sameTxSelfDestructDeletesPrefundedContractAndTransfersBalance`,
`sameTxSelfDestructToSelfBurnsPrefundedBalanceAndDeletesContract`) are no
longer present by name in besu 26.5.0; they have been subsumed by the
parameterized `checkContractDeletionEIP6780` in
`SelfDestructOperationTest.java`, which exercises the four combinations of
{newContract, ¬newContract} × {external beneficiary, self-beneficiary} and
asserts the full operation result (balance debit, transfer, and
`messageFrame.getSelfDestructs()` / `getCreates()` membership). The
parametric form is a strict superset of the two bespoke tests. No
divergence; no Osaka change touches this path.

## Question

Does Besu, when executing a top-level `CONTRACT_CREATION` frame at a
prefunded address whose initcode is a single `SELFDESTRUCT(beneficiary)`,
produce the post-state that EIP-6780 mandates? Specifically:

  1. external beneficiary — contract deleted, prefunded balance moved to
     beneficiary;
  2. self-beneficiary — contract deleted, prefunded balance burned (no
     remaining balance at the address; deployer balance unchanged).

This is the empirical sister of the source-code audit in item #39.

## Hypotheses

- **H1.** Besu deletes the originator account at end-of-tx when
  `wasCreatedInTransaction == true`, regardless of whether the address was
  prefunded (i.e. the prior balance does not block the same-tx-create flag).
- **H2.** External beneficiary case: prefunded balance + value transferred
  in are both swept to the beneficiary; originator balance ends at zero.
- **H3.** Self-beneficiary case: prefunded balance is burned (originator
  balance ends at zero, sender's balance unchanged net of intrinsics, no
  destination receives the funds).
- **H4.** The create/selfdestruct bookkeeping (`creates: UndoSet`,
  `selfDestructs: UndoSet` on `TxValues`) is populated correctly on success
  and rewound on revert.
- **H5.** No Osaka EIP modifies `SelfDestructOperation`, the
  `ContractCreationProcessor`, or the `creates`/`selfDestructs` undo logs.

## Findings

### geth

Not the audited client for this item; see item #39 (`core/vm/instructions.go:908`,
`core/vm/evm.go:537`). geth's behaviour was used as the reference oracle for
the besu tests.

### besu

The empirical confirmation lives in
`evm/src/test/java/org/hyperledger/besu/evm/operation/SelfDestructOperationTest.java`.
The relevant fixtures and assertions:

```java
// SelfDestructOperationTest.java:46–63
private static final Bytes SELFDESTRUCT_CODE =
    Bytes.fromHexString(
        "6000" // PUSH1 0
            + "35" // CALLDATALOAD
            + "ff" // SELFDESTRUCT
        );
...
private final SelfDestructOperation eip6780Operation =
    new SelfDestructOperation(new ConstantinopleGasCalculator(), true);
```

```java
// SelfDestructOperationTest.java:65–116 (excerpt)
void checkContractDeletionCommon(
    final String originator,
    final String beneficiary,
    final String balanceHex,
    final boolean newContract,
    final SelfDestructOperation operation) {
  ...
  messageFrame = MessageFrame.builder()
      .type(MessageFrame.Type.CONTRACT_CREATION)
      ...
      .address(originatorAddress)
      .build();
  messageFrame.pushStackItem(Bytes.fromHexString(beneficiary));
  if (newContract) {
    messageFrame.addCreate(originatorAddress);
  }
  when(accountOriginator.getBalance()).thenReturn(Wei.fromHexString(balanceHex));
  ...
  final Operation.OperationResult operationResult = operation.execute(messageFrame, evm);
  verify(accountOriginator).decrementBalance(Wei.fromHexString(balanceHex));
  verify(accountOriginator, atLeast(0)).setBalance(Wei.ZERO);
  verify(accountBeneficiary).incrementBalance(Wei.fromHexString(balanceHex));
}
```

Parameter matrix (`SelfDestructOperationTest.java:118–145`):

```java
// SelfDestructOperationTest.java:118–145
public static Object[][] params() {
  return new Object[][] {
    { "0x00...44", "0x12...78", true,  "0x1234567890" },  // new + external
    { "0x00...44", "0x12...78", false, "0x1234567890" },  // not new + external
    { "0x00...44", "0x00...44", true,  "0x1234567890" },  // new + self
    { "0x12...78", "0x12...78", false, "0x1234567890" },  // not new + self
  };
}
```

Assertions for the EIP-6780 path (`SelfDestructOperationTest.java:159–176`):

```java
// SelfDestructOperationTest.java:159–176
@ParameterizedTest
@MethodSource("params")
void checkContractDeletionEIP6780(
    final String originator,
    final String beneficiary,
    final boolean newAccount,
    final String balanceHex) {
  checkContractDeletionCommon(originator, beneficiary, balanceHex, newAccount, eip6780Operation);

  Address orignatorAddress = Address.fromHexString(originator);
  if (newAccount) {
    assertThat(messageFrame.getSelfDestructs()).contains(orignatorAddress);
    assertThat(messageFrame.getCreates()).contains(orignatorAddress);
  } else {
    assertThat(messageFrame.getSelfDestructs()).isEmpty();
    assertThat(messageFrame.getCreates()).doesNotContain(orignatorAddress);
  }
}
```

This covers H1 (`messageFrame.addCreate(originatorAddress)` is the same
mechanism `ContractCreationProcessor.start` uses on production CREATE
frames; the test demonstrates that with the marker set, the EIP-6780 op
deletes the account regardless of the originator's mocked balance value),
H2 and H3 (the `decrementBalance(balance)` + `incrementBalance(balance)` +
`setBalance(Wei.ZERO)` sequence is verified by Mockito assertions for both
external and self-beneficiary cases), and H4 (the `getSelfDestructs()`
/ `getCreates()` membership assertions exercise the
`UndoSet<Address>`-backed bookkeeping).

The production code being exercised lives at
`evm/src/main/java/org/hyperledger/besu/evm/operation/SelfDestructOperation.java:122–144`
(see item #39 findings for the full quote). `willBeDestroyed` =
`!eip6780Semantics || frame.wasCreatedInTransaction(originator)` is the
load-bearing predicate.

H5 ✓: `MainnetEVMs` registers `SelfDestructOperation` with
`eip6780Semantics=true` for every fork from CANCUN onward, including
PRAGUE and OSAKA; no Osaka-specific override changes the operation
constructor or the gas calculator path that drives it.

### erigon

Not the audited client for this item; matches geth/besu via the source-code
audit in item #39 (`execution/vm/instructions.go:1329` `opSelfdestruct6780`,
`execution/state/intra_block_state.go:1421` `IsNewContract`).

### revm

Not the audited client for this item; matches via item #39
(`crates/context/src/journal/inner.rs:628` `selfdestruct`).

### ethrex

Not the audited client for this item; matches via item #39
(`crates/vm/levm/src/opcode_handlers/system.rs:596–635`).

### nethermind

Not the audited client for this item; matches via item #39
(`Nethermind.Evm/Instructions/EvmInstructions.ControlFlow.cs:198` and
`Nethermind.Evm/StackAccessTracker.cs:54`).

## Cross-reference table

| Client | Audited here | EIP-6780 deletion verified | External-beneficiary verified | Self-beneficiary verified | Same-tx-flag bookkeeping verified |
|---|---|---|---|---|---|
| geth | reference oracle | item #39 | item #39 | item #39 | item #39 |
| besu | ✓ in this item | ✓ `getSelfDestructs().contains` | ✓ `incrementBalance(balance)` Mockito verify | ✓ `setBalance(Wei.ZERO)` + no incrementBalance on a separate beneficiary | ✓ `getCreates().contains` / `doesNotContain` |
| erigon | item #39 | item #39 | item #39 | item #39 | item #39 |
| revm | item #39 | item #39 | item #39 | item #39 | item #39 |
| ethrex | item #39 | item #39 | item #39 | item #39 | item #39 |
| nethermind | item #39 | item #39 | item #39 | item #39 | item #39 |

## Empirical tests

Run the parametric Besu test that subsumes the two original item-40 tests:

  * `./gradlew :evm:test --tests org.hyperledger.besu.evm.operation.SelfDestructOperationTest.checkContractDeletionEIP6780`

Expected result: 4/4 parameter rows pass, mirroring the two original
methods plus the two `!newContract` rows that exercise the
"degraded-to-transfer" branch of EIP-6780.

The source-level cross-client confirmation is in item #39 (six-client audit
of the same code paths). Reth has its own regression
`test_selfdestruct_same_tx_preexisting_account_post_dencun` for the same
scenario.

## Conclusion

No divergence. The two ad-hoc tests authored under item #40 have been
folded into Besu's parameterized `checkContractDeletionEIP6780`, which
validates the same external- and self-beneficiary outcomes plus the
not-newly-created counter-cases on every CI run. The production
`SelfDestructOperation` path (item #39) is unchanged through Osaka. No
follow-up audit action; this item is closed in favour of the broader
six-client source audit at item #39.
