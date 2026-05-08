// check_p256verify.go — empirical anchor for item #156's
// EIP-7951 P256VERIFY audit.
//
// Run from the go-ethereum vendor dir:
//   cd vendor/go-ethereum && go run \
//     ../../items/156/probe/check_p256verify.go
//
// Strategy: invoke geth's PrecompiledContractsOsaka[0x100]
// directly with synthetic 160-byte inputs and validate the
// accept/reject decision against expected EIP-7951 semantics.
//
// Verifies:
//   * H1: address 0x100 is registered at Osaka, NOT at Prague
//   * H2: gas = 6900 regardless of input length / accept-reject
//   * H3: r = 0, s = 0, r = n, s = n all reject
//   * H4: high-s accepted (no malleability rejection)
//   * H5: invalid public keys (off-curve, infinity, qx≥p, qy≥p) reject
//   * F1: valid signature → 32-byte 0x00..01 output
//   * F5: input lengths {0, 159, 161} return empty bytes
package main

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"fmt"
	"math/big"
	"os"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/vm"
	"github.com/ethereum/go-ethereum/params"
)

// p256Address is the precompile address per EIP-7951.
var p256Address = common.BytesToAddress([]byte{0x01, 0x00})

// pad32 returns x's big-endian byte representation padded to 32
// bytes with leading zeros (or truncated from the left if
// somehow longer than 32 bytes — only happens for malformed
// inputs, in which case the caller wants the truncation).
func pad32(x *big.Int) []byte {
	out := make([]byte, 32)
	b := x.Bytes()
	if len(b) >= 32 {
		copy(out, b[len(b)-32:])
		return out
	}
	copy(out[32-len(b):], b)
	return out
}

