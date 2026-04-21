# evm-breaker — cross-client consensus audit

Goal: find a **divergence** — a transaction which, when executed from an identical pre-state across the six Ethereum execution clients in this directory, yields a post-state where at least one client disagrees with the rest. Fork target is Prague (re-audit continues into Osaka surfaces).

Clients audited:

* go-ethereum (geth) — `./go-ethereum`
* erigon — `./erigon`
* besu — `./besu`
* nethermind — `./nethermind`
* ethrex (LEVM) — `./ethrex`
* reth / revm — `./reth`, `./revm`

---

## Workflow

Work proceeds as a sequence of numbered **items** logged in `WORKLOG.md`. Each item is an audit *scope*, not a *bug* — an item produces zero or more findings.

### 1. Per-item method: surfaces checklist

Pick a scope (an EIP, opcode, boundary, or pipeline stage). Enumerate every **surface** that could diverge between clients: constants, algorithms, orderings, validation points, encodings, edge cases, gas formulas, config gating. Item #62 enumerated 14 surfaces for CREATE/CREATE2; item #61 enumerated 9 for blob mechanics.

For each surface, read the corresponding code in **all six** clients and compare directly. The hit pattern is **5-of-6 agreement with one dissenter** — this is how items #45b, #52, and #62 were found.

### 2. Output artifacts

- `itemN/README.md` — detailed audit: surface-by-surface comparison tables, file:line refs, findings, reachability argument, fuzzing vectors.
- `WORKLOG.md` stub — one block per item: status + 1-line finding + line-refs + F-vector count, linking to the item README.

An item is never inlined in `WORKLOG.md`. Depth goes in `itemN/README.md`.

### 3. Status vocabulary

Status describes **the new verdict of this audit only**. Cross-references to prior items go in a separate `Re-confirms:` field in the body, not in the status.

Pending (pre-fuzzing) states:
- `divergence-found-pending-fuzzing` — source-level hypothesis of a fork; F-vector set defined.
- `no-divergence-pending-fuzzing` — no asymmetry in the audited surfaces; F-vectors defined to confirm.

Post-fuzzing terminal states:
- `divergence-confirmed` — a concrete F-vector reproduced the fork under differential execution.
- `equivalence-confirmed` — F-vectors ran; all six clients agreed.
- `false-positive` — source-level hypothesis did not reproduce; write-up explains why (missed code path, config gate, equivalent-modulo-reachability, etc.).

`no-new-divergence-pending-fuzzing` is **not** a valid status. If this audit found nothing new but re-hit a prior item under new parameters, use `no-divergence-pending-fuzzing` and add `Re-confirms: item #N` as the second line of the README.

### 4. Reachability classes

Every divergence must carry an explicit reachability argument classified as:

- **A** — reachable by any well-formed tx from any EOA. Lowest barrier; highest value.
- **B** — reachable via pre-existing mainnet state: specific contracts, rare accounts, historical artefacts. Requires one-off setup but no adversarial infrastructure.
- **C** — consensus-only, reachable via block-level / system-call paths (e.g. EIP-2935, EIP-4788, withdrawal processing). No transaction can trigger it.
- **D** — reachable on custom genesis / state-test fixtures / alt-chains only. Not reachable on canonical mainnet under current state.
- **E** — requires a cryptographic break (hash preimage, key/hash collision, BLS break). Theoretically reachable, practically infeasible.

Prior findings: #45b (revm u128 `fake_exponential` overflow) = D. #52 (ethrex EIP-161 `!was_empty` deletion gate) = D. #62 (revm EIP-7610 storage-root collision gap) = D.

### 5. Evidence hierarchy

- **Primary**: source read directly from the client's tree. Never rely on summaries, blog posts, or spec quotes alone.
- **Corroborating**: test-skip lists (`expected_failures.yaml`, `skip_test`, blockchaintest runner skips), code comments referencing EIPs, EELS / consensus-spec cross-refs, commit messages.
- **Not accepted**: absence of test failures (the test may not exist), lack of prior bug reports (we're looking for what others missed).

Claims like "bit-for-bit equal" refer to **source-text equivalence**, not runtime equivalence. Runtime equivalence requires fuzzing.

### 6. Fuzzing vector format

Each F-vector must be an **executable PoC specification**, not a sentence:

- **Pre-state**: accounts, balances, nonces, storage, code (genesis pre-alloc or tx-sequence reaching it).
- **Trigger**: the tx (or block) that activates the surface. Concrete bytes where possible.
- **Per-client expected outcome**: what each of the six clients does (success / revert / halt / specific gas cost / specific state delta).
- **Divergence claim**: which roots differ (state / receipts / requests / withdrawals) and why.

Vectors are numbered `F1`, `F2`, … within their item README.

### 7. Anti-patterns

Seen and avoid:

- Reading a config-gated code path as live under the audited fork (e.g. Osaka constants in a Prague audit). Always check the spec / fork gate.
- Claiming "bit-for-bit comparison" for what is source-text reading.
- Missing transitive asymmetry: all six callers look identical, but a shared helper's behaviour differs per client.
- Conflating "skipped test" with "acknowledged divergence" — a skip may be test-infra breakage, not a spec gap. Cross-check the comment and the test's own annotations.
- Over-relying on inline comments. They rot. Verify against current code.
- Treating an F-vector as closure. It is not — fuzzing must actually run.

### 8. Fuzzing pipeline (decoupled)

Source audit produces **candidates**, not findings. A separate verification loop consumes the F-vector queue and closes each hypothesis by differential execution across the six clients, producing one of the three terminal statuses (§3). Without this loop, the audit accumulates unverified hypotheses and the false-positive rate stays unknown.

Every item's F-vectors are part of the fuzzing backlog until each vector is resolved.
