// check_blob_mechanics.go — empirical anchor for item #61's
// EIP-4844/7691/7918/7594 cross-client claims. Covers H1 (schedule
// constants), H2 (canonical excess_blob_gas derivation), H3
// (fake_exponential cross-check via BigInt reference for inputs below
// the item #45b overflow threshold), and H6 (Osaka per-tx 6-blob cap
// constant).
//
// This probe operates against geth's exported API
// (params.Default{Prague,Osaka}BlobConfig, eip4844.CalcBlobFee) and
// reimplements the canonical EIP-4844 formula directly to compare.
//
// Run from the go-ethereum vendor dir:
//   cd vendor/go-ethereum && go run ../../items/061/probe/check_blob_mechanics.go
package main

import (
	"fmt"
	"math/big"
	"os"

	"github.com/ethereum/go-ethereum/consensus/misc/eip4844"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/params"
)

// canonicalExcess is the EIP-4844 (Cancun) formula without the
// EIP-7918 branch, mirroring geth's calcExcessBlobGas pre-Osaka path.
func canonicalExcess(parentExcess, parentUsed uint64, target int) uint64 {
	combined := parentExcess + parentUsed
	targetGas := uint64(target) * params.BlobTxBlobGasPerBlob
	if combined < targetGas {
		return 0
	}
	return combined - targetGas
}

// fakeExpReference is the canonical Taylor-series approximation used by
// EIP-4844: factor * e^(numerator/denominator). Uses big.Int
// throughout — equivalent to geth's `fakeExponential` (the H3
// reference; revm's u128 path silently wraps for excess ≥ 284M per
// item #45b).
func fakeExpReference(factor, numerator, denominator *big.Int) *big.Int {
	output := new(big.Int)
	accum := new(big.Int).Mul(factor, denominator)
	for i := int64(1); accum.Sign() > 0; i++ {
		output.Add(output, accum)
		accum.Mul(accum, numerator)
		accum.Div(accum, denominator)
		accum.Div(accum, big.NewInt(i))
	}
	return output.Div(output, denominator)
}

// referenceBlobBaseFee replicates the canonical formula:
//
//	blob_base_fee = fake_exponential(MIN_BLOB_BASE_FEE, excess, update_fraction)
//
// MIN_BLOB_BASE_FEE = 1.
func referenceBlobBaseFee(excessBlobGas uint64, updateFraction uint64) *big.Int {
	return fakeExpReference(big.NewInt(1), big.NewInt(int64(excessBlobGas)), big.NewInt(int64(updateFraction)))
}

func ptrU64(v uint64) *uint64 { return &v }

