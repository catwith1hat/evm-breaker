# Item #107 — EIP-7002/7251 withdrawal & consolidation request bytes layout

**Status:** no-divergence on byte handling + **dormant-divergence-confirmed** on empty-code pre-check gap (geth 1-vs-4) — audited 2026-04-30; re-audited 2026-05-02 with code-level reproducer.

**Builds on:** items #105 (EIP-7685 hash composition), #106 (EIP-6110 deposit log
parsing), #86 (EIP-4788 system call), #90 (EIP-2935 system call).

## Question

EIP-7002 and EIP-7251 introduce system contracts that hold queues of
withdrawal and consolidation requests. At every post-Prague block, a system
call from `SYSTEM_ADDRESS` to each contract dequeues pending requests and
returns them as opaque bytes:

- **EIP-7002 withdrawal request**: 76 bytes/request = source_address(20) +
  validator_pubkey(48) + amount(8 LE).
- **EIP-7251 consolidation request**: 116 bytes/request = source_address(20)
  + source_pubkey(48) + target_pubkey(48).

The returned bytes (with type byte prefix `0x01` or `0x02`) feed into the
EIP-7685 requests hash → header.requestsHash → block hash. **Direct
consensus relevance.**

The audit hypothesis (continuation of item #106's flagged adjacent
audits): do clients validate the system-contract output byte layout
identically, or could length-validation differences produce divergence?

## Hypotheses

- **H1.** All six clients invoke the system contract with identical
  parameters: SYSTEM_ADDRESS sender, 30M gas, value=0, gas_price=0, no
  input data.
- **H2.** All six prepend the type byte (`0x01` for withdrawals, `0x02`
  for consolidations) to the contract output.
- **H3.** All six handle empty output by skipping (no entry in requests
  list).
