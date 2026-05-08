// check_low_s_rule.go — empirical anchor for item #110's
// EIP-7702 auth signature low-s rule (EIP-2) audit.
//
// Strategy: drive geth's `crypto.ValidateSignatureValues` and
// `types.SetCodeAuthorization.Authority()` directly with
// crafted (v, r, s) tuples spanning the strict-greater
// boundary at `s == secp256k1n / 2`:
//
//   * Boundary cases: s ∈ {1, halfN-1, halfN, halfN+1, n-1}.
//   * Degenerate cases: s = 0, r = 0, r = n.
//   * y_parity cases: v ∈ {0, 1, 2, 27}.
//   * High-s malleability: sign a real auth tuple with a
//     known private key, compute the malleability twin
//     (r, n-s, 1-v) which recovers the SAME public key but
//     has different signature bytes. Verify it is rejected
//     by the low-s check at `tx_setcode.go:123`. This is
//     the canonical ECDSA malleability that EIP-2 prevents
//     — without the gate, a network-level adversary could
//     replace a signed auth's bytes with the high-s twin
//     and produce a transaction that looks "different" but
//     authorizes the same authority.
//
// Run from the go-ethereum vendor dir:
//   cd vendor/go-ethereum && go run \
//     ../../items/110/probe/check_low_s_rule.go
package main