func main() {
	failures := 0
	checks := 0

	// ── H1: schedule constants ──────────────────────────────────
	fmt.Println("[H1] schedule constants")
	checkConst := func(name string, got, want any) {
		checks++
		if fmt.Sprintf("%v", got) == fmt.Sprintf("%v", want) {
			fmt.Printf("  PASS  %s = %v\n", name, got)
		} else {
			failures++
			fmt.Printf("  FAIL  %s = %v (want %v)\n", name, got, want)
		}
	}
	checkConst("params.BlobTxBlobGasPerBlob", params.BlobTxBlobGasPerBlob, 1<<17)
	checkConst("params.BlobTxMaxBlobs", params.BlobTxMaxBlobs, 6)
	checkConst("params.BlobBaseCost", params.BlobBaseCost, 1<<13)
	checkConst("Cancun.Target", params.DefaultCancunBlobConfig.Target, 3)
	checkConst("Cancun.Max", params.DefaultCancunBlobConfig.Max, 6)
	checkConst("Cancun.UpdateFraction", params.DefaultCancunBlobConfig.UpdateFraction, 3338477)
	checkConst("Prague.Target", params.DefaultPragueBlobConfig.Target, 6)
	checkConst("Prague.Max", params.DefaultPragueBlobConfig.Max, 9)
	checkConst("Prague.UpdateFraction", params.DefaultPragueBlobConfig.UpdateFraction, 5007716)
	checkConst("Osaka.Target", params.DefaultOsakaBlobConfig.Target, 6)
	checkConst("Osaka.Max", params.DefaultOsakaBlobConfig.Max, 9)
	checkConst("Osaka.UpdateFraction", params.DefaultOsakaBlobConfig.UpdateFraction, 5007716)

	// ── H2: canonical excess_blob_gas derivation ────────────────
	fmt.Println("\n[H2] canonical excess_blob_gas derivation (Prague target=6)")
	type excCase struct {
		parentExcess, parentUsed, want uint64
		desc                           string
	}
	const blobGas = uint64(params.BlobTxBlobGasPerBlob) // 131072
	const target = 6
	for _, c := range []excCase{
		{0, 0, 0, "fresh start, no blobs"},
		{0, 6 * blobGas, 0, "fresh + 6 blobs (target met, no excess)"},
		{0, 9 * blobGas, 3 * blobGas, "fresh + 9 blobs (max, excess = 3 blobs worth)"},
		{0, 5 * blobGas, 0, "fresh + 5 blobs (under target → 0)"},
		{1 * blobGas, 6 * blobGas, 1 * blobGas, "carryover 1 + 6 blobs"},
		{1 * blobGas, 5 * blobGas, 0, "carryover 1 + 5 blobs (still under target)"},
		{3 * blobGas, 9 * blobGas, 6 * blobGas, "carryover 3 + 9 blobs (max)"},
	} {
		checks++
		got := canonicalExcess(c.parentExcess, c.parentUsed, target)
		ok := got == c.want
		mark := "PASS"
		if !ok {
			failures++
			mark = "FAIL"
		}
		fmt.Printf("  %s  pE=%d pU=%d → %d (want %d)  [%s]\n",
			mark, c.parentExcess, c.parentUsed, got, c.want, c.desc)
	}

	// ── H3: fake_exponential cross-check at Prague schedule ─────
	fmt.Println("\n[H3] geth's eip4844.CalcBlobFee == reference fakeExponential below overflow threshold")
	for _, excess := range []uint64{
		0,
		1 * blobGas,
		3 * blobGas,
		6 * blobGas,
		9 * blobGas,
		100 * blobGas,
		1000 * blobGas,
		// Below item #45b's threshold (~284M); revm's u128 path is
		// already wrong well before this point but the BigInt path
		// (geth/besu/erigon-uint256/ethrex/nethermind) holds.
		1_000_000,
		10_000_000,
		100_000_000,
		200_000_000,
	} {
		checks++
		// Build a chain config + header to feed CalcBlobFee.
		cfg := &params.ChainConfig{
			ChainID:     big.NewInt(1),
			LondonBlock: big.NewInt(0),
			BlobScheduleConfig: &params.BlobScheduleConfig{
				Cancun: params.DefaultCancunBlobConfig,
				Prague: params.DefaultPragueBlobConfig,
				Osaka:  params.DefaultOsakaBlobConfig,
			},
			ShanghaiTime: ptrU64(0),
			CancunTime:   ptrU64(0),
			PragueTime:   ptrU64(0),
		}
		exc := excess
		hdr := &types.Header{
			Number:        big.NewInt(1),
			Time:          1,
			ExcessBlobGas: &exc,
			BlobGasUsed:   ptrU64(0),
			BaseFee:       big.NewInt(1_000_000_000),
		}
		got := eip4844.CalcBlobFee(cfg, hdr)
		want := referenceBlobBaseFee(excess, params.DefaultPragueBlobConfig.UpdateFraction)
		ok := got.Cmp(want) == 0
		mark := "PASS"
		if !ok {
			failures++
			mark = "FAIL"
		}
		fmt.Printf("  %s  excess=%d → %s wei  (ref %s)\n",
			mark, excess, got.String(), want.String())
	}

	// ── H6: Osaka per-tx 6-blob cap constant ────────────────────
	fmt.Println("\n[H6] Osaka per-tx 6-blob cap constant")
	checks++
	if params.BlobTxMaxBlobs == 6 {
		fmt.Printf("  PASS  params.BlobTxMaxBlobs = 6\n")
	} else {
		failures++
		fmt.Printf("  FAIL  params.BlobTxMaxBlobs = %d (want 6)\n", params.BlobTxMaxBlobs)
	}

	// ── F2 anchor: max-blob tuple plausibility ──────────────────
	// Confirm that the per-block 9-blob max (Prague) and per-tx 6-blob
	// cap (Osaka) are independent: a single tx CAN emit at most 6, but
	// a block can carry up to 9 across multiple txs.
	fmt.Println("\n[F2] per-tx cap (6) ≤ per-block max (9)")
	checks++
	if params.BlobTxMaxBlobs <= params.DefaultPragueBlobConfig.Max {
		fmt.Printf("  PASS  per-tx cap (%d) ≤ per-block max (%d)\n",
			params.BlobTxMaxBlobs, params.DefaultPragueBlobConfig.Max)
	} else {
		failures++
		fmt.Printf("  FAIL  per-tx cap (%d) > per-block max (%d)\n",
			params.BlobTxMaxBlobs, params.DefaultPragueBlobConfig.Max)
	}

	fmt.Printf("\nDone. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		os.Exit(1)
	}
}
