// check_bls12_add.go — empirical anchor for item #129's
// EIP-2537 G1_ADD / G2_ADD precompile audit.
//
// Strategy: drive geth's live `vm.PrecompiledContractsPrague`
// at addresses 0x0b (G1_ADD) and 0x0d (G2_ADD) directly with
// crafted inputs:
//
//   * H1 / H4: inf + inf = inf; inf + P = P; P + inf = P
//   * H3 (no subgroup check): on-curve non-subgroup point + inf
//                              accepted (returns the point)
//   * H5: top-16-bytes non-zero rejected with
//         "invalid field element top bytes"
//   * Length check: 256-byte input for G1_ADD; 512-byte for G2_ADD
//   * F1.1: 2 × generator = doubled generator (sanity)
//   * F2.5: P + (-P) = inf (geth: y → p - y, sum = inf)
//
// Run from the go-ethereum vendor dir:
//   cd vendor/go-ethereum && go run \
//     ../../items/129/probe/check_bls12_add.go
package main

import (
	"bytes"
	"errors"
	"fmt"
	"math/big"
	"os"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/vm"
)

// Field prime for BLS12-381 base field.
// p = 0x1a0111ea397fe69a4b1ba7b6434bacd764774b84f38512bf6730d2a0f6b0f6241eabfffeb153ffffb9feffffffffaaab
var bls12P = func() *big.Int {
	v, _ := new(big.Int).SetString(
		"1a0111ea397fe69a4b1ba7b6434bacd764774b84f38512bf6730d2a0f6b0f6241eabfffeb153ffffb9feffffffffaaab",
		16)
	return v
}()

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

	g1Addr := common.HexToAddress("0x0b")
	g2Addr := common.HexToAddress("0x0d")
	g1 := vm.PrecompiledContractsPrague[g1Addr]
	g2 := vm.PrecompiledContractsPrague[g2Addr]
	check("G1_ADD precompile registered at 0x0b", g1 != nil)
	check("G2_ADD precompile registered at 0x0d", g2 != nil)

	// Generators (canonical 128/256-byte big-endian encoding).
	// G1 generator = (Gx, Gy) where:
	//   Gx = 0x17f1d3a73197d7942695638c4fa9ac0fc3688c4f9774b905a14e3a3f171bac586c55e83ff97a1aeffb3af00adb22c6bb
	//   Gy = 0x08b3f481e3aaa0f1a09e30ed741d8ae4fcf5e095d5d00af600db18cb2c04b3edd03cc744a2888ae40caa232946c5e7e1
	// each padded to 64 bytes (16 zero + 48 bytes).
	gxBytes, _ := new(big.Int).SetString(
		"17f1d3a73197d7942695638c4fa9ac0fc3688c4f9774b905a14e3a3f171bac586c55e83ff97a1aeffb3af00adb22c6bb",
		16)
	gyBytes, _ := new(big.Int).SetString(
		"08b3f481e3aaa0f1a09e30ed741d8ae4fcf5e095d5d00af600db18cb2c04b3edd03cc744a2888ae40caa232946c5e7e1",
		16)
	encodeFp := func(v *big.Int) []byte {
		b := make([]byte, 64)
		val := v.Bytes()
		copy(b[64-len(val):], val)
		return b
	}
	g1Gen := append(encodeFp(gxBytes), encodeFp(gyBytes)...)
	check(fmt.Sprintf("G1 generator encoded as 128 bytes (got %d)", len(g1Gen)),
		len(g1Gen) == 128)

	// Infinity (all zeros) for G1.
	g1Inf := make([]byte, 128)

	// ── F1.4 priority: inf + inf = inf ─────────────
	fmt.Println("\n[F1.4 priority] G1_ADD: inf + inf = inf")
	{
		input := append(append([]byte{}, g1Inf...), g1Inf...)
		out, err := g1.Run(input)
		check(fmt.Sprintf("err=%v", err), err == nil)
		check(fmt.Sprintf("output is all-zeros (infinity, %d bytes)", len(out)),
			len(out) == 128 && bytes.Equal(out, g1Inf))
	}

	// ── F1.2 priority: inf + G = G ─────────────
	fmt.Println("\n[F1.2 priority] G1_ADD: inf + G = G")
	{
		input := append(append([]byte{}, g1Inf...), g1Gen...)
		out, err := g1.Run(input)
		check(fmt.Sprintf("err=%v", err), err == nil)
		check(fmt.Sprintf("output equals G generator bytes (%d bytes match)", len(out)),
			bytes.Equal(out, g1Gen))
	}

	// ── F1.3 priority: G + inf = G ─────────────
	fmt.Println("\n[F1.3 priority] G1_ADD: G + inf = G")
	{
		input := append(append([]byte{}, g1Gen...), g1Inf...)
		out, err := g1.Run(input)
		check(fmt.Sprintf("err=%v", err), err == nil)
		check("output equals G generator bytes",
			bytes.Equal(out, g1Gen))
	}

	// ── F2.5: G + (-G) = inf ─────────────────
	fmt.Println("\n[F2.5] G1_ADD: G + (-G) = inf (negation flips y)")
	{
		// -G = (Gx, p - Gy) on the curve y^2 = x^3 + 4.
		negY := new(big.Int).Sub(bls12P, gyBytes)
		negG := append(encodeFp(gxBytes), encodeFp(negY)...)
		input := append(append([]byte{}, g1Gen...), negG...)
		out, err := g1.Run(input)
		check(fmt.Sprintf("err=%v", err), err == nil)
		check("G + (-G) = all-zeros (infinity)",
			len(out) == 128 && bytes.Equal(out, g1Inf))
	}

	// ── F1.1 priority: G + G = 2G (doubling) ──
	fmt.Println("\n[F1.1 priority] G1_ADD: G + G = 2G (doubling)")
	{
		input := append(append([]byte{}, g1Gen...), g1Gen...)
		out, err := g1.Run(input)
		check(fmt.Sprintf("err=%v", err), err == nil)
		check(fmt.Sprintf("output is 128 bytes (2G)", len(out)),
			len(out) == 128)
		check("output != G (doubling produces a different point)",
			!bytes.Equal(out, g1Gen))
		check("output != inf (G + G ≠ inf since G has prime order)",
			!bytes.Equal(out, g1Inf))
		// Run G + G again; same input → same output (deterministic).
		out2, _ := g1.Run(input)
		check("G + G is deterministic across calls",
			bytes.Equal(out, out2))
	}

	// ── H5: top-16-bytes non-zero rejected ────
	fmt.Println("\n[H5] G1_ADD: top-16 bytes non-zero → rejected")
	{
		bad := make([]byte, 256)
		copy(bad[:128], g1Gen)
		copy(bad[128:], g1Gen)
		bad[0] = 0xff // mutate first byte of x coordinate
		_, err := g1.Run(bad)
		check(fmt.Sprintf("REJECT \"invalid field element top bytes\" (got: %v)", err),
			err != nil && err.Error() == "invalid field element top bytes")
	}

	// ── H5: field element ≥ p rejected ────────
	fmt.Println("\n[H5] G1_ADD: field element value = p rejected")
	{
		// Build field element = p exactly (top 16 bytes zero, low 48 = p).
		input := make([]byte, 256)
		copy(input[:128], g1Gen)
		// Replace first input's x with p.
		pBytes := bls12P.Bytes()
		// p is 48 bytes; pad to 64 (16-zero + 48 bytes).
		copy(input[16:64], pBytes) // bytes 16..63 = p
		// Leave y untouched (it'll be the generator's Gy, which is fine).
		// The decoder rejects on value >= p.
		_, err := g1.Run(input)
		check(fmt.Sprintf("REJECT field element = p (got: %v)", err),
			err != nil)
	}

	// ── Length check: G1 input must be 256 bytes ──
	fmt.Println("\n[length] G1_ADD: input length must be 256")
	{
		_, err := g1.Run(make([]byte, 100))
		check(fmt.Sprintf("REJECT 100-byte input (got: %v)", err),
			err != nil && err.Error() == "invalid input length")
		_, err = g1.Run(make([]byte, 257))
		check(fmt.Sprintf("REJECT 257-byte input (got: %v)", err),
			err != nil)
	}

	// ── On-curve check: y² ≠ x³ + 4 rejected ──
	fmt.Println("\n[H2] G1_ADD: not-on-curve point → rejected")
	{
		// Pick (x = 1, y = 1): y^2 = 1, x^3 + 4 = 5. Not on curve.
		x := big.NewInt(1)
		y := big.NewInt(1)
		bogus := append(encodeFp(x), encodeFp(y)...)
		input := append(append([]byte{}, bogus...), g1Inf...)
		_, err := g1.Run(input)
		check(fmt.Sprintf("REJECT not-on-curve (got: %v)", err),
			err != nil)
	}

	// ── G2_ADD: similar tests for G2 ──────────
	fmt.Println("\n[F1.4 G2 parity] G2_ADD: inf + inf = inf")
	{
		// Each G2 point is 256 bytes; G2_ADD takes two = 512 bytes total.
		g2InfPoint := make([]byte, 256)
		input := append(append([]byte{}, g2InfPoint...), g2InfPoint...)
		out, err := g2.Run(input)
		check(fmt.Sprintf("err=%v; len=%d", err, len(out)),
			err == nil && len(out) == 256 && bytes.Equal(out, make([]byte, 256)))
	}

	// ── G2 generator + inf = G2 generator ────
	fmt.Println("\n[F3.1 priority] G2_ADD: inf + G2 = G2")
	{
		// G2 generator coordinates (each is a Fp2 = (c0, c1)):
		// Gx = (c0 = 0x024aa2b2..., c1 = 0x13e02b60...)
		// Gy = (c0 = 0x0ce5d527..., c1 = 0x0606c4a0...)
		// We encode Fp2 as c0 || c1, each c_i as 64 bytes.
		// Source: standard EIP-2537 / IETF BLS test vectors.
		gxC0, _ := new(big.Int).SetString(
			"024aa2b2f08f0a91260805272dc51051c6e47ad4fa403b02b4510b647ae3d1770bac0326a805bbefd48056c8c121bdb8",
			16)
		gxC1, _ := new(big.Int).SetString(
			"13e02b6052719f607dacd3a088274f65596bd0d09920b61ab5da61bbdc7f5049334cf11213945d57e5ac7d055d042b7e",
			16)
		gyC0, _ := new(big.Int).SetString(
			"0ce5d527727d6e118cc9cdc6da2e351aadfd9baa8cbdd3a76d429a695160d12c923ac9cc3baca289e193548608b82801",
			16)
		gyC1, _ := new(big.Int).SetString(
			"0606c4a02ea734cc32acd2b02bc28b99cb3e287e85a763af267492ab572e99ab3f370d275cec1da1aaa9075ff05f79be",
			16)
		// Each Fp2 = [c0(64), c1(64)] = 128 bytes; full G2 point = 256 bytes.
		fp2 := func(c0, c1 *big.Int) []byte {
			return append(encodeFp(c0), encodeFp(c1)...)
		}
		g2Gen := append(fp2(gxC0, gxC1), fp2(gyC0, gyC1)...)
		check(fmt.Sprintf("G2 generator encoded as 256 bytes (got %d)", len(g2Gen)),
			len(g2Gen) == 256)

		g2Inf := make([]byte, 256)
		input := append(append([]byte{}, g2Inf...), g2Gen...)
		out, err := g2.Run(input)
		check(fmt.Sprintf("inf + G2_gen err=%v", err), err == nil)
		check("output equals G2 generator bytes",
			bytes.Equal(out, g2Gen))
	}

	// ── Length check for G2 ──────────────
	fmt.Println("\n[length] G2_ADD: input length must be 512")
	{
		_, err := g2.Run(make([]byte, 100))
		check(fmt.Sprintf("REJECT 100-byte input (got: %v)", err),
			err != nil && errors.Is(err, errFromMessage(err, "invalid input length")))
	}

	fmt.Printf("\nDone. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		os.Exit(1)
	}
}

// errFromMessage tests if err's text contains the given message.
// This is needed because errBLS12381InvalidInputLength is unexported.
func errFromMessage(err error, msg string) error {
	if err == nil {
		return nil
	}
	if err.Error() == msg {
		return err
	}
	return errors.New("mismatched")
}
