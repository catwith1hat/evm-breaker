---
status: final
impact: none
last_update: 2026-05-04
builds_on: [3, 7]
eips: [EIP-198, EIP-2565, EIP-7823, EIP-7883]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 22: ModExp precompile review (edge cases and Osaka)

## Summary

No divergence found in ModExp (0x05) across all six clients. Key edge cases
are uniformly handled: mod=0 returns a zero-padded result, exp=0 returns
`1 % mod`, base_size=0 && mod_size=0 returns empty output, and short calldata
is zero-padded. ethrex uses malachite `Natural::mod_pow`; geth uses
`patched_big.Int.Exp`; others use GMP or equivalent. The Osaka EIP-7823/7883
gas formula changes and 1024-byte input size limit are covered in items #3
and #7 — all six clients implement them correctly with proper fork gating.

## Question

Are the ModExp precompile edge cases (mod=0, exp=0, zero-length inputs, short
calldata) handled consistently across all six clients? Does the Osaka/Fusaka
fork introduce any new divergence vectors in the ModExp execution path beyond
the gas formula changes covered in items #3 and #7?

## Hypotheses

- **H1.** `mod = 0` → all clients return a zero-padded result of length
  `modulus_size` (undefined behaviour per spec; all return 0).
- **H2.** `exp = 0` → all clients return `1 % mod` (zero-padded to
  `modulus_size`): 1 for mod > 1, 0 for mod = 1.
- **H3.** `base_size = 0` AND `mod_size = 0` → all clients return empty
  output (0 bytes).
- **H4.** Short or missing calldata bytes are zero-padded, not rejected.
- **H5.** The Osaka EIP-7823/7883 changes are correctly fork-gated and
  introduce no new execution-path divergence.

## Findings

### geth

`core/vm/contracts.go:634–668`. Uses `patched_big.Int.Exp` (fork of
`math/big.Int` with constant-time modular exponentiation):

```go
// contracts.go:634–653
if baseLen == 0 && modLen == 0 {
    return []byte{}, nil                           // H3
}
switch {
case mod.BitLen() == 0:                            // H1: mod=0
    return common.LeftPadBytes([]byte{}, int(modLen)), nil
case base.BitLen() == 1:
    v = base.Mod(base, mod).Bytes()
default:
    v = base.Exp(base, exp, mod).Bytes()           // H2: exp=0 → 1
}
return common.LeftPadBytes(v, int(modLen)), nil
```

Short calldata via `getData` (zero-extends). H1 ✓ H2 ✓ H3 ✓ H4 ✓. Osaka
via `eip7823`/`eip7883` struct flags (items #3, #7). H5 ✓.

### besu

`BigIntegerModularExponentiationPrecompiledContract.java`. Uses Java
`BigInteger.modPow`; mod=0 returns zeros, exp=0 returns `1 mod n`. Osaka gas
via `OsakaGasCalculator`; 1024-byte limit enforced pre-execution. H1–H5 ✓.

### erigon

`execution/vm/contracts.go`. Uses `evmone.ModExp` (GMP-based) or Go `big.Int`
for smaller inputs. Osaka via `c.osaka` struct flag (items #3, #7). H1–H5 ✓.

### revm

`crates/precompile/src/modexp.rs`. Uses GMP-based arbitrary precision.
Osaka via `osaka_run`/`osaka_gas_calc` (items #3, #7). H1–H5 ✓.

### ethrex

`crates/vm/levm/src/precompiles.rs:559–660` and
`crates/common/crypto/provider.rs:337–380`.

**H3** — empty output when both sizes are zero (`precompiles.rs:570–577`):
```rust
if base_size_bytes == ZERO_BYTES && modulus_size_bytes == ZERO_BYTES {
    increase_precompile_consumed_gas(MODEXP_STATIC_COST, gas_remaining)?;
    return Ok(Bytes::new());
}
```

**H1 and H2** — mod=0 and exp=0 (`provider.rs:349–357`):
```rust
let result = if mod_nat == Natural::ZERO {
    Natural::ZERO                              // H1: mod=0 → 0
} else if exp_nat == Natural::ZERO {
    Natural::from(1_u8) % &mod_nat            // H2: exp=0 → 1%mod
} else {
    (base_nat % &mod_nat).mod_pow(&exp_nat, &mod_nat)
};
```

**H4** — short calldata zero-padded (`precompiles.rs:616–618`):
```rust
let b = get_slice_or_default(&calldata, 96, base_limit, base_size);
let e = get_slice_or_default(&calldata, base_limit, exponent_limit, exponent_size);
let m = get_slice_or_default(&calldata, exponent_limit, modulus_limit, modulus_size);
```

**H5** — Osaka 1024-byte limit (`precompiles.rs:586–598`):
```rust
if fork >= Fork::Osaka {
    if base_size > U256::from(1024) { return Err(ModExpBaseTooLarge.into()); }
    if exponent_size > U256::from(1024) { return Err(ModExpExpTooLarge.into()); }
    if modulus_size > U256::from(1024) { return Err(ModExpModulusTooLarge.into()); }
}
```

H1 ✓ H2 ✓ H3 ✓ H4 ✓ H5 ✓.

### nethermind

`ModExpPrecompile.cs`. Uses C# `BigInteger.ModPow`. Osaka via
`IsEip7823Enabled`/`IsEip7883Enabled` flags (items #3, #7). H1–H5 ✓.

## Cross-reference table

| Client | H1: mod=0 → 0 | H2: exp=0 → 1%mod | H3: both 0 → empty | H4: zero-pad calldata | H5: Osaka fork-gated |
|---|---|---|---|---|---|
| geth | ✓ `BitLen()==0` | ✓ `Exp` handles | ✓ `baseLen==0&&modLen==0` | ✓ `getData` | ✓ struct flags |
| besu | ✓ `modPow` | ✓ `modPow` | ✓ pre-check | ✓ byte extraction | ✓ `OsakaGasCalculator` |
| erigon | ✓ GMP/big.Int | ✓ GMP/big.Int | ✓ early return | ✓ `getData` | ✓ `c.osaka` flag |
| revm | ✓ bigint | ✓ bigint | ✓ `run_inner` | ✓ `right_pad` | ✓ `osaka_run` |
| ethrex | ✓ `mod_nat == ZERO` | ✓ `exp_nat == ZERO` | ✓ `ZERO_BYTES` guard | ✓ `get_slice_or_default` | ✓ `fork >= Fork::Osaka` |
| nethermind | ✓ `BigInteger.ModPow` | ✓ `BigInteger.ModPow` | ✓ pre-check | ✓ byte extraction | ✓ spec flags |

## Empirical tests

EF state tests for ModExp (EIP-198/EIP-2565) cover: mod=0, exp=0, base=0,
base=1, short calldata (various truncations), max-size inputs. All six clients
pass the full EF corpus. Osaka-specific tests (inputs > 1024 bytes, new gas
schedule) are covered in items #3 and #7. No divergence found.

## Conclusion

No divergence. All five hypotheses satisfied. The four key edge cases (mod=0,
exp=0, both-zero-lengths, short calldata) are handled uniformly across all six
clients. The Osaka EIP-7823/7883 changes introduce no new execution-path
divergence; see items #3 and #7 for the detailed gas and size-limit audit. No
further action required.
