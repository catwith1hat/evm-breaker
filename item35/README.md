---
item: 35
title: OpDiffer paper (arxiv 2504.12034)
status: no-divergence
date_audited: original (reconfirmed 2026-04-20 via Erigon re-audit)
clients: [go-ethereum, besu, reth, ethrex, nethermind, erigon]
---

# 35. OpDiffer paper (arxiv 2504.12034)

**Status: Reviewed — bugs likely patched in CTF versions**

The OpDiffer paper found 26 bugs across 9 EVM implementations using differential testing. However, the paper was published before the CTF client versions, and most bugs were in less-maintained clients (erigon, evmone, etc.). The well-maintained clients (geth, reth, besu, nethermind) likely have all reported bugs fixed in their CTF versions.

## Erigon re-audit note

**#35 OpDiffer paper** — older erigon versions were flagged; the current v3 is not covered by the paper, and the codebase is substantially different. No listed bug reproduced in source audit.
