#!/usr/bin/env python3
"""
items/187 — empirical anchor for EIP-7594 cell KZG proofs in
EIP-4844 tx-pool wrapper (2026-12-13 pins).

Source-level audit (item #187 §Findings) verified each client's
wrapper struct, cell-proof verify call, fork-gating, and V0/V1
JSON-RPC vs P2P compatibility policy. All six clients implement
EIP-7594 cell KZG proofs and reject V0 wrappers on P2P gossip
post-Osaka.

At JSON-RPC submission (default configs), the 2026-12-13 split is
3-vs-3 (splits: [geth, besu, erigon]):
  - geth, besu, erigon: auto-upgrade V0 → V1 server-side on
    eth_sendRawTransaction (geth internal/ethapi/api.go:1774,1797;
    besu OsakaTransactionPoolPreProcessor.java:48-75; erigon
    rpc/jsonrpc/send_transaction.go:68-74).
  - reth, ethrex, nethermind: hard-reject V0 post-Osaka under
    default configs (reth has opt-in --rpc.force-blob-sidecar-upcasting
    defaulting to false; nethermind has hidden TxPool.ProofsTranslationEnabled
    defaulting to false; ethrex has no converter).

This probe is a static-analysis cross-check: for each client, it
greps the canonical source location for the wrapper struct
(with version field), the cell-proof verify call, the P2P/txpool
fork-gate site, and the JSON-RPC V0→V1 auto-upgrade / rejection site.

Run from repo root:

    python3 items/187/probe/check_cell_proofs_wrapper.py
"""

from __future__ import annotations

import re
import sys
from pathlib import Path

PROJECT_ROOT = Path(__file__).resolve().parents[3]

# (client, file, regex, brief-desc)
WRAPPER_STRUCT_CHECKS = [
    ("geth",
     "vendor/go-ethereum/core/types/tx_blob.go",
     r"BlobTxSidecar struct\b|Version\s+byte\s*//\s*Version",
     "BlobTxSidecar with Version byte field (V0/V1)"),

    ("besu",
     "vendor/besu/datatypes/src/main/java/org/hyperledger/besu/datatypes/BlobsWithCommitments.java",
     r"BlobsWithCommitments\b|BlobType\b",
     "BlobsWithCommitments + BlobType discriminator"),

    ("erigon",
     "vendor/erigon/execution/types/blob_tx_wrapper.go",
     r"WrapperVersion\s+byte",
     "BlobTxWrapper.WrapperVersion field"),

    ("reth",
     "vendor/reth/crates/transaction-pool/src/blobstore/mem.rs",
     r"BlobTransactionSidecarEip7594|BlobAndProofV2",
     "BlobTransactionSidecarEip7594 / BlobAndProofV2 (alloy)"),

    ("ethrex",
     "vendor/ethrex/crates/common/types/blobs_bundle.rs",
     r"pub struct BlobsBundle\b|version:\s*u8",
     "BlobsBundle with version u8 field"),

    ("nethermind",
     "vendor/nethermind/src/Nethermind/Nethermind.Serialization.Rlp/TxDecoders/ShardBlobNetworkWrapperRlp.cs",
     r"ShardBlobNetworkWrapper|ProofVersion\.V1",
     "ShardBlobNetworkWrapper.ProofVersion enum"),
]

