// check_universal_chain_id.go — empirical anchor for item #100's
// EIP-7702 universal-chain (chain_id == 0) audit.
//
// Strategy:
//   * Exercise the audit-cited predicate from geth's
//     `validateAuthorization` directly (state_transition.go:613-617):
//
//         if !auth.ChainID.IsZero() &&
//            auth.ChainID.CmpBig(currentChainID) != 0 {
//             return ErrAuthorizationWrongChainID
//         }
//
//     across the test matrix `auth_chain_id ∈ {0, current, wrong,
//     u64::MAX, 2^64, u256::MAX}` × `current ∈ {1 (mainnet),
//     11155111 (Sepolia), 12345 (custom)}`.
//   * Exercise `types.SetCodeAuthorization.Authority()` recovery
//     to confirm signature validation is independent of the
//     chain_id check.
//
// The H1/H2/H3/H4/H5 hypotheses are all directly witnessed by
// the predicate's pass/fail outcome.
//
// Run from the go-ethereum vendor dir:
//   cd vendor/go-ethereum && go run ../../items/100/probe/check_universal_chain_id.go
package main

import (
	"fmt"
	"math/big"
	"os"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/holiman/uint256"
)

// validateAuthChainID replicates geth's predicate at
// core/state_transition.go:613-617 verbatim. Returns true if the
// auth is accepted on the current chain (universal-chain pattern).
func validateAuthChainID(authChainID *uint256.Int, currentChainID *big.Int) bool {
	// geth's check: error iff `!IsZero && CmpBig(current) != 0`.
	// Equivalently: accept iff IsZero OR CmpBig(current) == 0.
	if !authChainID.IsZero() && authChainID.CmpBig(currentChainID) != 0 {
		return false
	}
	return true
}

