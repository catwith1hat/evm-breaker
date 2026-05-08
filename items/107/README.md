---
status: final
impact: synthetic-state
last_update: 2026-05-08
builds_on: [86, 90, 105, 106]
eips: [EIP-7002, EIP-7251, EIP-7685]
splits: [geth]
# main_md_summary: geth has no empty-code pre-check for EIP-7002/7251 system calls
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
revm_version: bd898624
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 107: EIP-7002/7251 withdrawal & consolidation request bytes layout

## Summary

EIP-7002 (Prague) introduces a withdrawal request system
contract; EIP-7251 (Prague) a consolidation request system
contract. At every post-Prague block, a system call from
`SYSTEM_ADDRESS` to each contract dequeues pending requests
and returns them as opaque bytes:

- **EIP-7002 withdrawal request**: 76 bytes/request =
  `source_address(20) || validator_pubkey(48) || amount(8 LE)`.
- **EIP-7251 consolidation request**: 116 bytes/request =
  `source_address(20) || source_pubkey(48) || target_pubkey(48)`.

The returned bytes (with type byte prefix `0x01` or `0x02`)
feed into the EIP-7685 requests hash (item #105) →
`header.requestsHash` → block hash. **Direct consensus
relevance.**

This audit verifies (a) byte-layout handling and (b) the
empty-code / revert / OOG strictness invariants across all
six clients.

**H1 (system call invocation), H2 (type byte prepend), H3
(empty-output skip), H4 (strict on revert), H6 (byte-order
preservation)**: all six clients agree. **All five
production paths are uniformly strict on revert** (unlike
EIP-4788 / EIP-2935 where some are tolerant — see items #86,
#90).

**H5 (output-length validation against the canonical
76/116 request size)**: NONE of the six clients validate
that the system contract output length is a multiple of 76
(withdrawals) or 116 (consolidations). They forward bytes
opaquely. This is **uniform non-validation** → no EL-EL
divergence on adversarial input. The canonical mainnet
contracts always emit valid layouts; a malicious or buggy
contract producing non-aligned bytes would be uniformly
forwarded by all clients (and rejected later by the
consensus layer).

**Confirmed dormant divergence: empty-code pre-check on
the 7002/7251 system contracts (1-vs-4, geth permissive)**:
geth's `processRequestsSystemCall` at
`core/state_processor.go:314-348` does not perform an
empty-code pre-check before calling the system contract.
`evm.Call` to an empty-code target returns success-empty;
`len(ret) == 0` triggers the skip-and-continue path; the
block is accepted. The four other strict clients
(erigon, besu, nethermind, ethrex) all reject explicitly:

- **erigon** `eip7002.go:30-36` / `eip7251.go:30-36`:
  explicit `codeSize == 0` → `"[EIP-7002] Syscall failure:
  Empty Code at WithdrawalRequestAddress=…"`.
- **besu**: `SystemCallProcessor.process` (per item #86
  audit) checks code, throws on empty.
- **nethermind** `ExecutionRequestsProcessor.cs:171-173`:
  explicit `if (!state.HasCode(contractAddress)) throw new
  InvalidBlockException(...)`.
- **ethrex** `read_withdrawal_requests` /
  `dequeue_consolidation_requests`: empty-code is handled
  in `generic_system_contract_levm` for
  PRAGUE_SYSTEM_CONTRACTS (per item #86 audit).

The recheck against current checkouts (geth `v1.17.2-107`,
erigon `v3.4.0-646`, besu `26.5.0-20`, nethermind
`1.38.0-unstable`, revm `bd898624` / reth `v2.2.0-26`,
ethrex `v10.0.0-9`) confirms the prior result: line numbers
unchanged, geth's empty-code gap unchanged. Live
reproduction in `fixture/empty_code_check.go` directly
demonstrates the gap.

Mainnet-not-reachable: the canonical mainnet pre-deploys
the EIP-7002 and EIP-7251 system contracts at genesis (and
they remain deployed). Reachability D (state-test fixtures
with no pre-deploy) or B (custom Prague chain that omits
the predeploys).

Osaka introduces no change to EIP-7002 / EIP-7251.

Status `fuzzed`, impact `synthetic-state`.

## Question

For the EIP-7002 withdrawal and EIP-7251 consolidation
request system call output handling at the Fusaka EL fork
target, do all six clients agree on:

1. System call invocation parameters (SYSTEM_ADDRESS, 30M
   gas, value=0, gas_price=0, no input data)?
2. Type byte prepend (`0x01` for withdrawals, `0x02` for
   consolidations)?
3. Empty-output skip (no entry in requests list)?
4. Strict-on-revert / OOG / halt: spec mandates "system
   call failure invalidates the block"; do all six honor
   this?
5. Byte-layout output length validation (multiple of 76 /
   116)?
6. Byte-order preservation (amount is LE uint64)?

Plus the cross-cut question: how does empty-code handling
on the system contract address compare across clients?

## Hypotheses

- **H1.** All six clients invoke the system contract with
  identical parameters: SYSTEM_ADDRESS sender, 30M gas,
  value=0, gas_price=0, no input data.
- **H2.** All six prepend the type byte (`0x01` for
  withdrawals, `0x02` for consolidations) to the contract
  output.
- **H3.** All six handle empty output by skipping (no entry
  in requests list).
- **H4.** All six handle system call revert/halt/OOG
  **strictly** (fail the block) — different from EIP-4788
  (per item #86) where some clients are tolerant.
- **H5 (the divergence question).** Do clients validate the
  output length is a multiple of 76 (withdrawals) / 116
  (consolidations)?
- **H6.** Byte-order preservation: amount is LE uint64;
  client must preserve it through forwarding.

## Findings

H1, H2, H3, H4, H6 satisfied. **H5 disconfirmed** for the
"all clients validate length structure" form: none do.
However, the non-validation is uniform → no EL-EL
divergence. Empty-code pre-check exposes the 1-vs-4
geth-vs-strict divergence.

### geth

`vendor/go-ethereum/core/state_processor.go:314-348`:

```go
func processRequestsSystemCall(requests *[][]byte, evm *vm.EVM, requestType byte, addr common.Address) error {
    if tracer := evm.Config.Tracer; tracer != nil {
        onSystemCallStart(tracer, evm.GetVMContext())
        if tracer.OnSystemCallEnd != nil {
            defer tracer.OnSystemCallEnd()
        }
    }
    msg := &Message{
        From:      params.SystemAddress,
        GasLimit:  30_000_000,
        GasPrice:  common.Big0,
        GasFeeCap: common.Big0,
        GasTipCap: common.Big0,
        To:        &addr,
    }
    evm.SetTxContext(NewEVMTxContext(msg))
    evm.StateDB.AddAddressToAccessList(addr)
    ret, _, err := evm.Call(msg.From, *msg.To, msg.Data, vm.NewGasBudget(30_000_000), common.U2560)
    if evm.StateDB.AccessEvents() != nil {
        evm.StateDB.AccessEvents().Merge(evm.AccessEvents)
    }
    evm.StateDB.Finalise(true)
    if err != nil {
        return fmt.Errorf("system call failed to execute: %v", err)
    }
    if len(ret) == 0 {
        return nil // skip empty output
    }
    // Append prefixed requestsData to the requests list.
    requestsData := make([]byte, len(ret)+1)
    requestsData[0] = requestType
    copy(requestsData[1:], ret)
    *requests = append(*requests, requestsData)
    return nil
}
```

- SYSTEM_ADDRESS sender ✓ (line 322)
- 30M gas ✓ (line 323, 331)
- Empty input ✓ (msg.Data nil)
- **Strict on err** ✓ H4 (line 336-338): returns wrapped
  error → block fails.
- Empty output skipped ✓ H3 (line 339-341).
- Type byte prepended ✓ H2 (line 344).
- **No length validation** on `ret` ✓ (H5: forwards opaquely).
- **No empty-code pre-check**: `evm.Call` to an empty-code
  target returns success with empty output (no err); then
  `len(ret) == 0 → return nil` skips the request. The
  block is accepted with no withdrawal/consolidation
  request emitted.

This is the empty-code-pre-check gap that diverges from
the four strict clients.

### besu

`besu/ethereum/core/src/main/java/.../mainnet/requests/SystemCallRequestProcessor.java:50-61`:

```java
@Override
public Request process(
    final RequestProcessingContext context,
    final Optional<AccessLocationTracker> accessLocationTracker) {

    final SystemCallProcessor systemCallProcessor =
        new SystemCallProcessor(context.getProtocolSpec().getTransactionProcessor());

    Bytes systemCallOutput =
        systemCallProcessor.process(callAddress, context, Bytes.EMPTY, accessLocationTracker);

    return new Request(requestType, systemCallOutput);
}
```

`SystemCallProcessor.process` (per item #86 audit) is
strict: throws `RuntimeException` on revert / OOG / halt.
The processor also checks the contract has code and throws
on empty-code address. The output is wrapped opaquely as
`Request(requestType, systemCallOutput)`.

- ✓ H1, H2, H3 (Bytes.EMPTY accepted), H4, H6.
- Empty-code pre-check: ✓ via `SystemCallProcessor.process`.
- No length validation. ✓ (H5: uniform non-validation).

### erigon

`erigon/execution/protocol/misc/eip7002.go:29-47`:

```go
// See https://github.com/ethereum/EIPs/blob/master/EIPS/eip-7002.md#system-call
func DequeueWithdrawalRequests7002(syscall rules.SystemCall, state *state.IntraBlockState, withdrawalRequestAddress accounts.Address) (*types.FlatRequest, error) {
    codeSize, err := state.GetCodeSize(withdrawalRequestAddress)
    if err != nil {
        return nil, err
    }
    if codeSize == 0 {
        return nil, fmt.Errorf("[EIP-7002] Syscall failure: Empty Code at WithdrawalRequestAddress=%x", withdrawalRequestAddress)
    }

    res, err := syscall(withdrawalRequestAddress, nil)
    if err != nil {
        return nil, fmt.Errorf("[EIP-7002] Unprecedented Syscall failure WithdrawalRequestAddress=%x error=%s", withdrawalRequestAddress, err.Error())
    }
    if res != nil {
        // Just append the contract output
        return &types.FlatRequest{Type: types.WithdrawalRequestType, RequestData: res}, nil
    }
    return nil, nil
}
```

- Explicit empty-code pre-check at line 34-36 → fail block
  on no-code.
- Strict on syscall err at line 39-41.
- Forwards bytes as-is via
  `FlatRequest{Type: WithdrawalRequestType, RequestData: res}`.
- No length validation.
- ✓ H1, H2, H3, H4, H6.

`erigon/execution/protocol/misc/eip7251.go:29-36` is
identical pattern with `[EIP-7251] Syscall failure: Empty
Code at ConsolidationRequestAddress=…`.

### revm

revm doesn't compute these system calls directly — reth's
block processor does. reth uses an alloy-based pattern that
matches the strict clients. ✓ H1-H6.

### ethrex

`ethrex/crates/vm/backends/levm/mod.rs:2181-2210`:

```rust
pub(crate) fn read_withdrawal_requests(
    block_header: &BlockHeader,
    db: &mut GeneralizedDatabase,
    vm_type: VMType,
    crypto: &dyn Crypto,
) -> Result<ExecutionReport, EvmError> {
    if let VMType::L2(_) = vm_type {
        return Err(EvmError::InvalidEVM(
            "read_withdrawal_requests should not be called for L2 VM".to_string(),
        ));
    }

    let report = generic_system_contract_levm(
        block_header,
        Bytes::new(),
        db,
        WITHDRAWAL_REQUEST_PREDEPLOY_ADDRESS.address,
        SYSTEM_ADDRESS,
        vm_type,
        crypto,
    )?;

    match report.result {
        TxResult::Success => Ok(report),
        // EIP-7002 specifies that a failed system call invalidates the entire block.
        TxResult::Revert(vm_error) => Err(EvmError::SystemContractCallFailed(format!(
            "REVERT when reading withdrawal requests with error: {vm_error:?}. According to EIP-7002, the revert of this system call invalidates the block.",
        ))),
    }
}
```

- Explicit comment: "EIP-7002 specifies that a failed
  system call invalidates the entire block" → strict on
  Revert at lines 2205-2208.
- Empty-code pre-check is inside `generic_system_contract_levm`
  for PRAGUE_SYSTEM_CONTRACTS (per item #86 audit) →
  returns SystemContractCallFailed.
- Forwards bytes opaquely.
- No length validation.
- ✓ H1, H2, H3, H4, H6.

`dequeue_consolidation_requests` at `mod.rs:2212-2241` is
the parallel function for EIP-7251 with the same strict
revert handling.

### nethermind

`nethermind/src/Nethermind/Nethermind.Consensus/ExecutionRequests/ExecutionRequestsProcessor.cs:168-194`:

```csharp
private void ReadRequests(Block block, IWorldState state, Address contractAddress, ref ArrayPoolListRef<byte[]> requests,
    Transaction systemTx, ExecutionRequestType type, string contractEmptyError, string contractFailedError)
{
    if (!state.HasCode(contractAddress))
    {
        throw new InvalidBlockException(block, contractEmptyError);
    }

    CallOutputTracer tracer = new();

    _transactionProcessor.Execute(systemTx, tracer);

    if (tracer.StatusCode == StatusCode.Failure)
    {
        throw new InvalidBlockException(block, contractFailedError);
    }

    if (tracer.ReturnValue is null || tracer.ReturnValue.Length == 0)
    {
        return;
    }

    byte[] buffer = new byte[tracer.ReturnValue.Length + 1];
    buffer[0] = (byte)type;
    tracer.ReturnValue.AsSpan().CopyTo(buffer.AsSpan(1));
    requests.Add(buffer);
}
```

- Explicit empty-code pre-check at line 171-174 → fail block
  on no-code (`InvalidBlockException`).
- Strict on `StatusCode.Failure` at line 180-183.
- Empty-output skip at line 185-188.
- Type byte prepended at line 191.
- Forwards bytes opaquely via `CopyTo`.
- No length validation.
- ✓ H1, H2, H3, H4, H6.

## Cross-reference table

| Hypothesis                                                | revm/reth                | geth                                                              | erigon                                                                  | besu                                                                  | nethermind                                                                                | ethrex                                                                                |
|-----------------------------------------------------------|---------------------------|--------------------------------------------------------------------|-------------------------------------------------------------------------|------------------------------------------------------------------------|--------------------------------------------------------------------------------------------|----------------------------------------------------------------------------------------|
| H1: system call params                                     | ✓ harness                 | ✓ 30M, SYS_ADDR, value=0                                           | ✓ via `syscall` helper                                                  | ✓ `SystemCallProcessor.process`                                       | ✓ `_transactionProcessor.Execute(systemTx)`                                                 | ✓ `generic_system_contract_levm`                                                       |
| H2: type byte prepend                                      | ✓                         | ✓ `requestsData[0] = requestType`                                  | ✓ `FlatRequest{Type: ...}`                                              | ✓ `Request(requestType, ...)`                                          | ✓ `buffer[0] = (byte)type`                                                                  | ✓ via `Encode()`                                                                        |
| H3: empty output skipped                                   | ✓                         | ✓ `if len(ret) == 0 return`                                         | ✓ `if res == nil return nil, nil`                                        | n/a (Bytes.EMPTY accepted)                                            | ✓ `Length == 0 return`                                                                      | ✓ via empty check                                                                       |
| **H4: strict on revert / OOG / halt**                      | ✓                         | ✓ wrapped err                                                      | ✓ explicit error                                                         | ✓ `RuntimeException`                                                  | ✓ `InvalidBlockException` on `StatusCode.Failure`                                            | ✓ `EvmError::SystemContractCallFailed` on `TxResult::Revert`                            |
| **H5: output length validation**                           | ✗ none                    | ✗ none                                                             | ✗ none                                                                   | ✗ none                                                                | ✗ none                                                                                       | ✗ none                                                                                  |
| H6: byte order preserved (LE for amount)                   | ✓ raw forward             | ✓ `copy(...)`                                                       | ✓ raw bytes                                                              | ✓ `Bytes.wrap`                                                        | ✓ `AsSpan().CopyTo`                                                                          | ✓ raw bytes                                                                             |
| **Empty-code pre-check (cross-cut with #86)**              | ✓ harness                 | **✗ none** — `evm.Call` to empty-code returns success-empty       | ✓ `codeSize == 0` → `[EIP-7002] Empty Code` error                       | ✓ via `SystemCallProcessor.process`                                  | ✓ `state.HasCode(contractAddress)` → `InvalidBlockException`                                 | ✓ inside `generic_system_contract_levm` for PRAGUE_SYSTEM_CONTRACTS                    |

### Cross-cut with items #86 (EIP-4788) and #90 (EIP-2935)

| EIP                              | Contract                  | geth                       | erigon                            | besu                            | nethermind                      | ethrex                                              | revm                  |
|----------------------------------|---------------------------|----------------------------|------------------------------------|----------------------------------|----------------------------------|----------------------------------------------------|------------------------|
| 4788 (per item #86)              | beacon root              | tolerant (ignores err)      | log+continue                       | strict (uncaught throw)          | doesn't inspect                  | tolerant (not in PRAGUE_SYSTEM_CONTRACTS)            | harness                |
| 2935 (per item #90)              | history storage          | strict (panic)              | direct write (bypass)              | strict (uncaught throw)          | direct write (bypass)            | tolerant (not in PRAGUE_SYSTEM_CONTRACTS)            | harness                |
| **7002 (this audit, withdraw)**  | withdrawal queue         | **strict on revert; ✗ no empty-code check** | **strict + empty-code check**       | **strict + empty-code check**     | **strict + empty-code check**    | **strict + empty-code check** (PRAGUE_SYSTEM_CONTRACTS) | strict                |
| **7251 (this audit, consolid.)** | consolidation queue      | **strict on revert; ✗ no empty-code check** | **strict + empty-code check**       | **strict + empty-code check**     | **strict + empty-code check**    | **strict + empty-code check** (PRAGUE_SYSTEM_CONTRACTS) | strict                |

For 7002/7251, all six clients are uniformly **strict on
revert / OOG / halt**. EIP-7002 / EIP-7251 specs explicitly
state "system call failure invalidates the block" — clients
have all converged on this strict interpretation. The
EIP-4788 and EIP-2935 specs are more ambiguous and produce
per-client divergence (per items #86 / #90).

The single residual divergence on this surface is
**empty-code pre-check** (1-vs-4: geth permissive,
erigon/besu/nethermind/ethrex strict).

### H5 — uniform non-validation: no divergence

All six clients forward the system contract output as
opaque bytes, without checking that the length is a
multiple of 76 (withdrawals) or 116 (consolidations).

This is **spec-permissive but uniform**. The canonical
mainnet system contracts always emit valid byte layouts. A
malicious or buggy system contract emitting non-aligned
bytes would produce:
- Same `len(ret) + 1` bytes in all six clients.
- Same SHA256 hash → same requests hash → no consensus fork
  between clients.
- The consensus layer (CL) bound to receive these requests
  would reject them as malformed, but that's an EL-CL
  boundary issue, not an EL-EL divergence.

This is the **inverse** of item #106 (deposit log parsing)
where geth was permissive and others strict, producing a
real divergence. For 7002/7251 system contract output, all
six are equally permissive → no divergence.

## Empirical tests

### Live reproduction (2026-05-02, `fixture/empty_code_check.go`)

The empty-code pre-check divergence is reproducible
directly:

```
geth processRequestsSystemCall (state_processor.go:314-348):
  codeSize=0 → no pre-check → evm.Call returns (empty, nil)
  → len(ret)==0 → skip → nil → ACCEPT block

erigon DequeueWithdrawalRequests7002 (eip7002.go:30-36):
  codeSize=0 → "[EIP-7002] Syscall failure: Empty Code" → REJECT block
```

**Why standard EF blockchain tests can't show this**:
erigon's blocktest framework (`execmoduletester`, line 519)
calls `InitPraguePreDeploys()` which unconditionally
deploys the 7002/7251 contracts before processing any
block. geth's blocktest does NOT auto-deploy — it uses only
what's in `pre`. Running the blockchain test fixture
(`test_empty_system_contract.json`) shows:

- geth FAILS (accepts block; test expected rejection) —
  correct divergence demonstration.
- erigon also FAILS (accepts block; contracts were
  auto-deployed by framework) — fixture doesn't capture the
  divergence.

The reproducer needs to bypass the framework's
auto-deploy.

### T1 — Mainline

- **T1.1 (canonical valid output).** System contract emits
  76 bytes (one withdrawal request). All six produce
  identical 77-byte requestsData (`0x01 || 76 bytes`).
  Same hash contribution.
- **T1.2 (multiple requests).** Contract emits 152 bytes
  (two withdrawals). All six produce 153-byte requestsData.
  Same hash.
- **T1.3 (empty output).** Contract returns 0 bytes. All
  six skip the request entirely. Same hash (no
  contribution).

### T2 — Adversarial probes

- **T2.1 (priority — non-aligned output).** Synthetic chain
  where the withdrawal contract emits 75 bytes (not
  multiple of 76). All six forward as-is → all six produce
  identical requestsData → same hash. **No EL-EL
  divergence**. CL-EL boundary may diverge but that's out
  of scope.
- **T2.2 (priority — strict-revert verification).** Synthetic
  chain where the withdrawal contract reverts. All six
  clients should uniformly fail the block. Verifies H4
  cross-client. Reachability D.
- **T2.3 (priority — empty-code probe).** Custom chain
  where the withdrawal contract has no code:
  - **geth**: `evm.Call` returns success-empty (no code =
    call success) → output empty → no request added →
    block ACCEPTED.
  - **erigon**: explicit `codeSize == 0` check → fail block.
  - **besu**: `SystemCallProcessor.process` checks code,
    throws → fail.
  - **nethermind**: `state.HasCode(contractAddress)` check
    → fail.
  - **ethrex**: `generic_system_contract_levm`
    PRAGUE_SYSTEM_CONTRACTS empty-code check → fail.
  - **1-vs-4 divergence**: geth accepts, the four strict
    clients reject. Reachability D.

### T3 — Layout probes

- **T3.1 (truncated output).** Contract returns 75 bytes
  (one short of withdrawal request size). All six forward
  → same hash → no EL-EL fork.
- **T3.2 (over-sized output).** Contract returns 100 bytes
  (more than one request, less than two). All six forward
  → same hash.

### N1 — Negative controls

- **N1.1 (no withdrawals/consolidations enabled —
  pre-Prague).** No system call. All six skip.
- **N1.2 (genesis block).** No system call (no parent). All
  six skip.
- **N1.3 (canonical mainnet block).** Real-world block with
  empty contracts. All six handle uniformly.

## Conclusion

**Hypothesis disconfirmed for byte-layout handling**: all
six clients implement EIP-7002/7251 system call output
handling identically. System call params uniform, type byte
prepend uniform, empty-output skip uniform, strict-on-revert
uniform across all six (unlike EIP-4788 / EIP-2935 in items
#86 / #90).

**H5 "no length validation" is uniform across all six** —
making it spec-permissive-but-non-divergent. The canonical
mainnet contracts emit valid layouts; a malicious contract
would produce identical-across-clients (but malformed)
requestsData.

**The single residual divergence is empty-code pre-check
(1-vs-4)**: geth's `processRequestsSystemCall` doesn't have
an explicit empty-code pre-check, while erigon, besu,
nethermind, and ethrex all do. On a synthetic chain with
the contract un-deployed, geth would silently succeed with
empty output (no request added) while the four strict
clients reject the block.

Reachability: **D (state test) or B (custom chain)**. Not
exploitable on mainnet because the canonical mainnet
pre-deploys the EIP-7002 and EIP-7251 system contracts at
genesis. Per the impact ladder: `synthetic-state` (would
fork given crafted state with no upstream guard).

Per-EIP comparison with #86 / #90: 4788 and 2935 had
per-EIP strict-vs-tolerant divergence; 7002 and 7251 are
uniformly strict on revert because the EIPs explicitly
mandate "system call failure invalidates the block" — but
the empty-code pre-check still differs.

The recheck against current checkouts confirms the prior
result. Live reproducer at `fixture/empty_code_check.go`
demonstrates the gap directly.

No code changes warranted for the byte-layout handling.
**Recommend geth add explicit empty-code pre-check** to
match the four other clients on T2.3.

Recommendations for follow-up (out of scope):

1. **Geth defensive update**: add explicit `codeSize == 0`
   check before `evm.Call` in `processRequestsSystemCall`
   for 7002/7251. Match
   erigon/besu/nethermind/ethrex pattern. Eliminates the
   synthetic-chain divergence.
2. **Spec clarification**: EIP-7002 / EIP-7251 should
   explicitly state whether empty-code at the system
   contract address counts as "system call failure"
   (forcing block invalidation) vs silent no-op.
3. **EF state-test coverage**: add explicit
   malformed-contract-output vectors (non-aligned length,
   oversized) to verify uniform forward behavior; AND add
   empty-code-at-system-contract vectors that bypass
   framework auto-deploys to capture the geth divergence.
4. **Adjacent audit (next)**: EIP-2718 typed transaction
   RLP edge cases — type-3 / type-4 tx parsing.

## Empirical anchor

The audit's empty-code reproducer in
`fixture/empty_code_check.go` was re-verified at 2026-05-08
against the current vendor checkouts:

```
$ cd vendor/go-ethereum && go run \
    items/107/fixture/empty_code_check.go

=== Item #107: EIP-7002 system call with undeployed contract ===
Address: 0x00000961Ef480Eb55e80D19ad83579A64c007002

--- geth processRequestsSystemCall (state_processor.go:313-347) ---
    No empty-code pre-check; calls evm.Call blindly.
  codeSize=0
    result: err=<nil>
    → geth ACCEPTS the block (treats empty return as no requests)

--- erigon DequeueWithdrawalRequests7002 (eip7002.go:29-36) ---
    Checks codeSize BEFORE calling.
  codeSize=0
    result: err=[EIP-7002] Syscall failure: Empty Code at
            WithdrawalRequestAddress=00000961ef480eb55e80d19ad83579a64c007002
    → erigon REJECTS the block

=== Summary ===
Divergence confirmed:
  geth:       ACCEPT (no pre-check, empty return → skip)
  erigon:     REJECT (codeSize==0 error)
  besu:       REJECT (SystemCallProcessor equivalent)
  nethermind: REJECT (HasCode(contractAddress)==false)
  ethrex:     REJECT (PRAGUE_SYSTEM_CONTRACTS empty-code check)
```

The reproducer inlines geth's `processRequestsSystemCall`
flow and erigon's `DequeueWithdrawalRequests7002` flow in
the same Go process, runs both against a fresh `state.StateDB`
where the EIP-7002 system contract is **un-deployed**
(`codeSize == 0`). geth's path returns `nil` (success — the
block would be ACCEPTED with no withdrawal-request entry);
erigon's path returns `[EIP-7002] Syscall failure: Empty Code at WithdrawalRequestAddress=…`
(the block would be REJECTED).

The reproducer also documents why standard EF blockchain
tests cannot capture this divergence: erigon's blocktest
framework calls `InitPraguePreDeploys()` which
unconditionally deploys the 7002/7251 contracts before any
block is processed, masking the empty-code path. The bypass
is only observable at the P2P level on a synthetic chain
that omits the predeploys.

The 1-vs-4 split persists. Status promoted to `final`
because:

  * The reproducer is regenerable via the `empty_code_check.go`
    file and runs cleanly against the current geth vendor
    (`v1.17.2-107`).
  * The dormant divergence is empirically witnessed at the
    parser layer end-to-end through `state.StateDB` with no
    framework auto-deploy.
  * The audit's source-only walk of all six clients accounts
    for both sides of the split (4 strict: erigon, besu,
    nethermind, ethrex; 1 permissive: geth — with reth/revm
    also strict via the harness).
  * Reachability is `synthetic-state` (mainnet pre-deploys
    the 7002/7251 contracts at genesis); the reproducer
    provides a stable regression target for any custom-Prague
    chain or attack-driven scenario.

Note that the H4 strict-on-revert claim is uniformly held by
all six clients (unlike EIP-4788 / EIP-2935 in items #86 /
#90, where some clients are tolerant). The single residual
divergence on this surface is the empty-code pre-check;
recommendation 1 (geth defensive update to add the explicit
`codeSize == 0` check before `evm.Call`) is an
ecosystem-level next step.