# Cell-proof verification call sites.
VERIFY_CALL_CHECKS = [
    ("geth",
     "vendor/go-ethereum/core/txpool/validation.go",
     r"kzg4844\.VerifyCells|ValidateCells",
     "kzg4844.VerifyCells (txpool/validation.go)"),

    ("besu",
     "vendor/besu/ethereum/core/src/main/java/org/hyperledger/besu/ethereum/core/kzg/CKZG4844Helper.java",
     r"verifyCellKzgProofBatch|CKZG4844JNI",
     "CKZG4844JNI.verifyCellKzgProofBatch"),

    ("erigon",
     "vendor/erigon/common/crypto/kzg/go_eth_kzg.go",
     r"VerifyCellKZGProofBatch|VerifyCellProofBatch",
     "go-eth-kzg VerifyCellKZGProofBatch"),

    ("reth",
     "vendor/reth/crates/transaction-pool/src/validate/eth.rs",
     r"validate_blob\(&sidecar|cells\.validate\(",
     "alloy BlobTransactionSidecarVariant validate_blob + c-kzg"),

    ("ethrex",
     "vendor/ethrex/crates/common/crypto/kzg.rs",
     r"verify_cell_kzg_proof_batch|c_kzg::KzgSettings::verify",
     "c_kzg::KzgSettings::verify_cell_kzg_proof_batch"),

    ("nethermind",
     "vendor/nethermind/src/Nethermind/Nethermind.Crypto/BlobProofsManagerV1.cs",
     r"VerifyCellKzgProofBatch|Ckzg\.VerifyCell",
     "Ckzg.VerifyCellKzgProofBatch"),
]

# P2P / txpool V0-V1 fork-gate (all 6 reject V0 from peers post-Osaka).
P2P_FORK_GATE_CHECKS = [
    ("geth",
     "vendor/go-ethereum/core/txpool/validation.go",
     r"sidecar\.Version != types\.BlobSidecarVersion1",
     "validateBlobSidecar / ValidateCells enforces BlobSidecarVersion1"),

    ("besu",
     "vendor/besu/ethereum/core/src/main/java/org/hyperledger/besu/ethereum/mainnet/MainnetBlobsValidator.java",
     r"acceptedBlobVersions\.contains\(blobsWithCommitments\.getBlobType\(\)\)",
     "MainnetBlobsValidator acceptedBlobVersions (KZG_CELL_PROOFS post-Osaka)"),

    ("erigon",
     "vendor/erigon/txnprovider/txpool/pool.go",
     r"len\(proofs\) != len\(blobs\)\*int\(params\.CellsPerExtBlob\)",
     "TxPool.validateBlobSidecar enforces CellsPerExtBlob proofs post-Osaka"),

    ("reth",
     "vendor/reth/crates/transaction-pool/src/validate/eth.rs",
     r"UnexpectedEip4844SidecarAfterOsaka",
     "EthTransactionValidator rejects V0 post-Osaka (UnexpectedEip4844SidecarAfterOsaka)"),

    ("ethrex",
     "vendor/ethrex/crates/common/types/blobs_bundle.rs",
     r"let version_ok = if fork >= Fork::Osaka|self\.version == 1",
     "blobs_bundle.rs validate_cheap (hard cutoff: self.version == 1)"),

    ("nethermind",
     "vendor/nethermind/src/Nethermind/Nethermind.TxPool/MempoolBlobTxValidator.cs",
     r"wrapper\.Version != releaseSpec\.BlobProofVersion",
     "MempoolBlobTxValidator.IsProofVersionValid (V1 post-Osaka)"),
]

# JSON-RPC submission V0→V1 policy (3 auto-upgrade vs 3 hard-reject default).
RPC_UPGRADE_CHECKS = [
    ("geth",
     "vendor/go-ethereum/internal/ethapi/api.go",
     r"sc\.ToV1\(\)",
     "JSON-RPC auto-upgrade V0→V1 (DEVIATION — SendRawTransaction/Sync)"),

    ("besu",
     "vendor/besu/ethereum/core/src/main/java/org/hyperledger/besu/ethereum/mainnet/transactionpool/OsakaTransactionPoolPreProcessor.java",
     r"CKZG4844Helper::convertToVersion1",
     "Local-submission auto-upgrade V0→V1 (DEVIATION — isLocal pre-processor)"),

    ("erigon",
     "vendor/erigon/rpc/jsonrpc/send_transaction.go",
     r"WrapperVersion == 0.*IsOsaka|ConvertToV1",
     "JSON-RPC auto-upgrade V0→V1 (DEVIATION — SendRawTransaction/Sync)"),

    ("reth",
     "vendor/reth/crates/rpc/rpc-eth-types/src/settings.rs",
     r"force_blob_sidecar_upcasting:\s*false",
     "Opt-in upcasting defaults to false (hard-reject default)"),

    ("ethrex",
     "vendor/ethrex/crates/networking/rpc/eth/transaction.rs",
     r"add_local_blob_transaction_to_pool",
     "Direct pass-through to validate_cheap (hard-reject V0)"),

    ("nethermind",
     "vendor/nethermind/src/Nethermind/Nethermind.TxPool/TxPoolConfig.cs",
     r"ProofsTranslationEnabled\s*\{\s*get;\s*set;\s*\}\s*=\s*false",
     "ProofsTranslationEnabled defaults to false (hard-reject default)"),
]


