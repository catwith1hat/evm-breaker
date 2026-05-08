// check_y_parity.go — empirical anchor for item #111's
// EIP-7702 auth signature `y_parity ∈ {0, 1}` audit.
//
// Strategy: drive geth's `crypto.ValidateSignatureValues`
// (the final-return `(v == 0 || v == 1)` clause) and
// `types.SetCodeAuthorization.Authority()` directly with
// the V field swept across {0, 1, 2, 3, 4, 27, 28, 99, 254, 255}.
//
//   * y_parity = 0 → ACCEPT (gate passes).
//   * y_parity = 1 → ACCEPT.
//   * y_parity = 2..255 → REJECT with ErrInvalidSig.
//   * Legacy v = 27/28 → REJECT (spec-invalid for 7702 auth;
//     EIP-7702 uses parity form, not legacy v).
//
// Also confirms a real-key signed auth: low-s, y_parity = 0
// or 1 → recovers expected signer; mutating only V to 27/28
// → ErrInvalidSig.
//
// Run from the go-ethereum vendor dir:
//   cd vendor/go-ethereum && go run \
//     ../../items/111/probe/check_y_parity.go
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

	n := new(big.Int).Set(crypto.S256().Params().N)
	halfN := new(big.Int).Rsh(n, 1)

	// ── ValidateSignatureValues sweep ────────────────────
	fmt.Println("[boundary] crypto.ValidateSignatureValues final clause: (v == 0 || v == 1)")
	{
		// Use in-range r and a low-s value so the only
		// difference between accept/reject is the V field.
		r := new(big.Int).Sub(halfN, big.NewInt(1)) // arbitrary in-range non-zero
		s := big.NewInt(1)                          // valid low-s

		type tc struct {
			v    byte
			want bool
			tag  string
		}
		cases := []tc{
			{0, true, "v=0 (parity=even)"},
			{1, true, "v=1 (parity=odd)"},
			{2, false, "v=2 (out-of-range)"},
			{3, false, "v=3 (out-of-range)"},
			{4, false, "v=4 (out-of-range)"},
			{26, false, "v=26 (out-of-range)"},
			{27, false, "v=27 (legacy v — pre-EIP-155)"},
			{28, false, "v=28 (legacy v — pre-EIP-155)"},
			{29, false, "v=29 (out-of-range)"},
			{99, false, "v=99 (out-of-range)"},
			{200, false, "v=200 (out-of-range)"},
			{254, false, "v=254 (out-of-range)"},
			{255, false, "v=255 (max byte)"},
		}
		for _, c := range cases {
			got := crypto.ValidateSignatureValues(c.v, r, s, true)
			label := "ACCEPT"
			if !c.want {
				label = "REJECT"
			}
			check(fmt.Sprintf("%s → %s", c.tag, label), got == c.want)
		}
	}

	// ── SetCodeAuthorization.Authority() sweep ──────────
	fmt.Println("\n[Authority] SetCodeAuthorization.Authority() with crafted V")
	{
		// Same r/s constants. Only V varies.
		r := new(big.Int).Sub(halfN, big.NewInt(1))
		s := big.NewInt(1)

		mk := func(v byte) types.SetCodeAuthorization {
			return types.SetCodeAuthorization{
				ChainID: *uint256.NewInt(1),
				Address: common.HexToAddress("0x00000000000000000000000000000000000000a1"),
				Nonce:   0,
				V:       v,
				R:       *uint256.MustFromBig(r),
				S:       *uint256.MustFromBig(s),
			}
		}
		// V=0/1: gate passes; recovery may fail later (random
		// r/s likely don't recover any valid pubkey) but not
		// with ErrInvalidSig (which is the gate's error).
		v0 := mk(0)
		_, errV0 := v0.Authority()
		check(fmt.Sprintf("V=0: gate passes (err is NOT ErrInvalidSig); err=%v", errV0),
			errV0 == nil || !errors.Is(errV0, types.ErrInvalidSig))
		v1 := mk(1)
		_, errV1 := v1.Authority()
		check(fmt.Sprintf("V=1: gate passes (err is NOT ErrInvalidSig); err=%v", errV1),
			errV1 == nil || !errors.Is(errV1, types.ErrInvalidSig))

		// V=2..255: gate rejects with ErrInvalidSig.
		for _, v := range []byte{2, 3, 4, 26, 27, 28, 29, 99, 200, 254, 255} {
			authV := mk(v)
			_, err := authV.Authority()
			check(fmt.Sprintf("V=%d: rejected with ErrInvalidSig", v),
				err != nil && errors.Is(err, types.ErrInvalidSig))
		}
	}

	// ── real-key signed auth ───────────────────────────
	fmt.Println("\n[real-key] sign with real secp256k1 key, then mutate V")
	{
		key, err := crypto.GenerateKey()
		if err != nil {
			fmt.Printf("  SKIP  GenerateKey failed: %v\n", err)
		} else {
			pub := key.Public().(*ecdsa.PublicKey)
			expectedAddr := crypto.PubkeyToAddress(*pub)

			authBase := types.SetCodeAuthorization{
				ChainID: *uint256.NewInt(1),
				Address: common.HexToAddress("0x00000000000000000000000000000000000000a1"),
				Nonce:   42,
			}
			signed, err := types.SignSetCode(key, authBase)
			if err != nil {
				fmt.Printf("  SKIP  SignSetCode failed: %v\n", err)
			} else {
				// Baseline: recover signer with the canonical
				// V value (0 or 1).
				gotAddr, err := signed.Authority()
				check(fmt.Sprintf("canonical (V=%d) recovers expected signer %s (got %s)",
					signed.V, expectedAddr.Hex(), gotAddr.Hex()),
					err == nil && gotAddr == expectedAddr)
				check(fmt.Sprintf("canonical V is in {0, 1}: V=%d", signed.V),
					signed.V == 0 || signed.V == 1)

				// Mutate V to legacy values; expect rejection.
				for _, vBad := range []byte{2, 27, 28, 100, 255} {
					mut := signed
					mut.V = vBad
					_, err := mut.Authority()
					check(fmt.Sprintf("mutated V=%d (was V=%d): rejected with ErrInvalidSig",
						vBad, signed.V),
						err != nil && errors.Is(err, types.ErrInvalidSig))
				}

				// Sanity: setting V to the OTHER valid parity
				// (1 - signed.V) does NOT trigger ErrInvalidSig
				// (the gate accepts it; recovery now yields a
				// different but valid signer per item #110's
				// malleability twin demonstration when paired
				// with s flip — but with same s, it just
				// recovers a wrong signer or fails ECDSA-side).
				mut := signed
				mut.V = byte(1) - signed.V
				_, err = mut.Authority()
				check(fmt.Sprintf("mutated V to other parity (V=%d): NOT ErrInvalidSig (gate passes)",
					mut.V),
					err == nil || !errors.Is(err, types.ErrInvalidSig))
			}
		}
	}

	// ── precondition: V field is byte-typed ──────────
	fmt.Println("\n[precondition] SetCodeAuthorization.V field is byte (range 0..255)")
	{
		// The V field on `types.SetCodeAuthorization` is
		// `uint8` (= byte). RLP encoding of values >= 256
		// would fail wire-decoding (caught at the RLP layer).
		// We document the type constraint.
		auth := types.SetCodeAuthorization{V: 255}
		check(fmt.Sprintf("V=255 stored as byte (got %d)", auth.V),
			auth.V == 255)
	}

	fmt.Printf("\nDone. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		os.Exit(1)
	}
}