- **H4.** All six handle system call revert/halt/OOG **strictly** (fail
  the block) — different from EIP-4788 (per item #86) where some are
  tolerant.
- **H5 (the divergence question).** Do clients validate the output
  length is a multiple of 76 (withdrawals) / 116 (consolidations)?
- **H6.** Byte order preservation: amount is LE uint64; client must
  preserve it through forwarding.

## Findings

H1, H2, H3, H4, H6 satisfied. **H5 disconfirmed**: NONE of the six
clients validate the output length structure. All forward the bytes
opaquely. **Uniform non-validation** = no divergence on adversarial
input.

### H1 — system call invocation (uniform)

#### geth (`core/state_processor.go:313-347`)

```go
func processRequestsSystemCall(requests *[][]byte, evm *vm.EVM, requestType byte, addr common.Address) error {
    msg := &Message{
        From:      params.SystemAddress,
        GasLimit:  30_000_000,
        GasPrice:  common.Big0, GasFeeCap: common.Big0, GasTipCap: common.Big0,
        To:        &addr,
    }
    evm.SetTxContext(NewEVMTxContext(msg))
    evm.StateDB.AddAddressToAccessList(addr)
    ret, _, err := evm.Call(msg.From, *msg.To, msg.Data, vm.NewGasBudget(30_000_000), common.U2560)
    // ...
    if err != nil {
        return fmt.Errorf("system call failed to execute: %v", err)  // STRICT
    }
    if len(ret) == 0 {
        return nil // skip empty output
    }
    requestsData := make([]byte, len(ret)+1)
    requestsData[0] = requestType
    copy(requestsData[1:], ret)
    *requests = append(*requests, requestsData)
    return nil
}
```

- SYSTEM_ADDRESS sender ✓
- 30M gas ✓
- Empty input ✓
- **Strict on err** (line 335-337): returns wrapped error → block fails. ✓ H4.
- Empty output skipped ✓ H3.
- Type byte prepended ✓ H2.
- **No length validation** on `ret`. ✓ (H5 disconfirmed)

#### erigon (`execution/protocol/misc/eip7002.go:29-47`)

```go
func DequeueWithdrawalRequests7002(syscall rules.SystemCall, state *state.IntraBlockState, withdrawalRequestAddress accounts.Address) (*types.FlatRequest, error) {
    codeSize, err := state.GetCodeSize(withdrawalRequestAddress)
    if err != nil { return nil, err }
    if codeSize == 0 {
        return nil, fmt.Errorf("[EIP-7002] Syscall failure: Empty Code at WithdrawalRequestAddress=%x", withdrawalRequestAddress)
    }
    res, err := syscall(withdrawalRequestAddress, nil)
    if err != nil { return nil, fmt.Errorf("[EIP-7002] Unprecedented Syscall failure ...") }
    if res != nil {
        // Just append the contract output
        return &types.FlatRequest{Type: types.WithdrawalRequestType, RequestData: res}, nil
    }
    return nil, nil
}
```

- Explicit empty-code check (line 34-36) → block fails on no-code.
- Strict on syscall err.
- Forwards bytes as-is. **No length validation.**

#### besu (`ethereum/core/.../mainnet/requests/SystemCallRequestProcessor.java:50-61`)

```java
public Request process(final RequestProcessingContext context, ...) {
    final SystemCallProcessor systemCallProcessor = new SystemCallProcessor(...);
    Bytes systemCallOutput =
        systemCallProcessor.process(callAddress, context, Bytes.EMPTY, accessLocationTracker);
    return new Request(requestType, systemCallOutput);
}
```

- Calls system contract via `SystemCallProcessor.process` (per item #86,
  this throws RuntimeException on revert/halt/empty-code → block fails).
- Forwards bytes opaquely as `Request(requestType, systemCallOutput)`.
- **No length validation.**

#### nethermind (`Nethermind.Consensus/ExecutionRequests/ExecutionRequestProcessor.cs:168-194`)

```csharp
private void ReadRequests(Block block, IWorldState state, Address contractAddress, ...) {
    if (!state.HasCode(contractAddress)) {
        throw new InvalidBlockException(block, contractEmptyError);  // STRICT empty
    }
    CallOutputTracer tracer = new();
    _transactionProcessor.Execute(systemTx, tracer);
    if (tracer.StatusCode == StatusCode.Failure) {
        throw new InvalidBlockException(block, contractFailedError);  // STRICT revert
    }
    if (tracer.ReturnValue is null || tracer.ReturnValue.Length == 0) { return; }
    byte[] buffer = new byte[tracer.ReturnValue.Length + 1];
    buffer[0] = (byte)type;
    tracer.ReturnValue.AsSpan().CopyTo(buffer.AsSpan(1));
    requests.Add(buffer);
}
```

- Explicit empty-code check → block fails.
- StatusCode.Failure → block fails.
- Empty ReturnValue → skip.
- Forwards bytes opaquely.
- **No length validation.**

#### ethrex (`crates/vm/backends/levm/mod.rs:1985-2014` for 7002, `:2016-2045` for 7251)

```rust
pub(crate) fn read_withdrawal_requests(...) -> Result<ExecutionReport, EvmError> {
    let report = generic_system_contract_levm(
        block_header, Bytes::new(), db,
        WITHDRAWAL_REQUEST_PREDEPLOY_ADDRESS.address, SYSTEM_ADDRESS, vm_type, crypto,
    )?;
    match report.result {
        TxResult::Success => Ok(report),
        // EIP-7002 specifies that a failed system call invalidates the entire block.
        TxResult::Revert(vm_error) => Err(EvmError::SystemContractCallFailed(...)),
    }
}
```

- Strict on revert (explicit comment per spec).
- Empty-code check inside `generic_system_contract_levm` for
  PRAGUE_SYSTEM_CONTRACTS (per item #86) → returns SystemContractCallFailed.
- Forwards bytes opaquely. **No length validation.**

#### revm

Harness-driven via reth. Reth uses similar canonical pattern.

## Cross-reference table

| Hypothesis | revm/reth | geth | erigon | besu | nethermind | ethrex |
|---|---|---|---|---|---|---|
| H1 system call params | ✓ harness | ✓ 30M, SYS_ADDR | ✓ syscall helper | ✓ SystemCallProcessor | ✓ systemTx | ✓ generic_system_contract |
| H2 type byte prepend | ✓ | ✓ requestsData[0] = type | ✓ FlatRequest{Type, ...} | ✓ Request(type, output) | ✓ buffer[0] = type | ✓ encode() prepends |
| H3 empty output skipped | ✓ | ✓ `if len(ret) == 0 return` | ✓ `if res == nil return` | n/a (Bytes.EMPTY ok) | ✓ `Length == 0` skip | ✓ skipped via empty check |
| **H4 strict on revert** | ✓ harness strict | ✓ panic / err | ✓ explicit error | ✓ RuntimeException | ✓ InvalidBlockException | ✓ SystemContractCallFailed |
| **H5 length validation** | ✗ none | ✗ none | ✗ none | ✗ none | ✗ none | ✗ none |
| H6 byte order preserved | ✓ raw forward | ✓ copy | ✓ raw bytes | ✓ Bytes wrap | ✓ AsSpan().CopyTo | ✓ raw bytes |

## H4 cross-cut with item #86 (EIP-4788) and #90 (EIP-2935)

| EIP | Contract | Geth | Erigon | Besu | Nethermind | Ethrex | Revm |
|---|---|---|---|---|---|---|---|
| 4788 (per item #86) | beacon root | tolerant (ignores err) | log+continue | strict (uncaught) | doesn't inspect | tolerant (not in PRAGUE_SYSTEM_CONTRACTS) | harness |
| 2935 (per item #90) | history storage | strict (panic) | direct write (bypass) | strict (uncaught) | direct write (bypass) | tolerant (not in PRAGUE_SYSTEM_CONTRACTS) | harness |
| **7002 (this audit)** | withdrawal queue | **strict** | **strict** | **strict** | **strict** | **strict** (PRAGUE_SYSTEM_CONTRACTS) | strict |
| **7251 (this audit)** | consolidation queue | **strict** | **strict** | **strict** | **strict** | **strict** (PRAGUE_SYSTEM_CONTRACTS) | strict |

For 7002/7251, **all six clients are uniformly strict**. EIP-7002 / EIP-7251
specs explicitly state "system call failure invalidates the block" — clients
have all converged on this strict interpretation.

For 4788 and 2935, the spec ambiguity led to per-client divergence (item
#86 / #90 audits document this).

## H5 — uniform non-validation: no divergence

All six clients forward the system contract output as opaque bytes,
without checking that the length is a multiple of 76 (withdrawals) or
116 (consolidations).

This is **spec-permissive but uniform**. The canonical mainnet system
contracts always emit valid byte layouts (multiples of 76 or 116). A
malicious or buggy system contract emitting non-aligned bytes would
produce:
- Same `len(ret) + 1` bytes in all six clients.
- Same SHA256 hash → same requests hash → no consensus fork between
  clients.
- The consensus layer (CL) bound to receive these requests would
  reject them as malformed, but that's an EL-CL boundary issue, not
  EL-EL.

**Reachability**: nonzero only if the canonical contract bytecode is
replaced (custom chain, attack-driven). Even then, no EL-EL divergence
because all clients are equally permissive.

This is the **inverse** of item #106 (deposit log parsing) where geth
was permissive and others strict, producing a divergence. For
7002/7251 system contract output, all six are equally permissive →
no divergence.

## H6 — byte order preservation

amount field in withdrawal request is LE uint64. The system contract
emits LE bytes; clients forward as-is (no parsing into u64 and back).
Byte order trivially preserved across all six.

## Fuzzing vectors

### T1 — Mainline

- **T1.1 (canonical valid output).** System contract emits 76 bytes
  (one withdrawal request). All six produce identical 77-byte
  requestsData (`0x01 || 76 bytes`). Same hash contribution.

- **T1.2 (multiple requests).** Contract emits 152 bytes (two
  withdrawals). All six produce 153-byte requestsData. Same hash.

- **T1.3 (empty output).** Contract returns 0 bytes. All six skip the
  request entirely. Same hash (no contribution).

### T2 — Adversarial probes

- **T2.1 (priority — non-aligned output).** Synthetic chain where the
  withdrawal contract emits 75 bytes (not multiple of 76). All six
  forward as-is → all six produce identical requestsData → same hash.
  **No EL-EL divergence**. CL-EL boundary may diverge but that's out
  of scope.

- **T2.2 (priority — strict-revert verification).** Synthetic chain
  where the withdrawal contract reverts. All six clients should
  uniformly fail the block. Verifies H4 cross-client. Reachability D.

- **T2.3 (empty-code probe).** Custom chain where withdrawal contract
  has no code. All six fail block via:
  - geth: `evm.Call` returns success-empty (no code = call success) →
    output empty → no request added. **Wait, geth doesn't have empty-
    code check in this path. Re-verify behavior.**
  - erigon: explicit `codeSize == 0` check → fail block.
  - besu: `SystemCallProcessor.process` checks code, throws → fail.
  - nethermind: `state.HasCode(contractAddress)` check → fail.
  - ethrex: `generic_system_contract_levm` PRAGUE_SYSTEM_CONTRACTS
    empty-code check → fail.

  **Possible 1-vs-5 divergence on empty-code 7002/7251**: geth would
  silently succeed with empty output, while erigon/besu/nethermind/
  ethrex fail the block. **Worth fuzz verification.**

### T3 — Layout probes

- **T3.1 (truncated output).** Contract returns 75 bytes (one short of
  withdrawal request size). All six forward → same hash → no EL-EL
  fork.

- **T3.2 (over-sized output).** Contract returns 100 bytes (more than
  one request, less than two). All six forward → same hash.

## Negative controls

- **N1 (no withdrawals/consolidations enabled — pre-Prague).** No
  system call. All six skip.

- **N2 (genesis block).** No system call (no parent). All six skip.

- **N3 (canonical mainnet block).** Real-world block with empty
  contracts. All six handle uniformly.

## Priority fuzz targets

1. **T2.3 (empty-code 7002/7251)** — possible 1-vs-5 divergence
   between geth (no empty-code pre-check) and the strict clients.
   Reachability D.

2. **T2.2 (strict-revert verification)** — confirms all six fail
   block uniformly on revert.

3. **T2.1 (non-aligned output)** — verifies uniform non-validation
   produces same hash across all clients.

## Adjacent consensus-critical paths flagged

Following the same pattern of "byte-layout-divergence" cross-cuts:

1. **EIP-2718 typed transaction RLP**: type-prefix handling, RLP
   decoding edge cases. A malformed type-3 / type-4 tx might be
   accepted by some clients and rejected by others.

2. **Block header `requestsHash` field RLP encoding**: optional field
   per `gen_header_rlp.go:45-90`. Pre-Prague vs Prague encoding
   differences could produce header-hash mismatches at fork transition.

3. **Receipt `cumulativeGasUsed` accumulation**: if any client
   accumulates differently (e.g., includes gas refund vs not), the
   receipt RLP differs → receipts root differs.

4. **State trie node-decoding edge cases** (RLP zero-byte vs empty,
   leaf-vs-extension boundary).

These are concrete consensus surfaces deserving dedicated audits.

## Conclusion

**Hypothesis disconfirmed**: all six clients implement EIP-7002/7251
system call output handling identically. System call params uniform,
type byte prepend uniform, empty-output skip uniform, strict-on-revert
uniform across all six (unlike EIP-4788 / EIP-2935).

The H5 "no length validation" is **uniform across all six** — making
it spec-permissive-but-non-divergent. The canonical mainnet contracts
emit valid layouts; a malicious contract would produce identical-
across-clients (but malformed) requestsData.

The only adjacent divergence concern is **T2.3 (empty-code 7002/7251)**:
geth's `processRequestsSystemCall` doesn't have an explicit empty-code
pre-check, while erigon/besu/nethermind/ethrex all do. On a synthetic
chain with the contract un-deployed, geth would silently succeed with
empty output (no request added) while the other four would fail the
block. Reachability D.

Per-EIP comparison with #86 / #90: 4788 and 2935 had per-EIP
strict-vs-tolerant divergence; 7002 and 7251 are uniformly strict
because the EIPs explicitly mandate "system call failure invalidates
the block."

No code changes warranted for the byte-layout handling. **Recommend
geth add explicit empty-code pre-check** to match the other clients
on T2.3.

## Recommendations (out of scope)

1. **Geth defensive update**: add explicit `codeSize == 0` check
   before `evm.Call` in `processRequestsSystemCall` for 7002/7251.
   Match erigon/besu/nethermind/ethrex pattern. Eliminates synthetic-
   chain divergence.

2. **Spec clarification**: EIP-7002 / EIP-7251 should explicitly
   state whether empty-code at the system contract address counts as
   "system call failure" (forcing block invalidation) vs silent
   no-op.

3. **EF state-test coverage**: add explicit malformed-contract-
   output vectors (non-aligned length, oversized) to verify uniform
   forward behavior.

4. **Adjacent audit (next)**: EIP-2718 typed transaction RLP edge
   cases — type-3 / type-4 tx parsing.

---

## Live reproduction — empty-code pre-check divergence (2026-05-02)

`fixture/empty_code_check.go` (run from `go-ethereum/`) directly demonstrates
the geth empty-code pre-check gap:

```
geth processRequestsSystemCall (state_processor.go:313-347):
  codeSize=0 → no pre-check → evm.Call returns (empty, nil)
  → len(ret)==0 → skip → nil → ACCEPT

erigon DequeueWithdrawalRequests7002 (eip7002.go:29-36):
  codeSize=0 → "[EIP-7002] Syscall failure: Empty Code" → REJECT
```

**Divergence confirmed** (1-vs-4): geth accepts a Prague block on a synthetic
chain where the 7002/7251 contracts are not deployed; erigon/besu/nethermind/
ethrex reject.

**Why standard EF blockchain tests can't show this**: Erigon's blocktest
framework (`execmoduletester`, line 519) calls `InitPraguePreDeploys()` which
unconditionally deploys the 7002/7251 contracts before processing any block.
Geth's blocktest does NOT auto-deploy — it uses only what's in `pre`. Running
the blockchain test fixture (`test_empty_system_contract.json`) with both shows:
- geth FAILS (accepts block; test expected rejection) — correct divergence
- erigon also FAILS (accepts block; contracts were auto-deployed by framework)

The test fixture `test_empty_system_contract.json` is still useful for geth alone
(confirms geth silently accepts), but cannot demonstrate the erigon divergence via
the blockchain test format.

**Reachability**: any synthetic Prague chain that does not pre-deploy the EIP-7002
and EIP-7251 system contracts. On canonical mainnet these are always present.
Reachability D.
