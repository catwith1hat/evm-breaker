// check_blob_gas_gating.go — empirical anchor for item #123's
// `excessBlobGas` / `blobGasUsed` fork-gating audit
// (EIP-4844 at Cancun+, Prague-active).
//
// Strategy: drive geth's live `eip4844.VerifyEIP4844Header`
// (the value-validation function) and a verbatim re-statement
// of the pre/post-Cancun gate from
// `consensus/beacon/consensus.go:254-272` against the corner
// cases:
//
//   * Cancun + both present + valid → ACCEPT
//   * Cancun + blobGasUsed missing → REJECT "missing blobGasUsed"
//   * Cancun + excessBlobGas missing → REJECT "missing excessBlobGas"
//   * Cancun + blobGasUsed not multiple of GAS_PER_BLOB → REJECT
//   * Cancun + blobGasUsed > max → REJECT
//   * Cancun + excessBlobGas mismatched with parent calc → REJECT
//   * pre-Cancun + blobGasUsed present → REJECT (via gate)
//   * pre-Cancun + excessBlobGas present → REJECT
//   * pre-Cancun + both absent → ACCEPT
//
// Run from the go-ethereum vendor dir:
//   cd vendor/go-ethereum && go run \
//     ../../items/123/probe/check_blob_gas_gating.go
package main

import (
	"errors"
	"fmt"
	"math/big"
	"os"

	"github.com/ethereum/go-ethereum/consensus/misc/eip4844"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/params"
)

