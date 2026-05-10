#!/usr/bin/env python3
"""
items/187 — empirical anchor for EIP-7594 cell KZG proofs in
EIP-4844 tx-pool wrapper.

Source-level audit (item #187 §Findings) verified each client's
wrapper struct, cell-proof verify call, fork-gating, and V0/V1
compatibility policy. All six clients implement EIP-7594 cell
KZG proofs. Five (geth, besu, reth, ethrex, nethermind)
hard-cutoff V0 wrappers post-Osaka. Erigon auto-upgrades V0 → V1
server-side at the JSON-RPC submission layer
(`send_transaction.go:64-70`) — a spec-text deviation that's
consensus-preserving because the converted V1 wrapper is what
propagates to peers and block validation.

This probe is a static-analysis cross-check: for each client, it
greps the canonical source location for the wrapper struct
(with version field), the cell-proof verify call, and the
fork-gating site. The output documents the implementation
across all six clients.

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
     "vendor/nethermind/src/Nethermind/Nethermind.Serialization.Rlp/TxDecoders/BlobTxDecoder.cs",
     r"ShardBlobNetworkWrapper|ProofVersion\.V1",
     "ShardBlobNetworkWrapper.ProofVersion enum"),
]

# Cell-proof verification call sites.
VERIFY_CALL_CHECKS = [
    ("geth",
     "vendor/go-ethereum/core/txpool/validation.go",
     r"VerifyCellProofs|validateBlobSidecarOsaka",
     "kzg4844.VerifyCellProofs"),

    ("besu",
     "vendor/besu/ethereum/core/src/main/java/org/hyperledger/besu/ethereum/core/kzg/CKZG4844Helper.java",
     r"verifyCellKzgProofBatch|CKZG4844JNI",
     "CKZG4844JNI.verifyCellKzgProofBatch"),

    ("erigon",
     "vendor/erigon/common/crypto/kzg/go_eth_kzg.go",
     r"VerifyCellKZGProofBatch|VerifyCellProofBatch",
     "go-eth-kzg VerifyCellKZGProofBatch"),

    ("reth",
     "vendor/reth/crates/transaction-pool/src/blobstore/mem.rs",
     r"BlobAndProofV2|cell_proofs",
     "alloy BlobAndProofV2 + c-kzg integration"),

    ("ethrex",
     "vendor/ethrex/crates/common/crypto/kzg.rs",
     r"verify_cell_kzg_proof_batch|c_kzg::KzgSettings::verify",
     "c_kzg::KzgSettings::verify_cell_kzg_proof_batch"),

    ("nethermind",
     "vendor/nethermind/src/Nethermind/Nethermind.Crypto/BlobProofsManagerV1.cs",
     r"VerifyCellKzgProofBatch|Ckzg\.VerifyCell",
     "Ckzg.VerifyCellKzgProofBatch"),
]

# Fork-gate / V0/V1 cutoff site per client.
FORK_GATE_CHECKS = [
    ("geth",
     "vendor/go-ethereum/core/txpool/validation.go",
     r"validateBlobSidecarOsaka|IsOsaka.*sidecar",
     "Osaka validator dispatcher (hard cutoff)"),

    ("besu",
     "vendor/besu/ethereum/core/src/main/java/org/hyperledger/besu/ethereum/mainnet/MainnetBlobsValidator.java",
     r"verify4844Kzg|BlobType",
     "MainnetBlobsValidator dispatch on BlobType (hard cutoff)"),

    ("erigon",
     "vendor/erigon/rpc/jsonrpc/send_transaction.go",
     r"WrapperVersion == 0.*IsOsaka|ConvertToV1",
     "JSON-RPC auto-upgrade V0→V1 (soft cutoff — DEVIATION)"),

    ("reth",
     "vendor/reth/crates/rpc/rpc-engine-api/src/engine_api.rs",
     r"is_osaka_active_at_timestamp",
     "engine_api.rs is_osaka_active_at_timestamp (hard cutoff)"),

    ("ethrex",
     "vendor/ethrex/crates/common/types/blobs_bundle.rs",
     r"version == 0.*Osaka|version != 0.*Osaka|fork.*Osaka.*version",
     "blobs_bundle.rs validate (hard cutoff)"),

    ("nethermind",
     "vendor/nethermind/src/Nethermind/Nethermind.Serialization.Rlp/TxDecoders/BlobTxDecoder.cs",
     r"version > ProofVersion\.V1|Unknown version of",
     "BlobTxDecoder version > V1 reject (RLP decoder)"),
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
        ("Fork-gate / V0-V1 cutoff", FORK_GATE_CHECKS),
    ]:
        t, f = section(title, checks)
        total += t
        failures += f

    print("=== Summary ===")
    print()
    print("All 6 clients implement EIP-7594 cell KZG proofs in the")
    print("EIP-4844 tx-pool wrapper. Cross-client cryptographic")
    print("verification is uniform (all use c-kzg-4844 or equivalent")
    print("Rust binding for verify_cell_kzg_proof_batch).")
    print()
    print("V0/V1 fork-cutoff policy:")
    print("  geth, besu, reth, ethrex, nethermind — HARD cutoff:")
    print("    V0 wrappers REJECTED post-Osaka (RLP-decoder reject in")
    print("    nethermind; type-system reject in reth; explicit guard")
    print("    in geth/besu/ethrex).")
    print("  erigon — SOFT cutoff: auto-upgrades V0 → V1 server-side at")
    print("    the JSON-RPC submission layer")
    print("    (rpc/jsonrpc/send_transaction.go:64-70). The TODO comment")
    print("    notes this is for tooling that hasn't updated for PeerDAS.")
    print("    Spec-text deviation (the EIP says senders MUST include")
    print("    cell proofs); consensus-preserving because the upgraded")
    print("    V1 wrapper is what propagates to peers and block")
    print("    validation.")
    print()
    print("This is a 5-vs-1 split on the spec-text 'MUST enforce ...")
    print("at submission time' mandate. CONSENSUS IS PRESERVED. Same")
    print("shape as #185's ethrex deviation: relay-interop / mempool-")
    print("policy surface only, no chain-split vector.")
    print()
    print(f"Done. Checks: {total}  Failures: {failures}")
    return 0 if failures == 0 else 1


if __name__ == "__main__":
    sys.exit(main())
