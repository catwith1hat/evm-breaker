---
status: final
impact: none
last_update: 2026-05-04
builds_on: []
eips: [EIP-7212, EIP-7951]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 5: P256VERIFY (EIP-7951, Osaka secp256r1 precompile)

## Summary

P256VERIFY (address 0x100) is added to the Ethereum L1 mainnet precompile set
by EIP-7951 at the Osaka/Fusaka fork. At Osaka, all six clients enable the
precompile with gas cost 6900. The previous finding of "Not applicable" (Prague
scope) is superseded: the precompile is now in scope and shows no divergence.
Erigon also includes P256VERIFY in its Napoli/Bhilai L2-chain fork maps at gas
3450, but these are non-mainnet configurations and do not affect Ethereum L1.

## Question

EIP-7212 (RIP-7212) introduced P256VERIFY as an L2 precompile. EIP-7951
standardises it for Ethereum L1 at the Osaka fork, doubling the gas from 3450
to 6900. The question is whether all clients activate P256VERIFY exactly at
Osaka (not Prague), agree on the 6900 gas cost, implement the 160-byte input
format (`hash || r || s || x || y`) correctly, and handle edge cases (invalid
curve point, point at infinity, wrong-length input) uniformly.

## Hypotheses

- **H1.** All clients activate P256VERIFY at Osaka but not Prague on Ethereum
  mainnet.
- **H2.** All clients use gas cost 6900 at Osaka (EIP-7951), not 3450
  (EIP-7212).
- **H3.** All clients require exactly 160 bytes of input and return empty on
  any other length.
- **H4.** All clients return 32 bytes of `0x00…01` on success and empty on
  verification failure or invalid inputs.

## Findings

### geth

`core/vm/contracts.go`. P256VERIFY is absent from `PrecompiledContractsPrague`
(line 126) and appears only in `PrecompiledContractsOsaka` (line 171):

```go
// core/vm/contracts.go:171
common.BytesToAddress([]byte{0x1, 0x00}): &p256Verify{},
```

Gas cost: `params.P256VerifyGas = 6900` (`params/protocol_params.go:171`).
Run method (`contracts.go:1439–1455`):

```go
func (c *p256Verify) Run(input []byte) ([]byte, error) {
    if len(input) != 160 { return nil, nil }
    hash := input[0:32]
    r, s := new(big.Int).SetBytes(input[32:64]), new(big.Int).SetBytes(input[64:96])
    x, y := new(big.Int).SetBytes(input[96:128]), new(big.Int).SetBytes(input[128:160])
    if secp256r1.Verify(hash, r, s, x, y) {
        return true32Byte, nil
    }
    return nil, nil
}
```

Verification uses Go's `crypto/ecdsa` + `crypto/elliptic.P256()`. H1 ✓ H2 ✓
H3 ✓ H4 ✓.

### besu

P256VERIFY absent from `populateForPrague()` and present only in
`populateForOsaka()` (`MainnetPrecompiledContracts.java:206`). Gas is retrieved
from the Osaka gas calculator. Implementation in
`P256VerifyPrecompiledContract.java` uses BoringSSL native binding with a
BouncyCastle fallback. Explicit infinity check (`qx == 0 && qy == 0` at line
220) and on-curve validation (`createPoint` + `validatePublicPoint`). H1 ✓ H2
✓ H3 ✓ H4 ✓.

### erigon

`execution/vm/contracts.go`. Erigon includes P256VERIFY in
`PrecompiledContractsNapoli` (line 167, gas 3450) and
`PrecompiledContractsBhilai` (line 187, gas 3450) — both are L2-specific fork
maps, not Ethereum mainnet. `PrecompiledContractsPrague` does **not** include
P256VERIFY. `PrecompiledContractsOsaka` (line 228) enables it with the
`eip7951: true` flag:

```go
// execution/vm/contracts.go:228
accounts.InternAddress(common.BytesToAddress([]byte{0x01, 0x00})): &p256Verify{eip7951: true},
```

Gas selection (`contracts.go:1354–1357`):

```go
if c.eip7951 {
    return params.P256VerifyGasEIP7951  // 6900
}
return params.P256VerifyGas             // 3450 (L2-only chains)
```

