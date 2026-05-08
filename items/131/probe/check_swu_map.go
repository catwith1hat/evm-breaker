// check_swu_map.go — empirical anchor for item #131's
// EIP-2537 MAP_FP_TO_G1 (0x10) and MAP_FP2_TO_G2 (0x11)
// SWU-map precompile audit.
//
// Strategy: drive geth's live `vm.PrecompiledContractsPrague`
// at 0x10 and 0x11 directly with crafted inputs:
//
//   * H1: canonical inputs accepted (zero, p-1, near boundary)
//   * H2: byte-identical output across calls (deterministic)
//   * H3: zero Fp / Fp2 input handled correctly
//   * H4: gas = 5500 (MAP_FP_TO_G1) / 23800 (MAP_FP2_TO_G2)
//   * F2.2: Fp = p, Fp = p+1 rejected at decode
//   * F2.4: top-16-bytes non-zero rejected
//   * Length checks: 64 bytes for FpToG1, 128 for Fp2ToG2
//   * Output structure: 128 bytes (G1) / 256 bytes (G2)
//   * Cross-cut with check_fp2_zero.go: ethrex's
//     FP2_ZERO_MAPPED_TO_G2 constant matches gnark-crypto
//
// Run from the go-ethereum vendor dir:
//   cd vendor/go-ethereum && go run \
//     ../../items/131/probe/check_swu_map.go
package main

import (
	"bytes"
	"fmt"
	"math/big"
	"os"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/vm"
	"github.com/ethereum/go-ethereum/params"
)

// BLS12-381 base field prime.
var bls12P = func() *big.Int {
	v, _ := new(big.Int).SetString(
		"1a0111ea397fe69a4b1ba7b6434bacd764774b84f38512bf6730d2a0f6b0f6241eabfffeb153ffffb9feffffffffaaab",
		16)
	return v
}()

// encodeFp encodes a 48-byte BLS12-381 field element as 64 bytes
// (16 zero pad + 48-byte big-endian).
func encodeFp(v *big.Int) []byte {
	b := make([]byte, 64)
	val := v.Bytes()
	copy(b[64-len(val):], val)
	return b
}