// makeInput composes a 160-byte EIP-7951 input.
func makeInput(hash []byte, r, s, qx, qy *big.Int) []byte {
	out := make([]byte, 0, 160)
	out = append(out, hash...)
	out = append(out, pad32(r)...)
	out = append(out, pad32(s)...)
	out = append(out, pad32(qx)...)
	out = append(out, pad32(qy)...)
	return out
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

	// ───────────────────────────────────────────────────────────────
	// H1: registration at Osaka but not Prague.
	// ───────────────────────────────────────────────────────────────
	fmt.Println("[H1] precompile registration: 0x100 ∈ Osaka, ∉ Prague, ∉ Cancun")
	{
		_, inOsaka := vm.PrecompiledContractsOsaka[p256Address]
		_, inPrague := vm.PrecompiledContractsPrague[p256Address]
		_, inCancun := vm.PrecompiledContractsCancun[p256Address]
		check(fmt.Sprintf("0x100 in Osaka (got %v)", inOsaka), inOsaka)
		check(fmt.Sprintf("0x100 not in Prague (got %v)", inPrague), !inPrague)
		check(fmt.Sprintf("0x100 not in Cancun (got %v)", inCancun), !inCancun)
	}

	precompile := vm.PrecompiledContractsOsaka[p256Address]
	if precompile == nil {
		fmt.Println("  FAIL  could not look up p256Verify precompile")
		os.Exit(1)
	}

	// ───────────────────────────────────────────────────────────────
	// H2 / gas: RequiredGas returns 6900 regardless of input length.
	// ───────────────────────────────────────────────────────────────
	fmt.Println("\n[H2 gas] RequiredGas == 6900 for every input length")
	{
		for _, n := range []int{0, 1, 159, 160, 161, 320, 1024} {
			input := make([]byte, n)
			gas := precompile.RequiredGas(input)
			check(fmt.Sprintf("RequiredGas(len=%d) = 6900 (got %d)", n, gas),
				gas == params.P256VerifyGas && gas == 6900)
		}
	}

	// ───────────────────────────────────────────────────────────────
	// F1: a valid signature returns 0x00..01 (32 bytes).
	// We generate a fresh keypair, sign a hash, and verify.
	// ───────────────────────────────────────────────────────────────
	fmt.Println("\n[F1] valid P-256 signature → 32-byte 0x00..01")
	curve := elliptic.P256()
	priv, err := ecdsa.GenerateKey(curve, rand.Reader)
	if err != nil {
		fmt.Printf("  FAIL  GenerateKey: %v\n", err)
		os.Exit(1)
	}
	msg := []byte("EIP-7951 empirical anchor")
	hashFn := sha256.Sum256(msg)
	hash := hashFn[:]
	r, s, err := ecdsa.Sign(rand.Reader, priv, hash)
	if err != nil {
		fmt.Printf("  FAIL  Sign: %v\n", err)
		os.Exit(1)
	}
	qx, qy := priv.X, priv.Y
	want32 := make([]byte, 32)
	want32[31] = 1

	{
		input := makeInput(hash, r, s, qx, qy)
		out, err := precompile.Run(input)
		check(fmt.Sprintf("Run() returns nil err (got %v)", err), err == nil)
		check(fmt.Sprintf("output is 32-byte 0x00..01 (got %x)", out),
			bytes.Equal(out, want32))
	}

	// ───────────────────────────────────────────────────────────────
	// H4: high-s accepted (s' = n - s).
	// ───────────────────────────────────────────────────────────────
	fmt.Println("\n[H4] high-s variant accepted (no low-s requirement)")
	{
		// P-256 group order n.
		n := curve.Params().N
		// Choose the high-s variant of the signature: if s < n/2,
		// the canonical "low-s" form, then n - s is high-s. In any
		// case, ECDSA accepts both s and n - s by group symmetry.
		highS := new(big.Int).Sub(n, s)
		input := makeInput(hash, r, highS, qx, qy)
		out, err := precompile.Run(input)
		check(fmt.Sprintf("Run() returns nil err (got %v)", err), err == nil)
		check(fmt.Sprintf("high-s output is 0x00..01 (got %x)", out),
			bytes.Equal(out, want32))
	}

	// ───────────────────────────────────────────────────────────────
	// H3: r = 0, s = 0, r = n, s = n all reject.
	// ───────────────────────────────────────────────────────────────
	fmt.Println("\n[H3] r/s domain rejection: 0, n boundary cases")
	{
		n := curve.Params().N
		zero := big.NewInt(0)
		// r = 0
		out, _ := precompile.Run(makeInput(hash, zero, s, qx, qy))
		check(fmt.Sprintf("r=0 → empty (got len=%d)", len(out)), len(out) == 0)
		// s = 0
		out, _ = precompile.Run(makeInput(hash, r, zero, qx, qy))
		check(fmt.Sprintf("s=0 → empty (got len=%d)", len(out)), len(out) == 0)
		// r = n  (out of range — must be < n)
		out, _ = precompile.Run(makeInput(hash, n, s, qx, qy))
		check(fmt.Sprintf("r=n → empty (got len=%d)", len(out)), len(out) == 0)
		// s = n
		out, _ = precompile.Run(makeInput(hash, r, n, qx, qy))
		check(fmt.Sprintf("s=n → empty (got len=%d)", len(out)), len(out) == 0)
	}

	// ───────────────────────────────────────────────────────────────
	// H5: invalid public keys reject.
	// ───────────────────────────────────────────────────────────────
	fmt.Println("\n[H5] invalid public key rejections")
	{
		zero := big.NewInt(0)
		p := curve.Params().P
		// Point at infinity (0, 0) — not on the curve.
		out, _ := precompile.Run(makeInput(hash, r, s, zero, zero))
		check(fmt.Sprintf("(qx,qy)=(0,0) point at infinity → empty (got len=%d)",
			len(out)), len(out) == 0)
		// Off-curve (qx=1, qy=1).
		one := big.NewInt(1)
		out, _ = precompile.Run(makeInput(hash, r, s, one, one))
		check(fmt.Sprintf("(qx,qy)=(1,1) off-curve → empty (got len=%d)",
			len(out)), len(out) == 0)
		// qx ≥ p (qx = p exactly).
		out, _ = precompile.Run(makeInput(hash, r, s, p, qy))
		check(fmt.Sprintf("qx=p out-of-range → empty (got len=%d)",
			len(out)), len(out) == 0)
		// qy ≥ p (qy = p exactly).
		out, _ = precompile.Run(makeInput(hash, r, s, qx, p))
		check(fmt.Sprintf("qy=p out-of-range → empty (got len=%d)",
			len(out)), len(out) == 0)
	}

	// ───────────────────────────────────────────────────────────────
	// F5: input lengths {0, 159, 161} all return empty.
	// ───────────────────────────────────────────────────────────────
	fmt.Println("\n[F5] non-160 input lengths → empty bytes (gas charged regardless)")
	{
		for _, n := range []int{0, 1, 159, 161, 320} {
			input := make([]byte, n)
			out, err := precompile.Run(input)
			check(fmt.Sprintf("len=%d → empty bytes (got len=%d, err=%v)",
				n, len(out), err), len(out) == 0 && err == nil)
		}
	}

	// ───────────────────────────────────────────────────────────────
	// Sanity: tampering with the message rejects.
	// ───────────────────────────────────────────────────────────────
	fmt.Println("\n[Sanity] tampered hash → empty bytes")
	{
		bad := make([]byte, 32)
		copy(bad, hash)
		bad[0] ^= 0x01
		out, _ := precompile.Run(makeInput(bad, r, s, qx, qy))
		check(fmt.Sprintf("tampered hash → empty (got len=%d)", len(out)),
			len(out) == 0)
	}

	// ───────────────────────────────────────────────────────────────
	// Sanity: name and gas constant.
	// ───────────────────────────────────────────────────────────────
	fmt.Println("\n[Sanity] precompile name / gas constant")
	{
		// p256Verify struct exposes Name() but it's a pointer
		// receiver method on an unexported type; we already confirmed
		// gas = 6900 above. Just re-check the constant.
		check(fmt.Sprintf("params.P256VerifyGas = 6900 (got %d)",
			params.P256VerifyGas), params.P256VerifyGas == 6900)
	}

	fmt.Printf("\nDone. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		os.Exit(1)
	}
}