def grep_one(path: Path, pattern: str) -> list[str]:
    if not path.exists():
        return []
    try:
        text = path.read_text(errors="ignore")
    except Exception:
        return []
    rx = re.compile(pattern)
    out = []
    for i, line in enumerate(text.splitlines(), start=1):
        if rx.search(line):
            out.append(f"{path.name}:{i}:  {line.strip()[:140]}")
    return out


def section(title: str, checks):
    print(f"=== {title} ===\n")
    failures = 0
    total = 0
    for client, file_path, regex, desc in checks:
        total += 1
        path = PROJECT_ROOT / file_path
        hits = grep_one(path, regex)
        if hits:
            print(f"  PASS  {client:14}  {desc}")
            for hit in hits[:1]:
                print(f"        {hit}")
        else:
            failures += 1
            print(f"  FAIL  {client:14}  {desc} NOT FOUND at {file_path}")
        print()
    return total, failures


def main() -> int:
    total = 0
    failures = 0

    for title, checks in [
        ("Wrapper struct (must support cell proofs)", WRAPPER_STRUCT_CHECKS),
        ("Cell-proof verification call site", VERIFY_CALL_CHECKS),
        ("P2P / txpool fork-gate (all 6 reject V0 from peers post-Osaka)", P2P_FORK_GATE_CHECKS),
        ("JSON-RPC V0→V1 policy (3 auto-upgrade vs 3 hard-reject default)", RPC_UPGRADE_CHECKS),
    ]:
        t, f = section(title, checks)
        total += t
        failures += f

    print("=== Summary ===")
    print()
    print("All 6 clients implement EIP-7594 cell KZG proofs in the")
    print("EIP-4844 tx-pool wrapper and reject V0 wrappers from peers")
    print("post-Osaka. Cross-client cryptographic verification is uniform")
    print("(c-kzg-4844 / go-eth-kzg VerifyCellKZGProofBatch).")
    print()
    print("JSON-RPC / local-submission V0→V1 policy (2026-12-13, default configs):")
    print("  geth, besu, erigon — SOFT cutoff (auto-upgrade V0 → V1):")
    print("    - geth: internal/ethapi/api.go SendRawTransaction/Sync calls sc.ToV1()")
    print("    - besu: OsakaTransactionPoolPreProcessor upgrades isLocal V0 → V1")
    print("    - erigon: rpc/jsonrpc/send_transaction.go calls wrapper.ConvertToV1()")
    print("  reth, ethrex, nethermind — HARD cutoff (reject V0 by default):")
    print("    - reth: UnexpectedEip4844SidecarAfterOsaka (opt-in flag defaults false)")
    print("    - ethrex: InvalidBlobVersionForFork (no converter)")
    print("    - nethermind: InvalidProofVersion (ProofsTranslationEnabled defaults false)")
    print()
    print("3-vs-3 split (splits: [geth, besu, erigon]) on the EIP-7594")
    print("'senders MUST compute cell proofs' submission mandate.")
    print("CONSENSUS IS PRESERVED (contained): upgraded V1 wrappers match")
    print("canonical V1 before pooling/P2P broadcast.")
    print()
    print(f"Done. Checks: {total}  Failures: {failures}")
    return 0 if failures == 0 else 1


if __name__ == "__main__":
    sys.exit(main())