func main() {
	failures := 0
	checks := 0
	check := func(name string, ok bool) {
		checks++
		if ok {
			fmt.Printf("  PASS  %s\n", name)
		} else {
			failures++
			fmt.Printf("  FAIL  %s\n", name)
		}
	}

	mapG1 := vm.PrecompiledContractsPrague[common.HexToAddress("0x10")]
	mapG2 := vm.PrecompiledContractsPrague[common.HexToAddress("0x11")]
	check("MAP_FP_TO_G1 precompile registered at 0x10", mapG1 != nil)
	check("MAP_FP2_TO_G2 precompile registered at 0x11", mapG2 != nil)

	// ── H4: gas constants ────────────────────────
	fmt.Println("\n[H4] gas constants: MAP_FP_TO_G1=5500, MAP_FP2_TO_G2=23800")
	{
		check(fmt.Sprintf("Bls12381MapG1Gas = 5500 (got %d)", params.Bls12381MapG1Gas),
			params.Bls12381MapG1Gas == 5500)
		check(fmt.Sprintf("Bls12381MapG2Gas = 23800 (got %d)", params.Bls12381MapG2Gas),
			params.Bls12381MapG2Gas == 23800)
		check(fmt.Sprintf("RequiredGas(64 bytes) = 5500 (got %d)",
			mapG1.RequiredGas(make([]byte, 64))),
			mapG1.RequiredGas(make([]byte, 64)) == 5500)
		check(fmt.Sprintf("RequiredGas(128 bytes) = 23800 (got %d)",
			mapG2.RequiredGas(make([]byte, 128))),
			mapG2.RequiredGas(make([]byte, 128)) == 23800)
		// Gas is constant regardless of input contents.
		check("MAP_FP_TO_G1 gas constant for any 64-byte input",
			mapG1.RequiredGas(encodeFp(bls12P)) == 5500)
	}

	// ── F1.2 priority: zero Fp input → canonical SWU(0) ──
	fmt.Println("\n[F1.2 priority] MAP_FP_TO_G1: zero Fp → canonical SWU(0) G1 point")
	{
		zero := make([]byte, 64)
		out, err := mapG1.Run(zero)
		check(fmt.Sprintf("err=%v; len(out)=%d", err, len(out)),
			err == nil && len(out) == 128)
		// Output is non-trivial (not all zeros — SWU(0) is a non-identity G1 point).
		check("output is NOT all-zeros (SWU(0) is a real G1 point)",
			!bytes.Equal(out, make([]byte, 128)))
		// H2: deterministic across calls.
		out2, _ := mapG1.Run(zero)
		check("output is deterministic across calls",
			bytes.Equal(out, out2))
		// Verify canonical encoding: top 16 bytes of each coordinate are zero.
		check("output[0..16] = zero pad (canonical encoding)",
			bytes.Equal(out[0:16], make([]byte, 16)))
		check("output[64..80] = zero pad (canonical encoding)",
			bytes.Equal(out[64:80], make([]byte, 16)))
	}

	// ── F1.4 priority: zero Fp2 input → canonical SWU((0,0)) ──
	fmt.Println("\n[F1.4 priority] MAP_FP2_TO_G2: zero Fp2 → canonical SWU((0,0)) G2 point")
	{
		zero := make([]byte, 128)
		out, err := mapG2.Run(zero)
		check(fmt.Sprintf("err=%v; len(out)=%d", err, len(out)),
			err == nil && len(out) == 256)
		check("output is NOT all-zeros (SWU(0,0) is a real G2 point)",
			!bytes.Equal(out, make([]byte, 256)))
		// Deterministic.
		out2, _ := mapG2.Run(zero)
		check("output is deterministic across calls",
			bytes.Equal(out, out2))
		// All four 16-byte zero pads.
		for _, off := range []int{0, 64, 128, 192} {
			check(fmt.Sprintf("output[%d..%d] = zero pad", off, off+16),
				bytes.Equal(out[off:off+16], make([]byte, 16)))
		}
	}

	// ── F1.1: small non-zero Fp input → consistent output ──
	fmt.Println("\n[F1.1] MAP_FP_TO_G1: Fp = 1 → deterministic G1 point")
	{
		input := encodeFp(big.NewInt(1))
		out, err := mapG1.Run(input)
		check(fmt.Sprintf("err=%v; len(out)=%d", err, len(out)),
			err == nil && len(out) == 128)
		// Should differ from SWU(0).
		zero := make([]byte, 64)
		zeroOut, _ := mapG1.Run(zero)
		check("SWU(1) != SWU(0) (deterministic but distinct)",
			!bytes.Equal(out, zeroOut))
	}

	// ── F2.1: Fp = p - 1 (max valid value) ──
	fmt.Println("\n[F2.1] MAP_FP_TO_G1: Fp = p - 1 (max valid)")
	{
		pMinus1 := new(big.Int).Sub(bls12P, big.NewInt(1))
		input := encodeFp(pMinus1)
		out, err := mapG1.Run(input)
		check(fmt.Sprintf("ACCEPT (err=%v; len=%d)", err, len(out)),
			err == nil && len(out) == 128)
	}

	// ── F2.2: Fp = p (invalid) ──────────────
	fmt.Println("\n[F2.2] MAP_FP_TO_G1: Fp = p (≥ p) → rejected")
	{
		input := encodeFp(bls12P)
		_, err := mapG1.Run(input)
		check(fmt.Sprintf("REJECT (got: %v)", err), err != nil)
	}

	// ── F2.2: Fp = p + 1 (invalid) ──────────
	fmt.Println("\n[F2.2'] MAP_FP_TO_G1: Fp = p + 1 → rejected")
	{
		pPlus1 := new(big.Int).Add(bls12P, big.NewInt(1))
		input := encodeFp(pPlus1)
		_, err := mapG1.Run(input)
		check(fmt.Sprintf("REJECT (got: %v)", err), err != nil)
	}

	// ── F2.4: top-16 nonzero rejected ──────
	fmt.Println("\n[F2.4] MAP_FP_TO_G1: top-16 bytes non-zero → \"invalid field element top bytes\"")
	{
		input := encodeFp(big.NewInt(1))
		input[0] = 0xff
		_, err := mapG1.Run(input)
		check(fmt.Sprintf("REJECT (got: %v)", err),
			err != nil && err.Error() == "invalid field element top bytes")
	}

	// ── length: MAP_FP_TO_G1 requires exactly 64 bytes ──
	fmt.Println("\n[length] MAP_FP_TO_G1: input length must be 64")
	{
		_, err := mapG1.Run(make([]byte, 63))
		check(fmt.Sprintf("63 → REJECT (got: %v)", err),
			err != nil && err.Error() == "invalid input length")
		_, err = mapG1.Run(make([]byte, 65))
		check(fmt.Sprintf("65 → REJECT", ), err != nil)
		_, err = mapG1.Run(nil)
		check(fmt.Sprintf("empty → REJECT", ), err != nil)
	}

	// ── length: MAP_FP2_TO_G2 requires exactly 128 bytes ──
	fmt.Println("\n[length] MAP_FP2_TO_G2: input length must be 128")
	{
		_, err := mapG2.Run(make([]byte, 127))
		check(fmt.Sprintf("127 → REJECT (got: %v)", err),
			err != nil && err.Error() == "invalid input length")
		_, err = mapG2.Run(make([]byte, 129))
		check("129 → REJECT", err != nil)
		_, err = mapG2.Run(make([]byte, 64))
		check("64 → REJECT", err != nil)
	}

	// ── F2.4 G2: top-16-zero check on each Fp half ──
	fmt.Println("\n[F2.4 G2] MAP_FP2_TO_G2: top-16-nonzero in either half rejected")
	{
		input := make([]byte, 128)
		input[0] = 0xff // mutate first byte of c0
		_, err := mapG2.Run(input)
		check(fmt.Sprintf("c0 top-byte 0xff → REJECT (got: %v)", err),
			err != nil && err.Error() == "invalid field element top bytes")
		input2 := make([]byte, 128)
		input2[64] = 0xff // mutate first byte of c1
		_, err = mapG2.Run(input2)
		check(fmt.Sprintf("c1 top-byte 0xff → REJECT (got: %v)", err),
			err != nil && err.Error() == "invalid field element top bytes")
	}

	// ── F2.2 G2: c0 = p rejected ─────────────
	fmt.Println("\n[F2.2 G2] MAP_FP2_TO_G2: c0 = p → rejected")
	{
		input := make([]byte, 128)
		copy(input[:64], encodeFp(bls12P)) // c0 = p
		_, err := mapG2.Run(input)
		check(fmt.Sprintf("REJECT (got: %v)", err), err != nil)
	}

	// ── output structure for MAP_FP_TO_G1 ──
	fmt.Println("\n[output] MAP_FP_TO_G1 produces 128-byte G1 point with canonical padding")
	{
		input := encodeFp(big.NewInt(0xdeadbeef))
		out, _ := mapG1.Run(input)
		check(fmt.Sprintf("len(output) = 128 (got %d)", len(out)), len(out) == 128)
		check("first 16 bytes = zero (x coordinate pad)",
			bytes.Equal(out[0:16], make([]byte, 16)))
		check("bytes 64..80 = zero (y coordinate pad)",
			bytes.Equal(out[64:80], make([]byte, 16)))
	}

	// ── output structure for MAP_FP2_TO_G2 ──
	fmt.Println("\n[output] MAP_FP2_TO_G2 produces 256-byte G2 point with 4-fold canonical padding")
	{
		// Build Fp2 = (0xdeadbeef, 0xcafe). Each Fp encoded with
		// encodeFp (16 zero pad + 48-byte big-endian).
		input := append(encodeFp(big.NewInt(0xdeadbeef)), encodeFp(big.NewInt(0xcafe))...)
		out, err := mapG2.Run(input)
		check(fmt.Sprintf("len(output) = 256 (got %d, err=%v)", len(out), err),
			err == nil && len(out) == 256)
		// All four 16-byte pads should be zero.
		for _, off := range []int{0, 64, 128, 192} {
			check(fmt.Sprintf("output[%d..%d] = zero pad", off, off+16),
				bytes.Equal(out[off:off+16], make([]byte, 16)))
		}
	}

	// ── cross-call determinism (priority) ────
	fmt.Println("\n[determinism] same input → same output across multiple calls")
	{
		input := encodeFp(big.NewInt(0xfeedface))
		out1, _ := mapG1.Run(input)
		out2, _ := mapG1.Run(input)
		out3, _ := mapG1.Run(input)
		check("MAP_FP_TO_G1 deterministic (3 calls match)",
			bytes.Equal(out1, out2) && bytes.Equal(out2, out3))

		g2Input := append(encodeFp(big.NewInt(0xfeedface)), encodeFp(big.NewInt(0xcafe))...)
		g2Out1, _ := mapG2.Run(g2Input)
		g2Out2, _ := mapG2.Run(g2Input)
		check(fmt.Sprintf("MAP_FP2_TO_G2 deterministic (len=%d)", len(g2Out1)),
			len(g2Out1) > 0 && bytes.Equal(g2Out1, g2Out2))
	}

	fmt.Printf("\nDone. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		os.Exit(1)
	}
}