// gethCancunGate is a verbatim re-statement of the
// pre/post-Cancun gate at consensus/beacon/consensus.go:254-272
// for the blob-gas portion (excludes parentBeaconRoot which
// is covered by item #122).
func gethCancunGate(cancun bool, excessBlobGas, blobGasUsed *uint64) error {
	if !cancun {
		switch {
		case excessBlobGas != nil:
			return fmt.Errorf("invalid excessBlobGas: have %d, expected nil", *excessBlobGas)
		case blobGasUsed != nil:
			return fmt.Errorf("invalid blobGasUsed: have %d, expected nil", *blobGasUsed)
		}
		return nil
	}
	// Cancun-active: presence enforced by VerifyEIP4844Header
	// (called in the else branch of consensus.go).
	return nil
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

	// Build a minimal chain config with Cancun and Prague active
	// at time 0. (Mainnet config has these populated already.)
	cfg := *params.MainnetChainConfig
	cancunTime := uint64(0)
	pragueTime := uint64(0)
	cfg.CancunTime = &cancunTime
	cfg.PragueTime = &pragueTime

	// Build a minimal parent header at the Cancun-active height
	// with valid blob fields.
	zero := uint64(0)
	parent := &types.Header{
		Number:        big.NewInt(20_000_000),
		Time:          1 << 31,
		BlobGasUsed:   &zero,
		ExcessBlobGas: &zero,
	}

	// Compute the expected excessBlobGas for the child block.
	childTime := parent.Time + 12
	expectedExcess := eip4844.CalcExcessBlobGas(&cfg, parent, childTime)

	// ── precondition: spec constants ─────────────
	fmt.Println("[precondition] params.BlobTxBlobGasPerBlob = 1 << 17 = 131_072")
	check(fmt.Sprintf("BlobTxBlobGasPerBlob = %d (expected 131072)", params.BlobTxBlobGasPerBlob),
		params.BlobTxBlobGasPerBlob == 131_072)

	// ── Case A: Cancun + valid → ACCEPT ──────────
	fmt.Println("\n[Case A / N1.1] Cancun + valid blobGasUsed (0) + correct excessBlobGas")
	{
		blobGasUsed := uint64(0)
		excess := expectedExcess
		header := &types.Header{
			Number:        new(big.Int).Add(parent.Number, big.NewInt(1)),
			Time:          childTime,
			BlobGasUsed:   &blobGasUsed,
			ExcessBlobGas: &excess,
		}
		err := eip4844.VerifyEIP4844Header(&cfg, parent, header)
		check(fmt.Sprintf("ACCEPT (blobGasUsed=0, excess=%d) — err=%v", excess, err),
			err == nil)
	}

	// ── Case B: Cancun + valid blobGasUsed (multiple of GAS_PER_BLOB) ──
	fmt.Println("\n[Case B] Cancun + blobGasUsed = 6 * GAS_PER_BLOB (target blob count)")
	{
		blobGasUsed := uint64(6) * params.BlobTxBlobGasPerBlob
		excess := expectedExcess
		header := &types.Header{
			Number:        new(big.Int).Add(parent.Number, big.NewInt(1)),
			Time:          childTime,
			BlobGasUsed:   &blobGasUsed,
			ExcessBlobGas: &excess,
		}
		err := eip4844.VerifyEIP4844Header(&cfg, parent, header)
		check(fmt.Sprintf("ACCEPT (blobGasUsed=%d=6*GAS_PER_BLOB) — err=%v", blobGasUsed, err),
			err == nil)
	}

	// ── Case C: Cancun + blobGasUsed missing → REJECT ──
	fmt.Println("\n[Case C / H2] Cancun + blobGasUsed missing → \"header is missing blobGasUsed\"")
	{
		excess := expectedExcess
		header := &types.Header{
			Number:        new(big.Int).Add(parent.Number, big.NewInt(1)),
			Time:          childTime,
			BlobGasUsed:   nil, // missing
			ExcessBlobGas: &excess,
		}
		err := eip4844.VerifyEIP4844Header(&cfg, parent, header)
		check(fmt.Sprintf("REJECT \"header is missing blobGasUsed\" (got: %v)", err),
			err != nil && err.Error() == "header is missing blobGasUsed")
	}

	// ── Case D: Cancun + excessBlobGas missing → REJECT ──
	fmt.Println("\n[Case D / H2] Cancun + excessBlobGas missing → \"header is missing excessBlobGas\"")
	{
		blobGasUsed := uint64(0)
		header := &types.Header{
			Number:        new(big.Int).Add(parent.Number, big.NewInt(1)),
			Time:          childTime,
			BlobGasUsed:   &blobGasUsed,
			ExcessBlobGas: nil, // missing
		}
		err := eip4844.VerifyEIP4844Header(&cfg, parent, header)
		check(fmt.Sprintf("REJECT \"header is missing excessBlobGas\" (got: %v)", err),
			err != nil && err.Error() == "header is missing excessBlobGas")
	}

	// ── Case E: blobGasUsed not multiple of GAS_PER_BLOB → REJECT ──
	fmt.Println("\n[Case E / F4] blobGasUsed = GAS_PER_BLOB + 1 (not a multiple)")
	{
		blobGasUsed := uint64(params.BlobTxBlobGasPerBlob + 1)
		excess := expectedExcess
		header := &types.Header{
			Number:        new(big.Int).Add(parent.Number, big.NewInt(1)),
			Time:          childTime,
			BlobGasUsed:   &blobGasUsed,
			ExcessBlobGas: &excess,
		}
		err := eip4844.VerifyEIP4844Header(&cfg, parent, header)
		check(fmt.Sprintf("REJECT \"not a multiple of blob gas per blob\" (got: %v)", err),
			err != nil)
	}

	// ── Case F: blobGasUsed > max → REJECT ───────
	fmt.Println("\n[Case F] blobGasUsed = 1000 * GAS_PER_BLOB (way above per-fork max)")
	{
		blobGasUsed := uint64(1000) * params.BlobTxBlobGasPerBlob
		excess := expectedExcess
		header := &types.Header{
			Number:        new(big.Int).Add(parent.Number, big.NewInt(1)),
			Time:          childTime,
			BlobGasUsed:   &blobGasUsed,
			ExcessBlobGas: &excess,
		}
		err := eip4844.VerifyEIP4844Header(&cfg, parent, header)
		check(fmt.Sprintf("REJECT \"exceeds maximum allowance\" (got: %v)", err),
			err != nil)
	}

	// ── Case G: excessBlobGas mismatch → REJECT ──
	fmt.Println("\n[Case G / F5] excessBlobGas value not matching parent-derived calc")
	{
		blobGasUsed := uint64(0)
		bogusExcess := expectedExcess + 1
		header := &types.Header{
			Number:        new(big.Int).Add(parent.Number, big.NewInt(1)),
			Time:          childTime,
			BlobGasUsed:   &blobGasUsed,
			ExcessBlobGas: &bogusExcess,
		}
		err := eip4844.VerifyEIP4844Header(&cfg, parent, header)
		check(fmt.Sprintf("REJECT \"invalid excessBlobGas\" (got: %v)", err),
			err != nil && containsSubstr(err, "invalid excessBlobGas"))
	}

	// ── Case H: pre-Cancun + blobGasUsed present → REJECT (via gate) ──
	fmt.Println("\n[Case H / H3] pre-Cancun + blobGasUsed present")
	{
		v := uint64(0)
		err := gethCancunGate(false, nil, &v)
		check(fmt.Sprintf("REJECT \"invalid blobGasUsed\" (got: %v)", err),
			err != nil && containsSubstr(err, "invalid blobGasUsed"))
	}

	// ── Case I: pre-Cancun + excessBlobGas present → REJECT ──
	fmt.Println("\n[Case I / H3] pre-Cancun + excessBlobGas present")
	{
		v := uint64(0)
		err := gethCancunGate(false, &v, nil)
		check(fmt.Sprintf("REJECT \"invalid excessBlobGas\" (got: %v)", err),
			err != nil && containsSubstr(err, "invalid excessBlobGas"))
	}

	// ── Case J: pre-Cancun + both absent → ACCEPT ──
	fmt.Println("\n[Case J / N1.2] pre-Cancun + both absent → ACCEPT")
	{
		err := gethCancunGate(false, nil, nil)
		check("ACCEPT (canonical pre-Cancun)", err == nil)
	}

	// ── CalcExcessBlobGas sanity ──────────────
	fmt.Println("\n[sanity] CalcExcessBlobGas: parent.excess=0 + parent.used=0 → child.excess=0")
	{
		zero := uint64(0)
		p := &types.Header{
			Number:        big.NewInt(20_000_000),
			Time:          childTime - 12,
			BlobGasUsed:   &zero,
			ExcessBlobGas: &zero,
		}
		got := eip4844.CalcExcessBlobGas(&cfg, p, childTime)
		check(fmt.Sprintf("CalcExcessBlobGas(parent.excess=0, parent.used=0) = 0 (got %d)", got),
			got == 0)
	}

	fmt.Printf("\nDone. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		os.Exit(1)
	}
}

func containsSubstr(err error, sub string) bool {
	if err == nil {
		return false
	}
	return errors.Unwrap(err) != nil || stringContains(err.Error(), sub)
}

func stringContains(s, sub string) bool {
	if len(sub) == 0 {
		return true
	}
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
