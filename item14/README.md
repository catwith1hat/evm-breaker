---
item: 14
title: Nethermind G1Add infinity shortcut
status: no-divergence
date_audited: original (reconfirmed 2026-04-20 via Erigon re-audit)
clients: [go-ethereum, besu, reth, ethrex, nethermind, erigon]
---

# 14. Nethermind G1Add infinity shortcut

**Status: No divergence found**

Nethermind returns raw input bytes when one G1Add operand is infinity (`std/Bls12381G1AddPrecompile.cs:31-35`). This is correct because field elements are already in canonical form after `TryDecodeRaw` validation.

## Erigon re-audit note

**#14 G1Add infinity shortcut** — erigon relies on gnark's `Add` which handles identity internally; no early-return branch that could bypass validation.