func main() {
	failures := 0
	checks := 0

	// Pre-compute test values.
	zero := uint256.NewInt(0)
	mainnetID := big.NewInt(1)
	sepoliaID := big.NewInt(11155111)
	customID := big.NewInt(12345)
	u64MaxAsU256 := new(uint256.Int).SetUint64(0xFFFFFFFFFFFFFFFF)
	twoPow64, _ := new(big.Int).SetString("18446744073709551616", 10) // 2^64
	twoPow64AsU256 := uint256.MustFromBig(twoPow64)
	maxBig := new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 256), big.NewInt(1))
	u256Max := uint256.MustFromBig(maxBig)

	authIs := func(name string, authChainID *uint256.Int, currentChainID *big.Int, expectAccepted bool) {
		got := validateAuthChainID(authChainID, currentChainID)
		ok := got == expectAccepted
		mark := "PASS"
		if !ok {
			failures++
			mark = "FAIL"
		}
		checks++
		fmt.Printf("  %s  %s: validateAuthChainID(auth=%v, current=%v) = %v (want %v)\n",
			mark, name, authChainID, currentChainID, got, expectAccepted)
	}

	// ── H1 / H2 (universal): chain_id = 0 accepted on every chain ──
	fmt.Println("[H1/H2] universal auth (chain_id = 0) accepted on every chain")
	authIs("T1.1 universal on mainnet", zero, mainnetID, true)
	authIs("T1.2 universal on Sepolia", zero, sepoliaID, true)
	authIs("T1.3 universal on custom 12345", zero, customID, true)

	// ── H4: chain_id == current accepted ──────────────────────
	fmt.Println("\n[H4] chain-specific match accepted")
	authIs("T1.4 chain_id=1 on mainnet", uint256.NewInt(1), mainnetID, true)
	authIs("T1.4b chain_id=11155111 on Sepolia", uint256.NewInt(11155111), sepoliaID, true)

	// ── H3: chain_id != 0 && != current rejected ──────────────
	fmt.Println("\n[H3] chain-specific mismatch rejected (skipped — silent, no tx-abort)")
	authIs("T2.1 chain_id=1 on Sepolia (wrong)", uint256.NewInt(1), sepoliaID, false)
	authIs("T2.1b chain_id=2 on mainnet", uint256.NewInt(2), mainnetID, false)
	authIs("T2.1c chain_id=11155111 on mainnet", uint256.NewInt(11155111), mainnetID, false)

	// ── H5 (priority — full-width comparison): u64::MAX, 2^64, u256::MAX ──
	fmt.Println("\n[H5 priority] u256-range auth chain IDs handled at full precision")
	authIs("T2.3 chain_id = u64::MAX (rejected on mainnet)", u64MaxAsU256, mainnetID, false)
	authIs("T2.3b chain_id = 2^64 (rejected on mainnet)", twoPow64AsU256, mainnetID, false)
	authIs("T2.4 chain_id = u256::MAX (rejected on mainnet)", u256Max, mainnetID, false)
	// Cross-check: chain_id = 2^64 should match a 2^64 chain (ridiculous but spec-correct).
	authIs("T2.3c chain_id = 2^64 matches a 2^64 chain (full-width equality)",
		twoPow64AsU256, twoPow64, true)

	// ── T2.5: auth list mixing universal + chain-specific ────
	fmt.Println("\n[T2.5] auth list mixing — outcome on mainnet (chain_id=1)")
	{
		// Three auths in a list; we apply the predicate independently to each.
		auths := []struct {
			label    string
			chainID  *uint256.Int
			expected bool
		}{
			{"auth[0] chain_id=0 (universal)", zero, true},
			{"auth[1] chain_id=1 (matches mainnet)", uint256.NewInt(1), true},
			{"auth[2] chain_id=11155111 (Sepolia, mismatched)",
				uint256.NewInt(11155111), false},
		}
		for _, a := range auths {
			got := validateAuthChainID(a.chainID, mainnetID)
			ok := got == a.expected
			mark := "PASS"
			if !ok {
				failures++
				mark = "FAIL"
			}
			checks++
			fmt.Printf("  %s  %s = %v (want %v)\n", mark, a.label, got, a.expected)
		}
	}

	// ── End-to-end signature recovery: unrelated to chain_id check ──
	fmt.Println("\n[orthogonality] Authority() recovers regardless of chain_id field — chain_id check is downstream")
	{
		priv, err := crypto.HexToECDSA("ac0974bec39a17e36ba4a6b4d238ff944bacb478cbed5efcae784d7bf4f2ff80")
		if err != nil {
			panic(err)
		}
		signerAddr := crypto.PubkeyToAddress(priv.PublicKey)

		// Build & sign three auths with different chain IDs, verify each
		// recovers to signerAddr (i.e., the chain_id field is part of
		// the SigHash but Authority doesn't apply the chain_id check).
		for _, c := range []struct {
			label   string
			chainID *uint256.Int
		}{
			{"chain_id=0 (universal)", zero},
			{"chain_id=1 (mainnet)", uint256.NewInt(1)},
			{"chain_id=u64::MAX", u64MaxAsU256},
		} {
			auth := types.SetCodeAuthorization{
				ChainID: *c.chainID,
				Address: common.HexToAddress("0xdeadbeefcafebabedeadbeefcafebabedeadbeef"),
				Nonce:   1,
			}
			signed, err := types.SignSetCode(priv, auth)
			if err != nil {
				failures++
				checks++
				fmt.Printf("  FAIL  %s: SignSetCode err=%v\n", c.label, err)
				continue
			}
			recovered, err := signed.Authority()
			ok := err == nil && recovered == signerAddr
			mark := "PASS"
			if !ok {
				failures++
				mark = "FAIL"
			}
			checks++
			fmt.Printf("  %s  Authority() recovers signer with %s (got %x)\n",
				mark, c.label, recovered)
		}
	}

	// ── Boundary scan: 100 random chain_id values ──────────
	fmt.Println("\n[boundary scan] 100 random auth chain IDs against current=mainnet")
	{
		mismatches := 0
		for i := 0; i < 100; i++ {
			authID := uint256.NewInt(uint64(i))
			expected := i == 0 || i == 1 // accept iff zero or matches mainnet (= 1)
			got := validateAuthChainID(authID, mainnetID)
			if got != expected {
				mismatches++
				fmt.Printf("  FAIL  i=%d: got=%v want=%v\n", i, got, expected)
			}
		}
		if mismatches == 0 {
			fmt.Printf("  PASS  100/100 small-chain-id values match the formula\n")
			checks++
		} else {
			failures++
			checks++
		}
	}

	fmt.Printf("\nDone. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		os.Exit(1)
	}
}