import (
	"crypto/ecdsa"
	"errors"
	"fmt"
	"math/big"
	"os"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/holiman/uint256"
)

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

	// secp256k1 group order n and n/2.
	n := new(big.Int).Set(crypto.S256().Params().N)
	halfN := new(big.Int).Rsh(n, 1)

	one := big.NewInt(1)

	// ── boundary: ValidateSignatureValues(_, _, _, homestead=true) ──
	fmt.Println("[boundary] crypto.ValidateSignatureValues(v, r, s, homestead=true)")
	{
		r := new(big.Int).Set(halfN) // arbitrary nonzero r in-range
		// Case 0: s = 0 → reject (degenerate).
		check("s=0 rejected (degenerate)",
			!crypto.ValidateSignatureValues(0, r, big.NewInt(0), true))
		// Case 1: s = 1 → accept.
		check("s=1 accepted",
			crypto.ValidateSignatureValues(0, r, big.NewInt(1), true))
		// Case 2: s = halfN - 1 → accept.
		s := new(big.Int).Sub(halfN, one)
		check("s=halfN-1 accepted",
			crypto.ValidateSignatureValues(0, r, s, true))
		// Case 3: s = halfN → accept (boundary, strict-greater).
		check("s=halfN accepted (boundary, strict-greater)",
			crypto.ValidateSignatureValues(0, r, halfN, true))
		// Case 4: s = halfN + 1 → reject.
		s = new(big.Int).Add(halfN, one)
		check("s=halfN+1 rejected (high-s)",
			!crypto.ValidateSignatureValues(0, r, s, true))
		// Case 5: s = n - 1 → reject.
		s = new(big.Int).Sub(n, one)
		check("s=n-1 rejected (high-s)",
			!crypto.ValidateSignatureValues(0, r, s, true))
		// Case 6: s = n → reject (out-of-range).
		check("s=n rejected (out-of-range)",
			!crypto.ValidateSignatureValues(0, r, n, true))
		// Case 7: r = 0 → reject (degenerate).
		check("r=0 rejected (degenerate)",
			!crypto.ValidateSignatureValues(0, big.NewInt(0), one, true))
		// Case 8: r = n → reject (out-of-range).
		check("r=n rejected (out-of-range)",
			!crypto.ValidateSignatureValues(0, n, one, true))
		// Case 9: v = 2 → reject (out-of-range parity).
		check("v=2 rejected (parity out-of-range)",
			!crypto.ValidateSignatureValues(2, r, one, true))
		// Case 10: v = 27 → reject (legacy v encoding).
		check("v=27 rejected (legacy v not allowed for 7702 auth)",
			!crypto.ValidateSignatureValues(27, r, one, true))
		// Case 11: v = 0, v = 1 → accept.
		check("v=0 accepted",
			crypto.ValidateSignatureValues(0, r, one, true))
		check("v=1 accepted",
			crypto.ValidateSignatureValues(1, r, one, true))
	}

	// ── boundary: ValidateSignatureValues(_, _, _, homestead=false) ──
	fmt.Println("\n[Frontier] homestead=false: high-s should be ALLOWED (legacy comparison)")
	{
		r := new(big.Int).Set(halfN)
		// halfN+1 should be allowed in Frontier mode.
		s := new(big.Int).Add(halfN, one)
		check("s=halfN+1 accepted under homestead=false (Frontier)",
			crypto.ValidateSignatureValues(0, r, s, false))
		// But s=n still rejected (out-of-range).
		check("s=n rejected even under homestead=false",
			!crypto.ValidateSignatureValues(0, r, n, false))
	}

	// ── SetCodeAuthorization.Authority() with malformed s ──
	fmt.Println("\n[Authority] SetCodeAuthorization.Authority() rejects high-s with ErrInvalidSig")
	{
		// Build an auth with high-s. The Authority() method
		// at tx_setcode.go:120-141 calls
		// crypto.ValidateSignatureValues(_, _, _, true) and
		// returns ErrInvalidSig on failure.
		highS := new(big.Int).Add(halfN, one) // halfN + 1
		auth := types.SetCodeAuthorization{
			ChainID: *uint256.NewInt(1),
			Address: common.HexToAddress("0x00000000000000000000000000000000000000a1"),
			Nonce:   0,
			V:       0,
			R:       *uint256.NewInt(0xdeadbeef),
			S:       *uint256.MustFromBig(highS),
		}
		_, err := auth.Authority()
		// Geth's tx_setcode.go returns ErrInvalidSig on
		// validation failure.
		check(fmt.Sprintf("auth.Authority() with s=halfN+1 fails (got: %v)", err),
			err != nil)
		// Cross-check error symbol.
		check("error matches types.ErrInvalidSig",
			err != nil && errors.Is(err, types.ErrInvalidSig))
	}

	fmt.Println("\n[Authority] SetCodeAuthorization.Authority() with s=halfN ACCEPTED")
	{
		auth := types.SetCodeAuthorization{
			ChainID: *uint256.NewInt(1),
			Address: common.HexToAddress("0x00000000000000000000000000000000000000a1"),
			Nonce:   0,
			V:       0,
			R:       *uint256.NewInt(0xdeadbeef),
			S:       *uint256.MustFromBig(halfN),
		}
		// At s=halfN the validation passes; recovery may still
		// fail (random r/s likely don't recover any valid
		// curve point) but the error path is then "invalid
		// public key" or recovery failure, NOT ErrInvalidSig.
		_, err := auth.Authority()
		// We accept either nil or a non-ErrInvalidSig error:
		// the validation gate has passed (else the test would
		// short-circuit at line 123 with ErrInvalidSig).
		check("at s=halfN, validation gate is NOT ErrInvalidSig (accepted by gate)",
			err == nil || !errors.Is(err, types.ErrInvalidSig))
	}

	// ── high-s replay: real auth tuple ─────────────────
	fmt.Println("\n[high-s replay] real auth signed with secp256k1 key; flip to high-s")
	{
		// Generate a real key and sign a real auth digest.
		key, err := crypto.GenerateKey()
		if err != nil {
			fmt.Printf("  SKIP  GenerateKey failed: %v\n", err)
		} else {
			pub := key.Public().(*ecdsa.PublicKey)
			expectedAddr := crypto.PubkeyToAddress(*pub)

			// Sign a SetCodeAuthorization digest.
			authLow := types.SetCodeAuthorization{
				ChainID: *uint256.NewInt(1),
				Address: common.HexToAddress("0x00000000000000000000000000000000000000a1"),
				Nonce:   42,
			}
			authLow, err = types.SignSetCode(key, authLow)
			if err != nil {
				fmt.Printf("  SKIP  SignSetCode failed: %v\n", err)
			} else {
				// Verify low-s side recovers the expected address.
				gotAddr, err := authLow.Authority()
				check(fmt.Sprintf("low-s auth.Authority() recovers signer (got %s, want %s)",
					gotAddr.Hex(), expectedAddr.Hex()),
					err == nil && gotAddr == expectedAddr)
				// Confirm the s value is in the low half (it
				// should be; geth's signer canonicalizes).
				sBig := authLow.S.ToBig()
				check(fmt.Sprintf("signed s=0x%s is ≤ halfN (canonicalized low-s)",
					sBig.Text(16)[:16]+"…"),
					sBig.Cmp(halfN) <= 0)

				// Build the high-s twin.
				sHigh := new(big.Int).Sub(n, sBig)
				vHigh := byte(1) - authLow.V // parity flip
				authHigh := types.SetCodeAuthorization{
					ChainID: authLow.ChainID,
					Address: authLow.Address,
					Nonce:   authLow.Nonce,
					V:       vHigh,
					R:       authLow.R,
					S:       *uint256.MustFromBig(sHigh),
				}
				// authHigh should be REJECTED by the low-s gate.
				_, err = authHigh.Authority()
				check(fmt.Sprintf("high-s twin auth.Authority() rejected with ErrInvalidSig (got: %v)", err),
					err != nil && errors.Is(err, types.ErrInvalidSig))
				// Cross-check: WITHOUT the low-s gate, the
				// high-s twin would recover ECRECOVER's
				// alternate address. We can compute that path
				// directly via crypto.Ecrecover on the digest
				// to confirm the divergence is non-trivial.
				digest := authLow.SigHash()
				var sigLow [65]byte
				authLow.R.WriteToSlice(sigLow[:32])
				authLow.S.WriteToSlice(sigLow[32:64])
				sigLow[64] = authLow.V
				pubLow, err := crypto.Ecrecover(digest[:], sigLow[:])
				check("low-s direct Ecrecover succeeds",
					err == nil && len(pubLow) > 0)

				var sigHigh [65]byte
				authHigh.R.WriteToSlice(sigHigh[:32])
				authHigh.S.WriteToSlice(sigHigh[32:64])
				sigHigh[64] = authHigh.V
				pubHigh, err := crypto.Ecrecover(digest[:], sigHigh[:])
				check("high-s direct Ecrecover (bypassing low-s gate) ALSO succeeds",
					err == nil && len(pubHigh) > 0)
				// Critical: the malleability twin recovers the
				// SAME public key. This is precisely why
				// EIP-2 mandates the low-s rule — without it,
				// an attacker could swap a signed tx's bytes
				// for the malleability twin and produce
				// a transaction that authorizes the same
				// signer but has a different on-the-wire
				// representation.
				if err == nil && len(pubHigh) > 0 {
					addrLow := common.BytesToAddress(crypto.Keccak256(pubLow[1:])[12:])
					addrHigh := common.BytesToAddress(crypto.Keccak256(pubHigh[1:])[12:])
					check(fmt.Sprintf("high-s twin recovers SAME signer (the malleability that EIP-2 prevents)"),
						addrLow == addrHigh && addrLow == expectedAddr)
					// Bytes differ.
					check("high-s twin signature bytes differ from low-s (different on-the-wire representation)",
						authLow.S.ToBig().Cmp(authHigh.S.ToBig()) != 0)
				}
			}
		}
	}

	// ── halfN constant cross-check ────────────────────
	fmt.Println("\n[constant] halfN = secp256k1n / 2")
	{
		// EIP-2: secp256k1n / 2 in hex (reference value).
		want, _ := new(big.Int).SetString(
			"7fffffffffffffffffffffffffffffff5d576e7357a4501ddfe92f46681b20a0",
			16)
		check(fmt.Sprintf("halfN = 0x%x", halfN),
			halfN.Cmp(want) == 0)
	}

	fmt.Printf("\nDone. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		os.Exit(1)
	}
}