`secp256r1.Verify` (via `common/crypto/secp256r1/publickey.go:33`) explicitly
rejects the point at infinity (`x.Sign() == 0 && y.Sign() == 0`). H1 ✓ H2 ✓
H3 ✓ H4 ✓ on mainnet; L2 chains use 3450 (not a mainnet concern).

### revm

`crates/precompile/src/secp256r1.rs`. Two distinct precompile objects:

```rust
// secp256r1.rs:19, 22
pub const P256VERIFY_BASE_GAS_FEE: u64 = 3450;       // L2 / RIP-7212
pub const P256VERIFY_BASE_GAS_FEE_OSAKA: u64 = 6900; // EIP-7951
```

`P256VERIFY` (3450) is registered for L2 chain configs; `P256VERIFY_OSAKA`
(6900) is registered for Ethereum mainnet Osaka (`lib.rs:325`). Invalid
length returns empty immediately; point validation is delegated to
`aws_lc_rs` (default) or the `p256` pure-Rust crate. H1 ✓ H2 ✓ H3 ✓ H4 ✓.

### ethrex

`crates/vm/levm/src/precompiles.rs:221–228`. Single activation at Osaka:

```rust
pub const P256VERIFY: Precompile = Precompile {
    address: H160([0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1, 0]),
    name: "P256VERIFY",
    active_since_fork: Fork::Osaka,
};
```

Gas: `P256_VERIFY_COST = 6900` (`gas_cost.rs:196`). Input validation at line
1001: returns `Bytes::new()` for any length ≠ 160. Verification delegated to
the crypto provider trait (`crypto.secp256r1_verify`). H1 ✓ H2 ✓ H3 ✓ H4 ✓.

### nethermind

`Nethermind.Evm.Precompiles/SecP256r1Precompile.cs`. Activated via
`spec.IsEip7951Enabled` guard (`Extensions.cs:54`). Gas:

```csharp
// SecP256r1Precompile.cs:23
public long BaseGasCost(IReleaseSpec releaseSpec) =>
    releaseSpec.IsEip7951Enabled ? 6900L : 3450L;
```

The `IsEip7951Enabled` gate ensures Prague nodes do not expose the precompile.
Verification delegated to `SecP256r1.VerifySignature()`. H1 ✓ H2 ✓ H3 ✓ H4 ✓.

## Cross-reference table

| Client | H1: Osaka only (mainnet) | H2: Gas = 6900 at Osaka | H3: 160-byte check | H4: Returns 0x01/empty |
|---|---|---|---|---|
| geth | ✓ Osaka map only | ✓ `params.P256VerifyGas = 6900` | ✓ `len != 160 → nil` | ✓ |
| besu | ✓ `populateForOsaka` only | ✓ Osaka gas calculator | ✓ 160-byte constant | ✓ |
| erigon | ✓ Prague map: absent; Osaka: `eip7951:true` | ✓ `P256VerifyGasEIP7951 = 6900` | ✓ `len != 160 → nil` | ✓ |
| revm | ✓ `P256VERIFY_OSAKA` in Osaka | ✓ `P256VERIFY_BASE_GAS_FEE_OSAKA = 6900` | ✓ `Bytes::new()` | ✓ |
| ethrex | ✓ `active_since_fork: Osaka` | ✓ `P256_VERIFY_COST = 6900` | ✓ `len != 160 → empty` | ✓ |
| nethermind | ✓ `IsEip7951Enabled` guard | ✓ `IsEip7951Enabled ? 6900 : 3450` | ✓ `NormalizeInput` | ✓ |

Note: erigon also includes P256VERIFY (gas 3450) in Napoli and Bhilai maps for
L2 chains. These are non-mainnet configurations with no Ethereum L1 impact.

## Empirical tests

At Osaka: calling 0x100 with a valid 160-byte secp256r1 signature returns
`0x00…01` (32 bytes) in all six clients. Calling with wrong length, invalid
curve point, or invalid signature returns empty in all six. No divergence found.

## Conclusion

No divergence at the Osaka/Fusaka target. All six clients activate P256VERIFY
at exactly Osaka, with gas 6900, correct 160-byte input handling, and uniform
output. The prior "Not applicable" classification is superseded. No further
action required.
